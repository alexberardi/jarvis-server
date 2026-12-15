package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Replaying taught workflows (plan P3 piece 31): by voice (run_workflow), from the admin's Run
// button (POST /workflows/{id}/run), from a schedule (the errand planner's run_workflow) or a
// routine step (routines_run.go). Each starts an errand whose step replays the workflow on a
// computer of the household (computer.Loop.Replay); the errand's card shows how it goes.

const toolRunWorkflow = "run_workflow"

// workflowsOffered puts run_workflow in front of the model. Off: taught workflows are shelved
// (docs/decisions/2026-11-15-taught-workflows-shelved.md); the API and the pages still work.
const workflowsOffered = false

// taughtWorkflows are cc_taught_workflows as the errand runner and the replay see them.
type taughtWorkflows struct{ m *Module }

// Visible are the workflows uid sees in hh (their own and the shared ones); with no user, the
// shared ones (no workflow has owner 0).
func (t taughtWorkflows) Visible(ctx context.Context, hh string, uid *int64) ([]computer.Workflow, error) {
	var viewer int64
	if uid != nil {
		viewer = *uid
	}
	ws, err := t.m.listWorkflows(ctx, hh, viewer)
	if err != nil {
		return nil, err
	}
	out := make([]computer.Workflow, len(ws))
	for i, w := range ws {
		out[i] = w.replay()
	}
	return out, nil
}

// hasWorkflows is whether the household has a taught workflow: run_workflow is offered then. A
// failed lookup offers it not.
func (m *Module) hasWorkflows(ctx context.Context, hh string) bool {
	if hh == "" {
		return false
	}
	var one int
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT 1 FROM cc_taught_workflows WHERE household_id = ? LIMIT 1`, hh).Scan(&one)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.deps.Log.Warn("cc: workflow lookup", "household", hh, "err", err)
	}
	return err == nil
}

// Heal stores the elements a replay healed, as long as nobody changed the workflow since it was
// loaded for the replay (their edit wins). The version goes up by one.
func (t taughtWorkflows) Heal(ctx context.Context, id string, version int, heals []computer.Heal) error {
	w, err := t.m.getWorkflow(ctx, id)
	switch {
	case err != nil:
		return err
	case w == nil:
		return errors.New("the workflow is gone")
	case w.Version != version:
		return fmt.Errorf("the workflow was changed since the replay started (version %d, not %d)", w.Version, version)
	}
	for _, h := range heals {
		if h.Step < 0 || h.Step >= len(w.Steps) || w.Steps[h.Step].Element == nil || *w.Steps[h.Step].Element != h.Was {
			return fmt.Errorf("step %d changed since the replay started", h.Step+1)
		}
		el := h.Element
		w.Steps[h.Step].Element = &el
	}
	got, err := t.m.storeWorkflow(ctx, *w, true)
	if err == nil {
		t.m.deps.Log.Info("cc: workflow healed", "workflow", id, "steps", len(heals), "version", got.Version)
	}
	return err
}

// Proved marks workflow id proven, as long as it is still at version: an edit since the run
// started is another workflow, and waits for its own run.
func (t taughtWorkflows) Proved(ctx context.Context, id string, version int) error {
	res, err := t.m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_taught_workflows SET proven = 1 WHERE id = ? AND version = ?`, id, version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("the workflow changed since the run started")
	}
	t.m.deps.Log.Info("cc: workflow proven", "workflow", id, "version", version)
	return nil
}

