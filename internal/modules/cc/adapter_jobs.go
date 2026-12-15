package cc

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/finetune"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Node adapter training jobs (docs/llm/SPEC-tuned-models.md §5 B): a household admin trains a
// LoRA adapter for one of the household's nodes on its reported tools, on a RunPod pod rented
// with the household's own token. jarvisd starts the pod, feeds the pod's agent the job, follows
// it, downloads the adapter and its held-out report, and terminates the pod. Switching the node
// to the adapter is the admin's choice after seeing the report (TM7).

const settingRunPodToken = "finetune.runpod_token"

// Job statuses. starting: the pod is pulling its image, inputs not sent yet.
const (
	jobStarting  = "starting"
	jobRunning   = "running"
	jobDone      = "done"
	jobFailed    = "failed"
	jobCancelled = "cancelled"
)

// maxCapUSD bounds the spend cap an admin may set on one job.
const maxCapUSD = 50

// adapterJobTick is how often the runner follows active jobs.
const adapterJobTick = 30 * time.Second

// adapterJobs holds what the jobs reach outside jarvisd; tests replace them.
type adapterJobs struct {
	runpodURL string                    // finetune.RunPodAPI when empty
	agentURL  func(podID string) string // finetune.AgentURL when nil
	http      *http.Client
	dir       string                                                 // adapters' directory: <home>/adapters when empty
	nodeTools func(ctx context.Context, nodeID string) ([]any, bool) // the node's report when nil
	manual    bool                                                   // tests: no runner, they tick by hand
}

// finetuneImage is the pod image this jarvisd's jobs run: its own version's (TM9), or
// JARVIS_FINETUNE_IMAGE for a dev build.
func (m *Module) finetuneImage() string {
	if img := os.Getenv("JARVIS_FINETUNE_IMAGE"); img != "" {
		return img
	}
	return "ghcr.io/alexberardi/jarvis-finetune:" + m.Version
}

func (m *Module) registerAdapterJobs(mux *http.ServeMux) {
	const base = "/api/v0/households/{household_id}/nodes/{node_id}/adapter"
	mux.HandleFunc("GET "+base, m.householdAdmin(m.handleGetAdapter))
	mux.HandleFunc("DELETE "+base, m.householdAdmin(m.handleRemoveAdapter))
	mux.HandleFunc("POST "+base+"/estimate", m.householdAdmin(m.handleAdapterEstimate))
	mux.HandleFunc("POST "+base+"/jobs", m.householdAdmin(m.handleStartAdapterJob))
	mux.HandleFunc("POST "+base+"/jobs/{job_id}/cancel", m.householdAdmin(m.handleCancelAdapterJob))
	mux.HandleFunc("POST "+base+"/jobs/{job_id}/activate", m.householdAdmin(m.handleActivateAdapterJob))
}

// householdNode is the path's node when it belongs to the path's household; it writes the 404.
func (m *Module) householdNode(w http.ResponseWriter, r *http.Request, hh string) (string, bool) {
	id := r.PathValue("node_id")
	n, err := m.nodeByID(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && n.householdID.String != hh) {
		detail(w, http.StatusNotFound, "Node not found")
		return "", false
	}
	if err != nil {
		m.internalError(w, err)
		return "", false
	}
	return id, true
}

// trainable is the live model when a job can train for it: on the proven list, with a sha.
func (m *Module) trainable(ctx context.Context) (catalogID, sha string, s finetune.Student, ok bool) {
	if m.LiveModel == nil {
		return "", "", s, false
	}
	catalogID, sha = m.LiveModel(ctx)
	s, ok = finetune.Students[catalogID]
	return catalogID, sha, s, ok && sha != ""
}

func (m *Module) runPod(ctx context.Context, hh string) (finetune.RunPod, bool) {
	v, ok, err := m.settings.GetExact(ctx, settingRunPodToken, settings.Scope{HouseholdID: hh})
	tok, _ := v.(string)
	tok = strings.TrimSpace(tok)
	if err != nil || !ok || tok == "" {
		return finetune.RunPod{}, false
	}
	return finetune.RunPod{Token: tok, URL: m.jobs.runpodURL, HTTP: m.jobs.http}, true
}

