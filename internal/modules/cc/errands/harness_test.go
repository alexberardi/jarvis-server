package errands

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// --- fakes ---

// fakeLLM answers by prompt kind: plan, refine, replan, compose. A reply func can fail.
type fakeLLM struct {
	mu      sync.Mutex
	replies map[string][]string // kind → scripted contents (last repeats)
	errs    map[string]error
	last    map[string]string
	reqs    []llm.ChatRequest
}

func promptKind(p string) string {
	switch {
	case strings.HasPrefix(p, "You are Jarvis's errand planner revising"):
		return "refine"
	case strings.HasPrefix(p, "You are Jarvis's errand planner CONTINUING"):
		return "replan"
	case strings.HasPrefix(p, "You are Jarvis's errand planner."):
		return "plan"
	case strings.HasPrefix(p, "You check an errand plan for Jarvis"):
		return "check"
	case strings.HasPrefix(p, "You are Jarvis giving the user the FINAL report"):
		return "compose"
	case strings.HasPrefix(p, "You are Jarvis, doing a task on the user's computer"):
		return "computer"
	}
	return "?"
}

func (f *fakeLLM) say(kind string, contents ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replies == nil {
		f.replies = map[string][]string{}
	}
	f.replies[kind] = append(f.replies[kind], contents...)
}

func (f *fakeLLM) fail(kind string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]error{}
	}
	f.errs[kind] = err
}

func (f *fakeLLM) Chat(ctx context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	resp, err := f.chat(req)
	if err == nil && resp.Content == hangs {
		// Generation that never ends on its own: only the caller's context stops it (the llm
		// module reports a cancelled request as an opaque internal error).
		<-ctx.Done()
		return nil, errors.New("Internal error: " + ctx.Err().Error())
	}
	return resp, err
}

func (f *fakeLLM) chat(req llm.ChatRequest) (*llm.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	p := *req.Messages[0].Content.Text
	kind := promptKind(p)
	if err := f.errs[kind]; err != nil {
		return nil, err
	}
	list := f.replies[kind]
	if len(list) == 0 {
		if c, ok := f.last[kind]; ok {
			return &llm.ChatResponse{Content: c, FinishReason: "stop"}, nil
		}
		if kind == "compose" {
			return nil, errors.New("no compose scripted")
		}
		return &llm.ChatResponse{Content: ""}, nil
	}
	c := list[0]
	f.replies[kind] = list[1:]
	if f.last == nil {
		f.last = map[string]string{}
	}
	f.last[kind] = c
	if c == thoughtOut {
		return &llm.ChatResponse{Content: "", FinishReason: "length"}, nil
	}
	return &llm.ChatResponse{Content: c, FinishReason: "stop"}, nil
}

// thoughtOut scripts a reply where thinking used the whole max_tokens: no content, finish
// "length".
const thoughtOut = "\x00thought-out"

// hangs scripts a reply that never arrives until the request's context ends.
const hangs = "\x00hangs"

func (f *fakeLLM) requests(kind string) []llm.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []llm.ChatRequest
	for _, r := range f.reqs {
		if promptKind(*r.Messages[0].Content.Text) == kind {
			out = append(out, r)
		}
	}
	return out
}

type nodeCall struct {
	node, command string
	args          string
	user          *int64
	voice         string
}

type fakeNodes struct {
	mu       sync.Mutex
	calls    []nodeCall
	outputs  map[string]*pyjson.Object // command → output
	commands []*pyjson.Object
	report   bool
	// hold, when set, makes every RunTool wait until it is closed; entered counts the calls that
	// reached it.
	hold    chan struct{}
	entered atomic.Int32
}

func (f *fakeNodes) RunTool(_ context.Context, node, cmd string, args *pyjson.Object, uid *int64, voice string, _ time.Duration) *pyjson.Object {
	if f.hold != nil {
		f.entered.Add(1)
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, nodeCall{node, cmd, pyjson.Dumps(args, true), uid, voice})
	if o, ok := f.outputs[cmd]; ok {
		return o
	}
	return servertools.Obj("success", true, "message", cmd+" ok")
}

func (f *fakeNodes) RunToolImages(ctx context.Context, node, cmd string, args *pyjson.Object, uid *int64, timeout time.Duration) (*pyjson.Object, []ToolImage, error) {
	return f.RunTool(ctx, node, cmd, args, uid, "", timeout), nil, nil
}

func (f *fakeNodes) ReportCommands(context.Context, string, time.Duration) ([]*pyjson.Object, bool) {
	return f.commands, f.report
}

func (f *fakeNodes) ran() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, c.command)
	}
	return out
}

type fakeCards struct {
	mu      sync.Mutex
	n       int
	posted  []Card
	ids     []string
	updated map[string]Card
	gone    map[string]bool
}

func (f *fakeCards) Post(_ context.Context, c Card) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := "item-" + string(rune('0'+f.n))
	f.posted = append(f.posted, c)
	f.ids = append(f.ids, id)
	return id
}