// Record stores workflow id's run as it stands, over the one before.
func (t taughtWorkflows) Record(ctx context.Context, id string, rec computer.RunRecord) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = t.m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_taught_workflows SET last_run = ? WHERE id = ?`, string(raw), id)
	return err
}

// handleWorkflowLastRun is the workflow's last run, for its page: each prerequisite, step and the
// result, with what was expected and what a failed check found. It is its owner's alone: the
// record holds what was on their screen. Another member who sees a shared workflow, and a
// household admin who manages it, get 403; someone who can't see the workflow gets 404.
func (m *Module) handleWorkflowLastRun(w http.ResponseWriter, r *http.Request, u authn.User) {
	wf, _, err := m.visibleWorkflow(r.Context(), u, r.PathValue("id"), false)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	if wf.OwnerID != u.ID {
		detail(w, http.StatusForbidden, "Only whoever taught a workflow sees its runs")
		return
	}
	var raw string
	if err := m.deps.DB.Read.QueryRowContext(r.Context(), `SELECT last_run FROM cc_taught_workflows WHERE id = ?`, wf.ID).Scan(&raw); err != nil {
		m.writeErr(w, err)
		return
	}
	var rec *computer.RunRecord
	if raw != "" {
		rec = &computer.RunRecord{}
		if err := json.Unmarshal([]byte(raw), rec); err != nil {
			rec = nil // a record this build can't read is no record
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"run": rec})
}

// replay is the workflow as the replay runs it.
func (w TaughtWorkflow) replay() computer.Workflow {
	return computer.Workflow{ID: w.ID, Name: w.Name, Slug: w.Slug, Triggers: w.Triggers, Params: w.Params,
		Steps: w.Steps, Success: w.Success, Skill: w.Skill, Version: w.Version, OwnerID: w.OwnerID, Proven: w.Proven}
}

// replayRefusal is why a replay can't start: a message for the user, and the HTTP status the
// Run button answers with.
type replayRefusal struct {
	code   string
	msg    string
	status int
}

// startReplay starts the errand that replays wf with params for uid (nil: a shared workflow run
// by the household, a routine's). It returns the errand's id, or why it can't start.
func (m *Module) startReplay(ctx context.Context, hh string, uid *int64, nodeID string, wf computer.Workflow, params map[string]string) (string, *replayRefusal) {
	if miss := wf.Missing(params); len(miss) > 0 {
		return "", &replayRefusal{"missing_params", fmt.Sprintf("Which %s should I run “%s” for?", strings.Join(miss, " and "), wf.Name),
			http.StatusBadRequest}
	}
	// An unproven workflow's first run is its owner's to start and watch.
	watched := uid != nil && *uid == wf.OwnerID
	if !wf.Proven && !watched {
		return "", &replayRefusal{"unproven", errands.UnprovenRefusal(wf.Name), http.StatusConflict}
	}
	if ids, off := m.computerTargets(ctx, hh, uid); len(ids) == 0 {
		return "", &replayRefusal{"computer_control_off", firstNonEmptyStr(off, "There's no computer with computer control on."), http.StatusConflict}
	}
	s := m.errands
	if s == nil || !s.Available() {
		return "", &replayRefusal{"unavailable", "Saved workflows can't run right now.", http.StatusServiceUnavailable}
	}
	goal := "Run “" + wf.Name + "”"
	var vals []string
	for _, p := range wf.Params {
		vals = append(vals, p.Name+": "+params[p.Name])
	}
	if len(vals) > 0 {
		goal += " (" + strings.Join(vals, ", ") + ")"
	}
	id, err := s.Start(ctx, errands.StartRequest{HouseholdID: hh, UserID: uid, NodeID: nodeID, Goal: goal,
		Steps: []errands.Step{errands.ReplayStep(wf, params, watched)}})
	switch {
	case errors.Is(err, errands.ErrDisabled):
		return "", &replayRefusal{"errands_disabled", "Errands are turned off for this household.", http.StatusConflict}
	case err != nil:
		m.deps.Log.Error("cc: start workflow replay", "workflow", wf.ID, "err", err)
		return "", &replayRefusal{"task_failed", "I couldn't start “" + wf.Name + "”.", http.StatusInternalServerError}
	}
	m.deps.Log.Info("cc: workflow replay started", "workflow", wf.ID, "errand", id, "household", hh)
	return id, nil
}

func firstNonEmptyStr(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// --- voice ---

type runWorkflowTool struct{ m *Module }

func (*runWorkflowTool) Name() string { return toolRunWorkflow }

func (*runWorkflowTool) Definition() *pyjson.Object {
	return watchToolDefinition(toolRunWorkflow,
		"Run a saved workflow (a task Jarvis already learned) on the user's computer, e.g. "+
			"'download my bank statement for October', 'run the bank statement workflow for March'. Not for recording "+
			"or stopping a recording: those are start_recording and stop_recording. Call it with the "+
			"workflow's name or the user's phrase for it, and a value for each thing it needs. If it answers status "+
			"\"ask\", nothing has started: ask the user, then call it again with their answer. Only status \"started\" "+
			"means it is running.",
		servertools.Obj(
			"name", strProp("The saved workflow's name, or the user's words for it ('my bank statement')"),
			"params", servertools.Obj("type", "object", "description",
				`The values the workflow needs, by name, e.g. {"month": "October 2026"}. Leave out what the user didn't say.`),
		), "name")
}