// adapterJobView is a job as the routes show it.
type adapterJobView struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	Step       string          `json:"step"`
	Error      string          `json:"error,omitempty"`
	CatalogID  string          `json:"catalog_id"`
	BaseSHA256 string          `json:"base_sha256"`
	CapUSD     float64         `json:"cap_usd"`
	USDPerHour float64         `json:"usd_per_hour"`
	Report     json.RawMessage `json:"report,omitempty"`
	HasAdapter bool            `json:"has_adapter"`
	Active     bool            `json:"active"` // its adapter is the node's
	CreatedAt  string          `json:"created_at"`
	FinishedAt string          `json:"finished_at,omitempty"`
}

func (m *Module) handleGetAdapter(w http.ResponseWriter, r *http.Request, hh string) {
	ctx := r.Context()
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	catalogID, sha, _, canTrain := m.trainable(ctx)
	_, hasToken := m.runPod(ctx, hh)
	out := map[string]any{
		"live":          map[string]any{"catalog_id": catalogID, "base_sha256": sha, "trainable": canTrain},
		"token_set":     hasToken,
		"active":        nil,
		"jobs":          []adapterJobView{},
		"proven_models": provenModels(),
	}
	var path, base string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT path, base_sha256 FROM cc_node_adapters WHERE node_id = ?`, nodeID).Scan(&path, &base)
	if err == nil {
		// TM6: an adapter on another base is not applied; the node needs retraining.
		out["active"] = map[string]any{"base_sha256": base, "needs_retraining": base != sha}
	} else if !errors.Is(err, sql.ErrNoRows) {
		m.internalError(w, err)
		return
	}
	jobs, err := m.adapterJobs(ctx, nodeID, path)
	if err != nil {
		m.internalError(w, err)
		return
	}
	out["jobs"] = jobs
	httpx.WriteJSON(w, http.StatusOK, out)
}

func provenModels() []string { return slices.Sorted(maps.Keys(finetune.Students)) }

// adapterJobs lists the node's jobs, newest first; activePath is its adapter's file, if any.
func (m *Module) adapterJobs(ctx context.Context, nodeID, activePath string) ([]adapterJobView, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, status, step, error, catalog_id, base_sha256, cap_usd,
		usd_per_hour, report, adapter_path, created_at, COALESCE(finished_at, '') FROM cc_adapter_jobs
		WHERE node_id = ? ORDER BY created_at DESC LIMIT 20`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []adapterJobView{}
	for rows.Next() {
		var j adapterJobView
		var report, path string
		if err := rows.Scan(&j.ID, &j.Status, &j.Step, &j.Error, &j.CatalogID, &j.BaseSHA256, &j.CapUSD,
			&j.USDPerHour, &report, &path, &j.CreatedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		if report != "" {
			j.Report = json.RawMessage(report)
		}
		j.HasAdapter = path != ""
		j.Active = j.HasAdapter && path == activePath
		out = append(out, j)
	}
	return out, rows.Err()
}

// nodeClientTools asks the node for its tools (GET /mobile/nodes/{id}/tools's source): the only
// thing a job sends off the box (TM1).
func (m *Module) nodeClientTools(ctx context.Context, nodeID string) ([]any, bool) {
	if m.jobs.nodeTools != nil {
		return m.jobs.nodeTools(ctx, nodeID)
	}
	report, ok := m.requestNodeTools(ctx, nodeID)
	if !ok {
		return nil, false
	}
	tools, _ := report["client_tools"].([]any)
	return tools, len(tools) > 0
}

// prepare is what estimate and start both check; it writes the error.
func (m *Module) prepareAdapterJob(w http.ResponseWriter, r *http.Request, hh, nodeID string) (
	rp finetune.RunPod, s finetune.Student, catalogID, sha string, tools []any, est finetune.Estimate, ok bool) {
	ctx := r.Context()
	catalogID, sha, s, ok = m.trainable(ctx)
	if !ok {
		detailCode(w, http.StatusConflict, "The live model can't be trained for a node: it must be a local model on the proven list.", "not_trainable")
		return
	}
	if rp, ok = m.runPod(ctx, hh); !ok {
		detailCode(w, http.StatusConflict, "Set the household's RunPod token first.", "no_runpod_token")
		return
	}
	if tools, ok = m.nodeClientTools(ctx, nodeID); !ok {
		detailCode(w, http.StatusConflict, "The node didn't report any tools. Is it online?", "no_tools")
		return
	}
	price, err := rp.GPUPrice(ctx, s.GPU)
	if err != nil {
		ok = false
		detailCode(w, http.StatusBadGateway, err.Error(), "runpod")
		return
	}
	return rp, s, catalogID, sha, tools, finetune.Estimated(s, len(tools), price), true
}

func (m *Module) handleAdapterEstimate(w http.ResponseWriter, r *http.Request, hh string) {
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	_, _, catalogID, _, tools, est, ok := m.prepareAdapterJob(w, r, hh, nodeID)
	if !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"estimate": est, "catalog_id": catalogID, "tools": len(tools)})
}