func (f *fakeCards) Update(_ context.Context, id string, c Card) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone[id] {
		return false
	}
	if f.updated == nil {
		f.updated = map[string]Card{}
	}
	f.updated[id] = c
	return true
}

func (f *fakeCards) all() []Card {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Card(nil), f.posted...)
}

func (f *fakeCards) titles() []string {
	var out []string
	for _, c := range f.all() {
		out = append(out, c.Title)
	}
	return out
}

type fakeSettings map[string]bool

func (f fakeSettings) Int(context.Context, string, settings.Scope) int64 { return 0 }

// String: no slot setting stored, i.e. auto, so every feature keeps its own default label.
func (f fakeSettings) String(context.Context, string, settings.Scope) string { return "" }

// withSlot answers one slot setting, for the per-feature model choice.
type withSlot struct {
	fakeSettings
	key, slot string
}

func (s withSlot) String(_ context.Context, key string, _ settings.Scope) string {
	if key == s.key {
		return s.slot
	}
	return ""
}

func (f fakeSettings) Bool(_ context.Context, key string, _ settings.Scope) bool {
	if v, ok := f[key]; ok {
		return v
	}
	switch key {
	case SettingEnabled, settingMemoryEnabled, settingRecallEnabled:
		return true
	}
	return false
}

type fakePhone struct {
	mu       sync.Mutex
	enabled  bool
	placed   []ErrandCall
	fail     bool
	status   map[string]CallOutcome
	declined []string
}

func (f *fakePhone) Enabled(context.Context, string) bool { return f.enabled }

func (f *fakePhone) PlaceErrandCall(_ context.Context, c ErrandCall) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return "", errors.New("no number")
	}
	f.placed = append(f.placed, c)
	return "sess-" + c.Business, nil
}

func (f *fakePhone) CallStatus(_ context.Context, id string) (CallOutcome, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.status[id]
	return o, ok, nil
}

func (f *fakePhone) DeclineErrandCalls(_ context.Context, wf string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.declined = append(f.declined, wf)
	return true, nil
}

// fakeTool is a server tool with a canned result.
type fakeTool struct {
	name   string
	def    *pyjson.Object
	result any
	mu     sync.Mutex
	turns  []servertools.Turn
	args   []string
}

func (t *fakeTool) Name() string               { return t.name }
func (t *fakeTool) Definition() *pyjson.Object { return t.def }
func (t *fakeTool) Execute(_ context.Context, c servertools.Call, turn servertools.Turn) (any, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.turns = append(t.turns, turn)
	t.args = append(t.args, pyjson.Dumps(c.Args, true))
	return t.result, nil
}

func toolDef(name, desc string, props ...any) *pyjson.Object {
	return servertools.Obj("type", "function", "function", servertools.Obj("name", name, "description", desc,
		"parameters", servertools.Obj("type", "object", "properties", servertools.Obj(props...))))
}

// fakePolicy answers per tool and target ("tool|target", then "tool"; default ask) and counts its
// calls.
type fakePolicy struct {
	mu       sync.Mutex
	verdicts map[string]policy.Verdict
	calls    []policy.Action
}

func (f *fakePolicy) Decide(_ context.Context, _ string, a policy.Action) policy.Verdict {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, a)
	if v, ok := f.verdicts[a.Tool+"|"+a.Target]; ok && a.Target != "" {
		return v
	}
	if v, ok := f.verdicts[a.Tool]; ok {
		return v
	}
	return policy.Verdict{Effect: policy.Ask, Reason: "no rule; asks by default"}
}

func (f *fakePolicy) set(tool string, v policy.Verdict) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.verdicts == nil {
		f.verdicts = map[string]policy.Verdict{}
	}
	f.verdicts[tool] = v
}

func (f *fakePolicy) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeActivity records the autonomy events.
type fakeActivity struct {
	mu     sync.Mutex
	events []policy.Event
	slow   map[string]time.Duration // outcome → how long its Record takes
}

func (f *fakeActivity) Record(_ context.Context, e policy.Event) error {
	f.mu.Lock()
	d := f.slow[e.Outcome]
	f.mu.Unlock()
	time.Sleep(d)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
	return nil
}

func (f *fakeActivity) RecordTx(ctx context.Context, _ *sql.Tx, e policy.Event) error {
	return f.Record(ctx, e)
}

func (f *fakeActivity) slowDown(outcome string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.slow == nil {
		f.slow = map[string]time.Duration{}
	}
	f.slow[outcome] = d
}

func (f *fakeActivity) all() []policy.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]policy.Event(nil), f.events...)
}

// --- environment ---

type tenv struct {
	t      *testing.T
	s      *Service
	d      *db.DB
	q      *queue.Queue
	llm    *fakeLLM
	nodes  *fakeNodes
	cards  *fakeCards
	phone  *fakePhone
	tools  *servertools.Registry
	set    fakeSettings
	policy *fakePolicy
	act    *fakeActivity
	cancel context.CancelFunc
}

// ccMigrations reads the cc module's migrations from disk (the errands package has no embed of
// its own).
func ccMigrations(*testing.T) fs.FS { return os.DirFS(filepath.Join("..", "migrations")) }

