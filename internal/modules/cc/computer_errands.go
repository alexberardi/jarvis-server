package cc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Computer tasks in errands (docs/agent/COMPUTER_CONTROL.md, plan P3 piece 11): the errand
// runner's computer_task step drives computer.Loop, whose executor is the agent's
// computer_observe / computer_act / computer_stop over the node bus, on a computer of the
// household with computer control on.

const (
	computerObserveTimeout = 60 * time.Second
	computerActTimeout     = 3 * time.Minute // a batch of up to 12 actions, each with its waits
	computerStopTimeout    = 10 * time.Second
)

// computerTasks is the errand runner's computer_task wiring.
func (m *Module) computerTasks() *errands.ComputerTasks {
	store := &computer.Store{DB: m.deps.DB, Now: m.now}
	loop := &computer.Loop{
		LLM: m.LLM, Exec: computerExec{m: m, store: store}, Policy: m.policy, Store: store,
		Approvals: computerApprovals{m}, Settings: m.settings, Now: m.now, Workflows: taughtWorkflows{m},
		Models: computer.Models{
			Endpoint: func(ctx context.Context, label string) (llm.Endpoint, error) {
				if m.Endpoints == nil {
					return llm.Endpoint{}, errors.New("no llm endpoints")
				}
				return m.Endpoints(ctx, label)
			},
			VisionLabel: m.visionLabel,
		},
	}
	if m.autonomy != nil {
		loop.Audit = m.autonomy
	}
	loop.Details = m.computerDetails
	return &errands.ComputerTasks{Loop: loop, Targets: m.computerTargets, Taught: taughtWorkflows{m}, Source: m.computerSource,
		OpenPage: m.computerOpenPage, KeepDownloads: m.keepDownloads}
}

// computerTargets are the computers member uid's computer task may run on (computer control on),
// or why there are none.
func (m *Module) computerTargets(ctx context.Context, hh string, uid *int64) ([]string, string) {
	cc, err := m.computerControl(ctx, hh)
	if err != nil {
		m.deps.Log.Warn("cc: computer control lookup", "household", hh, "err", err)
		return nil, "I couldn't check which computers I can use."
	}
	if ids := cc.targetsWith(m.serverBrowserFor(ctx, hh, uid)); len(ids) > 0 {
		return ids, ""
	}
	return nil, m.offMessage(ctx, cc, hh)
}