func (m *Module) handleStartAdapterJob(w http.ResponseWriter, r *http.Request, hh string) {
	ctx := r.Context()
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	var body struct {
		CapUSD float64 `json:"cap_usd"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil ||
		body.CapUSD <= 0 || body.CapUSD > maxCapUSD {
		detail(w, http.StatusUnprocessableEntity, fmt.Sprintf("cap_usd must be more than 0 and at most %d", maxCapUSD))
		return
	}
	var active int
	if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_adapter_jobs WHERE node_id = ? AND status IN (?, ?)`,
		nodeID, jobStarting, jobRunning).Scan(&active); err != nil {
		m.internalError(w, err)
		return
	}
	if active > 0 {
		detailCode(w, http.StatusConflict, "A job is already running for this node.", "job_running")
		return
	}
	rp, s, catalogID, sha, tools, est, ok := m.prepareAdapterJob(w, r, hh, nodeID)
	if !ok {
		return
	}
	if body.CapUSD < est.USD {
		detailCode(w, http.StatusUnprocessableEntity, fmt.Sprintf("The cap is below the estimate ($%.2f).", est.USD), "cap_below_estimate")
		return
	}
	toolsJSON, _ := json.Marshal(tools)
	id, token := rand.Text(), rand.Text()
	pod, err := rp.Create(ctx, finetune.PodSpec{
		Name: "jarvis-adapter-" + id[:8], Image: m.finetuneImage(), GPU: s.GPU, DiskGB: 120,
		// The pod removes itself when the cap's time is up, even if jarvisd is gone (TM5).
		Env: map[string]string{"JOB_TOKEN": token, "JOB_MAX_SECONDS": fmt.Sprint(finetune.MaxSeconds(body.CapUSD, est.PerHour))},
	})
	if err != nil {
		detailCode(w, http.StatusBadGateway, err.Error(), "runpod")
		return
	}
	perHour := pod.CostPerHr
	if perHour <= 0 {
		perHour = est.PerHour
	}
	_, err = m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_adapter_jobs (id, household_id, node_id, catalog_id,
		base_sha256, tools_json, cap_usd, pod_id, pod_token, usd_per_hour, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, hh, nodeID, catalogID, sha, string(toolsJSON), body.CapUSD, pod.ID, token, perHour,
		m.now().UTC().Format("2006-01-02T15:04:05.000Z")) // the clock the spend cap is measured on
	if err != nil {
		_ = rp.Terminate(context.WithoutCancel(ctx), pod.ID) // no row to follow it: don't leave it billing
		m.internalError(w, err)
		return
	}
	m.deps.Log.Info("cc: adapter job started", "job", id, "node", nodeID, "pod", pod.ID, "cap_usd", body.CapUSD)
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": jobStarting, "estimate": est})
}