const hh = "hh-1"

func migrateTenvDB(ctx context.Context, d *db.DB) error {
	if err := db.Migrate(ctx, d, "cc", ccMigrations(nil)); err != nil {
		return err
	}
	return db.Migrate(ctx, d, queue.MigrationModule, queue.Migrations())
}

// migratedDB is a freshly migrated database file, built once per test binary: under -race
// migrating was most of each test's time and the package neared go test's 10-minute limit,
// so each tenv starts from a copy (as cc's newEnv does).
var migratedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "cc-errands-db-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(dir, "migrate.db"))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if err := migrateTenvDB(ctx, d); err != nil {
		return nil, err
	}
	out := filepath.Join(dir, "template.db")
	if _, err := d.Write.ExecContext(ctx, `VACUUM INTO ?`, out); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
})

func newTenv(t *testing.T, start bool) *tenv {
	t.Helper()
	ctx := context.Background()
	b, err := migratedDB()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "j.db")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := migrateTenvDB(ctx, d); err != nil { // a no-op on the copy: proves it is current
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := queue.New(d, log)
	q.PollInterval = 10 * time.Millisecond
	e := &tenv{t: t, d: d, q: q, llm: &fakeLLM{}, nodes: &fakeNodes{outputs: map[string]*pyjson.Object{}},
		cards: &fakeCards{}, phone: &fakePhone{status: map[string]CallOutcome{}}, tools: servertools.NewRegistry(),
		set: fakeSettings{}, policy: &fakePolicy{}, act: &fakeActivity{}}
	e.s = &Service{DB: d, Log: log, LLM: e.llm, Tools: e.tools, Settings: e.set, Nodes: e.nodes, Cards: e.cards,
		Phone: e.phone, Policy: e.policy, Activity: e.act, Timezone: func(context.Context, string) string { return "America/New_York" }}
	e.s.Register(q)
	if start {
		qctx, cancel := context.WithCancel(ctx)
		e.cancel = cancel
		t.Cleanup(func() { cancel(); q.Wait() })
		q.Start(qctx)
	}
	return e
}

// waitFor polls cond until it holds; the deadline is only a hang guard (a job retried after
// an error waits out a 2 s backoff first).
func (e *tenv) waitFor(what string, cond func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("timed out waiting for %s", what)
}

// idle waits until the run has nothing left to do: no plan, resume or replan job queued or
// running. Every step enqueues its successor before its own job finishes, so the count never
// drops to zero mid-run. Deadline and expiry jobs are timers due long after the test, which
// fires them itself. A job retried after an error stays queued (its run_at in the future)
// and is waited for, rather than mistaken for idle.
func (e *tenv) idle() {
	e.t.Helper()
	e.waitFor("queue idle", func() bool {
		var n int
		_ = e.d.Read.QueryRow(`SELECT COUNT(*) FROM platform_jobs WHERE state IN ('queued','running') AND type NOT IN (?, ?)`,
			JobDeadline, JobExpire).Scan(&n)
		return n == 0
	})
}

func (e *tenv) planState(id string) string {
	var s string
	_ = e.d.Read.QueryRow(`SELECT state FROM cc_errand_plans WHERE id = ?`, id).Scan(&s)
	return s
}

func (e *tenv) onlyPlan() *planRow {
	e.t.Helper()
	var id string
	if err := e.d.Read.QueryRow(`SELECT id FROM cc_errand_plans`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	p, err := e.s.getPlan(context.Background(), id, hh)
	if err != nil || p == nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *tenv) wf(id string) *workflowRow {
	e.t.Helper()
	w, err := e.s.loadWorkflow(context.Background(), id)
	if err != nil || w == nil {
		e.t.Fatalf("workflow %s: %v", id, err)
	}
	return w
}

func (e *tenv) wfState(id string) string {
	var s string
	_ = e.d.Read.QueryRow(`SELECT state FROM cc_workflows WHERE id = ?`, id).Scan(&s)
	return s
}

// planJSON is a planner reply.
func planJSON(summary string, steps ...string) string {
	return `{"summary": "` + summary + `", "steps": [` + strings.Join(steps, ", ") + `]}`
}

func step(cmd, label string, args string) string {
	if args == "" {
		args = "{}"
	}
	return `{"command": "` + cmd + `", "args": ` + args + `, "label": "` + label + `"}`
}

// draft plans goal through the queue and returns the drafted plan.
func (e *tenv) draft(goal string, uid *int64, menu []MenuEntry) *planRow {
	e.t.Helper()
	if err := e.s.DraftErrand(context.Background(), DraftRequest{HouseholdID: hh, NodeID: "node-1", UserID: uid,
		Goal: goal, Menu: menu}); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
	return e.onlyPlan()
}

func (e *tenv) tap(cb string, data map[string]any) CallbackResult {
	e.t.Helper()
	return e.s.Callbacks()[cb](context.Background(), CallbackContext{HouseholdID: hh, UserID: 7, Data: data})
}

func ptr(v int64) *int64 { return &v }

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var _ = sql.ErrNoRows