// computerDefinitions are the computer task settings the loop and the errand step read.
func computerDefinitions() []settings.Definition {
	positive := func(v any) error {
		if n, ok := v.(int64); ok && n < 1 {
			return errors.New("must be at least 1")
		}
		return nil
	}
	return []settings.Definition{
		{Key: computer.SettingMaxRounds, Category: "computer", Screen: settings.ScreenErrands, Type: settings.Int, Default: int64(40), Validate: positive,
			Description: "Most rounds (look, decide, act) one computer task may take before it gives up."},
		{Key: computer.SettingMaxMinutes, Category: "computer", Screen: settings.ScreenErrands, Type: settings.Int, Default: int64(20), Validate: positive,
			Description: "Most minutes one computer task may run before it gives up."},
		{Key: computer.SettingThinkTokens, Category: "computer", Screen: settings.ScreenErrands, Type: settings.Int, Default: int64(0),
			Validate: func(v any) error {
				if n, _ := v.(int64); n < 0 || n > 8192 {
					return errors.New("must be between 0 and 8192")
				}
				return nil
			},
			Description: "Most tokens the model may think before each round of a computer task (0 = it answers at once). " +
				"Thinking makes each round slower and can make a local model more careful."},
		{Key: computer.SettingLoop, Category: "computer", Screen: settings.ScreenErrands, Type: settings.String, Default: computer.LoopAuto,
			Validate: func(v any) error {
				if s, _ := v.(string); s != computer.LoopAuto && s != computer.LoopRounds && s != computer.LoopTurns {
					return errors.New(`must be "auto", "rounds" or "turns"`)
				}
				return nil
			},
			Description: "How a computer task talks to its model: auto (turns for a large model, about 20B and up or the cloud one; rounds for any other), rounds (a fresh prompt each round, with a line per past action) or " +
				"turns (one conversation for the task: the plan, then each answer and what it changed on the screen, one action an answer)."},
		{Key: computer.SettingModelSize, Category: "computer", Screen: settings.ScreenErrands, Type: settings.String, Default: "auto",
			Validate: func(v any) error {
				if s, _ := v.(string); s != "auto" && s != "large" && s != "small" {
					return errors.New(`must be "auto", "large" or "small"`)
				}
				return nil
			},
			Description: "How large the model that drives computer tasks is: auto (from the model catalogue or the size in the model's name), " +
				"large (about 20B and up) or small. Set it when the model runs elsewhere under a name that doesn't say. " +
				"It picks the loop and click placing on auto, and whether a failed task says the model may be too small."},
		{Key: computer.SettingLocateClicks, Category: "computer", Screen: settings.ScreenErrands, Type: settings.String, Default: "auto",
			Validate: func(v any) error {
				if s, _ := v.(string); s != "auto" && s != "on" && s != "off" {
					return errors.New(`must be "auto", "on" or "off"`)
				}
				return nil
			},
			Description: "Whether a click aimed from a screenshot is placed by a question of its own (on) or taken from the round's answer (off); auto is on for a small model only. " +
				"On makes a small local model's clicks land, at two short model calls a click."},
		llm.SlotSetting(computer.SettingModel, "computer",
			"Which model drives computer tasks: auto (the largest local vision model), live, background or cloud "+
				"(the optional cloud slot: page contents and screenshots go to its provider)."),
		llm.SlotSetting(computer.SettingRunModel, "workflows",
			"Which model runs a workflow you taught: auto (the largest local vision model), live, background or cloud "+
				"(the optional cloud slot: page contents and screenshots go to its provider). Learning a workflow "+
				"has its own setting."),
		{Key: computer.SettingCoordinates, Category: "computer", Screen: settings.ScreenErrands, Type: settings.String, Default: "auto",
			Options: []any{"auto", "pixels", "norm1000", "unit"},
			Description: "How the model's click coordinates are read: auto (by the model's name: Qwen3.5 and 3.8 answer in " +
				"thousandths of the screenshot, others in pixels), or pixels, norm1000 or unit for a model served under " +
				"another name or one that answers differently.",
			Validate: func(v any) error {
				if s, _ := v.(string); s != "auto" {
					if _, ok := computeruse.AdapterNamed(s); !ok {
						return errors.New("must be auto, pixels, norm1000 or unit")
					}
				}
				return nil
			}},
		{Key: computer.SettingAutoApproveCents, Category: "computer", Screen: settings.ScreenErrands, Type: settings.Int, Default: int64(0),
			Description: "Spend limit in cents: a computer task's checkout at most this much is approved without " +
				"asking (the progress card says so). 0 = always ask.",
			Validate: func(v any) error {
				if n, ok := v.(int64); ok && n < 0 {
					return errors.New("must be 0 or more")
				}
				return nil
			}},
	}
}

// computerApprovals mints the loop's approval tokens (piece 5).
type computerApprovals struct{ m *Module }

func (a computerApprovals) Mint(ctx context.Context, hh, nodeID, runID, digest string) (string, error) {
	return a.m.mintApproval(ctx, hh, nodeID, runID, digest, 0)
}

// computerExec is the loop's executor: the agent's computer tools on the run's computer.
type computerExec struct {
	m     *Module
	store *computer.Store
}

// node is the computer a run is on.
func (e computerExec) node(ctx context.Context, runID string) (*computer.Run, error) {
	run, err := e.store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.NodeID == "" {
		return nil, errors.New("the task has no computer")
	}
	return run, nil
}