// jobOfNode loads the path's job when it is the path node's; it writes the 404.
func (m *Module) jobOfNode(w http.ResponseWriter, r *http.Request, nodeID string) (status, sha, path string, ok bool) {
	err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT status, base_sha256, adapter_path FROM cc_adapter_jobs
		WHERE id = ? AND node_id = ?`, r.PathValue("job_id"), nodeID).Scan(&status, &sha, &path)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusNotFound, "Job not found")
		return "", "", "", false
	}
	if err != nil {
		m.internalError(w, err)
		return "", "", "", false
	}
	return status, sha, path, true
}

func (m *Module) handleCancelAdapterJob(w http.ResponseWriter, r *http.Request, hh string) {
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	status, _, _, ok := m.jobOfNode(w, r, nodeID)
	if !ok {
		return
	}
	if status != jobStarting && status != jobRunning {
		detailCode(w, http.StatusConflict, "The job has already ended.", "job_ended")
		return
	}
	// The runner terminates its pod on its next tick.
	m.finishJob(r.Context(), r.PathValue("job_id"), jobCancelled, "", "Cancelled by an admin.")
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) handleActivateAdapterJob(w http.ResponseWriter, r *http.Request, hh string) {
	ctx := r.Context()
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	status, sha, path, ok := m.jobOfNode(w, r, nodeID)
	if !ok {
		return
	}
	if status != jobDone || path == "" {
		detailCode(w, http.StatusConflict, "The job has no adapter.", "no_adapter")
		return
	}
	if _, live, _, _ := m.trainable(ctx); live != sha {
		detailCode(w, http.StatusConflict, "The live model changed since this adapter was trained; train again.", "needs_retraining")
		return
	}
	if err := m.SetNodeAdapter(ctx, nodeID, sha, path); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) handleRemoveAdapter(w http.ResponseWriter, r *http.Request, hh string) {
	nodeID, ok := m.householdNode(w, r, hh)
	if !ok {
		return
	}
	if err := m.SetNodeAdapter(r.Context(), nodeID, "", ""); err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- the runner ---

func (m *Module) runAdapterJobs(ctx context.Context) {
	t := time.NewTicker(adapterJobTick)
	defer t.Stop()
	for {
		m.tickAdapterJobs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type runningJob struct {
	id, hh, podID, token, status, step, tools, catalogID string
	capUSD, perHour                                      float64
	created                                              time.Time
}

// tickAdapterJobs moves every job with a pod one step on, and terminates the pods of ended jobs
// (pod_id is cleared once RunPod has let it go, so a failed terminate is retried).
func (m *Module) tickAdapterJobs(ctx context.Context) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, household_id, pod_id, pod_token, status, step,
		tools_json, catalog_id, cap_usd, usd_per_hour, created_at FROM cc_adapter_jobs WHERE pod_id != ''`)
	if err != nil {
		m.deps.Log.Warn("cc: adapter jobs", "err", err)
		return
	}
	var jobs []runningJob
	for rows.Next() {
		var j runningJob
		var created string
		if err := rows.Scan(&j.id, &j.hh, &j.podID, &j.token, &j.status, &j.step, &j.tools, &j.catalogID,
			&j.capUSD, &j.perHour, &created); err != nil {
			m.deps.Log.Warn("cc: adapter jobs", "err", err)
			break
		}
		j.created, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			m.deps.Log.Warn("cc: adapter job: created_at", "job", j.id, "err", err)
			continue
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	for _, j := range jobs {
		m.stepJob(ctx, j)
	}
}

func (m *Module) stepJob(ctx context.Context, j runningJob) {
	rp, ok := m.runPod(ctx, j.hh)
	if !ok {
		// The token was removed: the pod can't be followed or stopped from here, only by its own limit.
		m.finishJob(ctx, j.id, jobFailed, j.step, "The household's RunPod token was removed; the pod stops itself at the cap.")
		m.clearPod(ctx, j.id)
		return
	}
	if j.status != jobStarting && j.status != jobRunning {
		if err := rp.Terminate(ctx, j.podID); err != nil {
			m.deps.Log.Warn("cc: adapter job: terminate", "job", j.id, "pod", j.podID, "err", err)
			return
		}
		m.clearPod(ctx, j.id)
		return
	}
	pod, err := rp.Status(ctx, j.podID)
	if err != nil {
		m.deps.Log.Warn("cc: adapter job: pod status", "job", j.id, "err", err)
		return
	}
	if pod.Gone {
		m.finishJob(ctx, j.id, jobFailed, j.step, "The pod stopped (its spend limit, or it was removed in RunPod).")
		m.clearPod(ctx, j.id)
		return
	}
	// TM5: billing runs from creation; stop at the cap.
	if spent := m.now().Sub(j.created).Hours() * j.perHour; spent >= j.capUSD {
		m.finishJob(ctx, j.id, jobFailed, j.step, fmt.Sprintf("Stopped at the spend cap ($%.2f) during %s.", j.capUSD, orStart(j.step)))
		m.stepJob(ctx, j.withStatus(jobFailed))
		return
	}
	url := finetune.AgentURL(j.podID)
	if m.jobs.agentURL != nil {
		url = m.jobs.agentURL(j.podID)
	}
	agent := finetune.Agent{URL: url, Token: j.token, HTTP: m.jobs.http}
	st, err := agent.Status(ctx)
	if err != nil {
		return // the image is still pulling, or the proxy isn't up yet
	}
	switch {
	case st.Status == "waiting":
		s := finetune.Students[j.catalogID]
		if err := agent.Put(ctx, "job.json", finetune.NewJob(j.catalogID, s)); err != nil {
			m.deps.Log.Warn("cc: adapter job: inputs", "job", j.id, "err", err)
			return
		}
		if err := agent.Put(ctx, "tools.json", json.RawMessage(j.tools)); err != nil {
			m.deps.Log.Warn("cc: adapter job: inputs", "job", j.id, "err", err)
			return
		}
		if err := agent.Start(ctx); err != nil {
			m.deps.Log.Warn("cc: adapter job: start", "job", j.id, "err", err)
			return
		}
		m.setJobStep(ctx, j.id, jobRunning, "start")
	case strings.HasPrefix(st.Status, "running "):
		m.setJobStep(ctx, j.id, jobRunning, strings.TrimPrefix(st.Status, "running "))
	case strings.HasPrefix(st.Status, "failed "):
		m.finishJob(ctx, j.id, jobFailed, strings.TrimPrefix(st.Status, "failed "), lastLines(st.Log, 5))
		m.stepJob(ctx, j.withStatus(jobFailed))
	case st.Status == "done":
		m.collectJob(ctx, j, agent)
	}
}