func (t *runWorkflowTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	if e := toolSpeakerError(turn); e != nil {
		return e, nil
	}
	uid := turn.Speaker.UserID
	ws, err := taughtWorkflows{t.m}.Visible(ctx, turn.HouseholdID, &uid)
	if err != nil {
		return nil, err
	}
	name := argText(call, "name")
	m := computer.MatchWorkflows(ws, name)
	switch {
	case len(ws) == 0:
		return recordingRefusal("no_workflows", `You haven't taught me anything yet. Say "watch me" on your computer and do the task once.`), nil
	case len(m) == 0:
		return recordingRefusal("not_found", fmt.Sprintf("I don't have a saved workflow called %q. You have %s.", name, workflowList(ws, "and"))), nil
	case len(m) > 1:
		return servertools.Obj("status", "ask", "message", "Which one: "+workflowList(m, "or")+"?"), nil
	}
	wf := m[0]
	params := map[string]string{}
	if v, ok := call.Arg("params"); ok {
		params = errands.ParamValues(v)
	}
	if miss := wf.Missing(params); len(miss) > 0 {
		q := fmt.Sprintf("Which %s should I run “%s” for?", strings.Join(miss, " and "), wf.Name)
		for _, p := range wf.Params {
			if p.Name == miss[0] && p.Example != "" {
				q = strings.TrimSuffix(q, "?") + fmt.Sprintf(" (last time: %s)?", p.Example)
			}
		}
		var next strings.Builder
		enc := json.NewEncoder(&next)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]any{"name": wf.Name, "params": map[string]string{miss[0]: "<their answer>"}})
		return servertools.Obj("status", "ask", "missing", miss, "message", q,
			"next", "Nothing has started yet. Ask the user this, then call run_workflow again with "+strings.TrimSpace(next.String())+"."), nil
	}
	if _, ref := t.m.startReplay(ctx, turn.HouseholdID, &uid, turn.NodeID, wf, params); ref != nil {
		return recordingRefusal(ref.code, ref.msg), nil
	}
	return servertools.Obj("status", "started", "workflow", wf.Name,
		"message", "Starting “"+wf.Name+"” on your computer. Its card shows how it goes."), nil
}

func workflowList(ws []computer.Workflow, last string) string {
	var ns []string
	for _, w := range ws {
		ns = append(ns, "“"+w.Name+"”")
	}
	return joinLast(ns, " "+last+" ")
}

// --- admin ---

// handleRunWorkflow is the Run button: it replays the workflow now, with body.params, for the
// caller. A household admin manages every workflow but runs only the ones they see as a member
// (their own and the shared ones): a member's private workflow is theirs to run.
func (m *Module) handleRunWorkflow(w http.ResponseWriter, r *http.Request, u authn.User) {
	wf, _, err := m.visibleWorkflow(r.Context(), u, r.PathValue("id"), false)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	if wf.OwnerID != u.ID && !wf.Shared {
		detail(w, http.StatusForbidden, "Only its owner can run a workflow that isn't shared")
		return
	}
	var in struct {
		Params map[string]any `json:"params"`
	}
	if r.ContentLength != 0 {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxWorkflowBody))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			detail(w, http.StatusBadRequest, "invalid body: "+err.Error())
			return
		}
	}
	id, ref := m.startReplay(r.Context(), wf.HouseholdID, &u.ID, "", wf.replay(), errands.ParamValues(in.Params))
	if ref != nil {
		detailCode(w, ref.status, ref.msg, ref.code)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "started", "errand_id": id})
}