// onServer is the run as the server browser's executor takes it, when it runs there (not on a
// computer); an error when it can't.
func (e computerExec) onServer(run *computer.Run) (serverbrowser.Run, bool, error) {
	if run.NodeID != computer.ServerBrowserNode {
		return serverbrowser.Run{}, false, nil
	}
	if e.m.browserExec == nil {
		return serverbrowser.Run{}, true, errors.New("Jarvis's own browser isn't running")
	}
	if run.UserID == nil {
		return serverbrowser.Run{}, true, errors.New("Jarvis's own browser browses for a member, and this task has none")
	}
	return serverbrowser.Run{ID: run.ID, HouseholdID: run.HouseholdID, UserID: *run.UserID}, true, nil
}

// errNoServerFiles: the server's browser has no computer's files.
var errNoServerFiles = errors.New("this task runs in Jarvis's own browser, which has no files of yours")

func toArgs(v any) *pyjson.Object {
	b, _ := json.Marshal(v)
	o, err := pyjson.Loads(string(b))
	if obj, ok := o.(*pyjson.Object); ok && err == nil {
		return obj
	}
	return pyjson.NewObject()
}

// nodeFailure is a tool output's failure, or nil when it succeeded.
func nodeFailure(out *pyjson.Object) error {
	if out == nil {
		return errors.New("no answer")
	}
	if v, ok := out.Get("success"); ok && v == false {
		msg := strings.TrimSpace(pyjson.Str(firstOf(out, "error", "message")))
		if msg == "" {
			msg = "the computer reported a failure"
		}
		if code := pyjson.Str(firstOf(out, "error_code")); code != "" {
			return &computerToolErr{code: code, msg: msg}
		}
		return errors.New(msg)
	}
	return nil
}

type computerToolErr struct{ code, msg string }

func (e *computerToolErr) Error() string { return e.msg }

func firstOf(o *pyjson.Object, keys ...string) any {
	for _, k := range keys {
		if v, ok := o.Get(k); ok && v != nil {
			return v
		}
	}
	return ""
}