// collectJob downloads the report and the adapter of a finished job, then ends it.
func (m *Module) collectJob(ctx context.Context, j runningJob, agent finetune.Agent) {
	report, err := agent.File(ctx, "report.json")
	if err != nil || !json.Valid(report) {
		m.deps.Log.Warn("cc: adapter job: report", "job", j.id, "err", err)
		return
	}
	adapter, err := agent.File(ctx, "adapter.gguf")
	if err != nil {
		m.deps.Log.Warn("cc: adapter job: adapter", "job", j.id, "err", err)
		return
	}
	dir := m.jobs.dir
	if dir == "" {
		dir = filepath.Join(m.deps.Config.Home, "adapters")
	}
	path := filepath.Join(dir, j.id+".gguf")
	if err := os.MkdirAll(dir, 0o700); err == nil {
		err = os.WriteFile(path, adapter, 0o600)
	}
	if err != nil {
		m.finishJob(ctx, j.id, jobFailed, "download", "Couldn't save the adapter: "+err.Error())
		m.stepJob(ctx, j.withStatus(jobFailed))
		return
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_adapter_jobs SET report = ?, adapter_path = ? WHERE id = ?`,
		string(report), path, j.id); err != nil {
		m.deps.Log.Warn("cc: adapter job: save", "job", j.id, "err", err)
		return
	}
	m.finishJob(ctx, j.id, jobDone, "", "")
	m.deps.Log.Info("cc: adapter job done", "job", j.id)
	m.stepJob(ctx, j.withStatus(jobDone))
}

func (j runningJob) withStatus(s string) runningJob { j.status = s; return j }

func (m *Module) setJobStep(ctx context.Context, id, status, step string) {
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_adapter_jobs SET status = ?, step = ? WHERE id = ? AND status IN (?, ?)`,
		status, step, id, jobStarting, jobRunning); err != nil {
		m.deps.Log.Warn("cc: adapter job", "job", id, "err", err)
	}
}

// finishJob ends an active job (an ended one keeps its outcome).
func (m *Module) finishJob(ctx context.Context, id, status, step, msg string) {
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_adapter_jobs SET status = ?, step = CASE WHEN ? = '' THEN step ELSE ? END,
		error = ?, finished_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE id = ? AND status IN (?, ?)`,
		status, step, step, msg, id, jobStarting, jobRunning); err != nil {
		m.deps.Log.Warn("cc: adapter job", "job", id, "err", err)
	}
}

// clearPod records that the job's pod is gone; its token has no use after.
func (m *Module) clearPod(ctx context.Context, id string) {
	if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_adapter_jobs SET pod_id = '', pod_token = '' WHERE id = ?`, id); err != nil {
		m.deps.Log.Warn("cc: adapter job", "job", id, "err", err)
	}
}

func orStart(step string) string {
	if step == "" {
		return "the pod's start"
	}
	return step
}

func lastLines(lines []string, n int) string {
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