func (e computerExec) Observe(ctx context.Context, o computer.Observe) (computer.Observation, error) {
	run, err := e.node(ctx, o.RunID)
	if err != nil {
		return computer.Observation{}, err
	}
	if sr, ok, err := e.onServer(run); ok {
		if err != nil {
			return computer.Observation{}, err
		}
		return e.m.browserExec.Observe(ctx, sr, o)
	}
	args := map[string]any{"run_id": o.RunID, "target": o.Target, "snapshot": o.Snapshot, "screenshot": o.Screenshot}
	nodes := errandNodes{e.m}
	out, imgs, err := nodes.RunToolImages(ctx, run.NodeID, computeruse.ToolObserve, toArgs(args), run.UserID, computerObserveTimeout)
	if err != nil {
		return computer.Observation{}, err
	}
	var te *computerToolErr
	if ferr := nodeFailure(out); errors.As(ferr, &te) && te.code == "invalid_argument" && (o.StartURL != "" || o.Target.Site != "") &&
		strings.Contains(te.msg, "no window") {
		// The task's first look: open its window where the user said, else on the site.
		args["url"] = o.StartURL
		if o.StartURL == "" {
			args["url"] = "https://" + o.Target.Site
		}
		out, imgs, err = nodes.RunToolImages(ctx, run.NodeID, computeruse.ToolObserve, toArgs(args), run.UserID, computerObserveTimeout)
		if err != nil {
			return computer.Observation{}, err
		}
	}
	if err := nodeFailure(out); err != nil {
		return computer.Observation{}, err
	}
	var parsed struct {
		URL      string `json:"url"`
		Title    string `json:"title"`
		App      string `json:"app"`
		Text     string `json:"text"`
		Snapshot *struct {
			Gen      int                       `json:"gen"`
			Elements []computeruse.SnapElement `json:"elements"`
		} `json:"snapshot"`
		Capture *struct {
			CaptureID string `json:"capture_id"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"capture"`
	}
	if err := json.Unmarshal([]byte(pyjson.Dumps(out, false)), &parsed); err != nil {
		return computer.Observation{}, fmt.Errorf("unreadable observation: %w", err)
	}
	obs := computer.Observation{URL: parsed.URL, Title: parsed.Title, App: parsed.App, Text: parsed.Text}
	if parsed.Snapshot != nil {
		obs.Gen = parsed.Snapshot.Gen
		for _, el := range parsed.Snapshot.Elements {
			obs.Elements = append(obs.Elements, computer.Element{Ref: el.Ref, Role: el.Role, Name: el.Name, Value: el.Value,
				Type: el.Type, Autocomplete: el.Autocomplete, State: el.State, Secure: el.Element().Secure,
				Context: el.Context, Position: el.Position, Target: el.Target})
		}
	}
	if len(imgs) > 0 && parsed.Capture != nil {
		obs.Image = &computer.Image{MIME: imgs[0].MIME, Data: imgs[0].Data, CaptureID: parsed.Capture.CaptureID,
			Width: parsed.Capture.Width, Height: parsed.Capture.Height}
	}
	return obs, nil
}

func (e computerExec) Act(ctx context.Context, b computer.Batch) (computer.ActResult, error) {
	run, err := e.node(ctx, b.RunID)
	if err != nil {
		return computer.ActResult{}, err
	}
	if sr, ok, err := e.onServer(run); ok {
		if err != nil {
			return computer.ActResult{}, err
		}
		return e.m.browserExec.Act(ctx, sr, b)
	}
	args := map[string]any{"run_id": b.RunID, "target": b.Target, "actions": b.Actions,
		"blocked": map[string]any{"sites": []string{}, "apps": []string{}}}
	if b.Resume {
		args["resume"] = true
	}
	out, _, err := errandNodes{e.m}.RunToolImages(ctx, run.NodeID, computeruse.ToolAct, toArgs(args), run.UserID, computerActTimeout)
	if err != nil {
		return computer.ActResult{}, err
	}
	var parsed struct {
		Results []computer.StepResult `json:"results"`
		Paused  bool                  `json:"paused"`
	}
	if err := json.Unmarshal([]byte(pyjson.Dumps(out, false)), &parsed); err != nil {
		return computer.ActResult{}, fmt.Errorf("unreadable result: %w", err)
	}
	if len(parsed.Results) == 0 {
		if err := nodeFailure(out); err != nil {
			return computer.ActResult{}, err
		}
	}
	return computer.ActResult{Results: parsed.Results, Paused: parsed.Paused}, nil
}

// OpenFile opens one of the user's files by its name on the run's computer, through the agent's
// desktop_open: the agent finds it in the user's own folders and opens a document on a single
// match. cc never sends a path.
func (e computerExec) OpenFile(ctx context.Context, runID, name string) (computer.OpenResult, error) {
	run, err := e.node(ctx, runID)
	if err != nil {
		return computer.OpenResult{}, err
	}
	if run.NodeID == computer.ServerBrowserNode {
		return computer.OpenResult{}, errNoServerFiles
	}
	out := errandNodes{e.m}.RunTool(ctx, run.NodeID, "desktop_open", toArgs(map[string]any{"target": name}), run.UserID, "", computerObserveTimeout)
	var parsed struct {
		Opened     string   `json:"opened"`
		Folder     string   `json:"folder"`
		Status     string   `json:"status"`
		Candidates []string `json:"candidates"`
		Launched   string   `json:"launched"`
	}
	if err := json.Unmarshal([]byte(pyjson.Dumps(out, false)), &parsed); err != nil {
		return computer.OpenResult{}, fmt.Errorf("unreadable answer: %w", err)
	}
	switch {
	case parsed.Status == "ambiguous_file":
		return computer.OpenResult{Candidates: parsed.Candidates}, nil
	case parsed.Status == "awaiting_confirmation":
		return computer.OpenResult{NeedsConfirm: true}, nil
	case parsed.Opened != "" && parsed.Folder != "":
		return computer.OpenResult{Opened: parsed.Opened, Folder: parsed.Folder}, nil
	}
	// Not a file of the user's: nothing was opened as one (an app of that name may have been
	// launched, which is not what a file prerequisite asked for).
	return computer.OpenResult{}, nodeFailure(out)
}

func (e computerExec) Files(ctx context.Context, f computer.Files) (computer.FileInfo, error) {
	run, err := e.node(ctx, f.RunID)
	if err != nil {
		return computer.FileInfo{}, err
	}
	if sr, ok, err := e.onServer(run); ok {
		if err != nil {
			return computer.FileInfo{}, err
		}
		return e.m.browserExec.Files(ctx, sr, f) // its Downloads only
	}
	out := errandNodes{e.m}.RunTool(ctx, run.NodeID, computeruse.ToolFiles,
		toArgs(map[string]any{"run_id": f.RunID, "op": f.Op, "path": f.Path}), run.UserID, "", computerObserveTimeout)
	if err := nodeFailure(out); err != nil {
		return computer.FileInfo{}, err
	}
	var parsed struct {
		Path    string `json:"path"`
		Bytes   int64  `json:"bytes"`
		Text    string `json:"text"`
		Entries []struct {
			Name  string `json:"name"`
			Dir   bool   `json:"dir"`
			Bytes int64  `json:"bytes"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(pyjson.Dumps(out, false)), &parsed); err != nil {
		return computer.FileInfo{}, fmt.Errorf("unreadable files answer: %w", err)
	}
	info := computer.FileInfo{Path: parsed.Path, Bytes: parsed.Bytes, Text: parsed.Text}
	for _, en := range parsed.Entries {
		info.Entries = append(info.Entries, computer.FileEntry{Name: en.Name, Dir: en.Dir, Bytes: en.Bytes})
	}
	return info, nil
}

func (e computerExec) Stop(ctx context.Context, runID string) {
	run, err := e.node(ctx, runID)
	if err != nil {
		return
	}
	if run.NodeID == computer.ServerBrowserNode {
		if e.m.browserExec != nil {
			e.m.browserExec.Stop(ctx, runID)
		}
		return
	}
	out := errandNodes{e.m}.RunTool(ctx, run.NodeID, computeruse.ToolStop, toArgs(map[string]any{"run_id": runID}),
		run.UserID, "", computerStopTimeout)
	if err := nodeFailure(out); err != nil {
		e.m.deps.Log.Warn("cc: computer_stop", "run", runID, "node", run.NodeID, "err", err)
	}
}

// formDetails are the saved details a website's form may get (COMPUTER-CONTROL.md C13): who the
// user is and how to reach them. Anything else (medical, a vehicle, a custom field) is asked
// for on the phone when a form wants it.
var formDetails = map[string]bool{"full_name": true, "email": true, "callback_number": true,
	"street": true, "city": true, "state": true, "postal_code": true}

// computerDetails are userID's saved details a browser task may type by placeholder. PII:
// the values go to the computer only, never to a model or a log.
func (m *Module) computerDetails(ctx context.Context, userID *int64) []computer.Detail {
	if userID == nil {
		return nil
	}
	v, err := m.settings.Get(ctx, phone.SettingCallContext, settings.Scope{UserID: *userID})
	if err != nil {
		return nil
	}
	var out []computer.Detail
	for _, f := range phone.ParseCallContext(v.Value) {
		if !formDetails[f.Key] {
			continue
		}
		out = append(out, computer.Detail{Key: f.Key, Label: f.Label, Value: f.Value})
		if f.Key == "full_name" {
			// Forms ask for the name in two fields as often as one.
			if i := strings.LastIndex(f.Value, " "); i > 0 {
				out = append(out, computer.Detail{Key: "given_name", Label: "First name", Value: f.Value[:i]},
					computer.Detail{Key: "family_name", Label: "Last name", Value: f.Value[i+1:]})
			}
		}
	}
	return out
}
