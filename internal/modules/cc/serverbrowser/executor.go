package serverbrowser

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
)

// The executor runs a browser computer task in its member's server browser
// (docs/autonomy/ALWAYS-ON.md G5): what the desktop agent's computer_observe and computer_act do
// over the extension, here over CDP, with the same element layer (page.js) and the same rules
// (computeruse.CheckBrowserStep). Each run has its own tab.

//go:embed page.js
var pageJS string

// pageFuncs are page.js's functions, each the extension's own.
var pageFuncs = []string{"snapCollect", "snapCommit", "actDo", "extractText"}

const (
	snapshotMax   = 300  // the agent's DefaultSnapshotMax
	pageTextChars = 3000 // the agent's pageTextChars
	actValueMax   = 2000 // the extension's FILL_MAX
	worldName     = "jarvis"
)

// Waits (vars for the tests): a page's load after opening it; after an action, the pause before
// looking, the poll until two snapshots match, and the most it waits in all.
var (
	loadWait     = 10 * time.Second
	actSettle    = 700 * time.Millisecond
	actPoll      = 400 * time.Millisecond
	actSettleMax = 4 * time.Second
)

// Run is the task a call is for.
type Run struct {
	ID, HouseholdID string
	UserID          int64
}

// Executor drives the pool's browsers. Verify spends an approval token minted for exactly the
// action's digest (cc's cc_computer_approvals, bound to the server browser).
type Executor struct {
	Pool   *Pool
	Verify func(ctx context.Context, hh, token, digest string) bool

	mu   sync.Mutex
	runs map[string]*tab
	subs map[*Browser]bool
}

// tab is one run's tab and what the executor knows of it.
type tab struct {
	mu       sync.Mutex
	b        *Browser
	target   string // the target id, which is also its main frame's id
	session  string // written under both mu and Executor.mu
	world    int    // the isolated world's context id in the current document; 0: make one
	url      string
	snap     *computeruse.Snapshot
	acted    bool // an action ran since the last snapshot
	captures int
	loaded   chan struct{}
	live     live // under Executor.mu (live.go)
	run      Run  // the run the tab is for, set when its browser opens
}

func (e *Executor) tabFor(id string) *tab {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.runs == nil {
		e.runs = map[string]*tab{}
	}
	t := e.runs[id]
	if t == nil {
		t = &tab{loaded: make(chan struct{}, 1)}
		e.runs[id] = t
	}
	return t
}

// browser is the run's member's browser with the run's tab open in it: a browser that was
// stopped (idle) and started again has lost the tab, which is opened again where it was.
func (e *Executor) browser(ctx context.Context, r Run, t *tab) error {
	b, err := e.Pool.Get(ctx, r.UserID)
	if err != nil {
		return err
	}
	t.run = r
	if t.b == b && t.session != "" {
		return nil
	}
	e.mu.Lock()
	if e.subs == nil {
		e.subs = map[*Browser]bool{}
	}
	fresh := !e.subs[b]
	if fresh {
		e.subs[b] = true
		b.OnEvent(e.route)
	}
	e.mu.Unlock()
	if fresh {
		// Downloads land in the member's folder (Files lists it as Downloads), for the errand's
		// result in the inbox (decision 5).
		dir := e.Pool.Downloads(r.UserID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := b.Call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "allow", "downloadPath": dir}, nil); err != nil {
			return err
		}
	}
	var tgt struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &tgt); err != nil {
		return err
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": tgt.TargetID, "flatten": true}, &att); err != nil {
		return err
	}
	e.mu.Lock() // route reads session under e.mu
	t.b, t.target, t.session, t.world, t.snap = b, tgt.TargetID, att.SessionID, 0, nil
	e.mu.Unlock()
	if err := b.Call(ctx, t.session, "Page.enable", nil, nil); err != nil {
		return err
	}
	e.mu.Lock()
	e.castLocked(t) // watched before the browser restarted
	e.mu.Unlock()
	if t.url != "" {
		return e.navigate(ctx, t, t.url)
	}
	return nil
}

// route hands a tab its load events and screencast frames (on the read goroutine: never
// blocks).
func (e *Executor) route(ev Event) {
	if ev.Method != "Page.loadEventFired" && ev.Method != "Page.screencastFrame" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, t := range e.runs {
		if t.session != ev.SessionID {
			continue
		}
		if ev.Method == "Page.screencastFrame" {
			t.frame(ev.Params)
			continue
		}
		select {
		case t.loaded <- struct{}{}:
		default:
		}
	}
}

// navigate loads rawURL in t and waits (≤ loadWait) for it to load.
func (e *Executor) navigate(ctx context.Context, t *tab, rawURL string) error {
	select { // an old load
	case <-t.loaded:
	default:
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := t.b.Call(ctx, t.session, "Page.navigate", map[string]any{"url": rawURL}, &nav); err != nil {
		return err
	}
	prev := t.url
	t.url, t.snap, t.world = rawURL, nil, 0
	if nav.ErrorText == "net::ERR_ABORTED" {
		// The address was a file: it went to Downloads and the page stayed where it was (a
		// start address that is one leaves a blank page, not one to open again).
		t.url = cmp.Or(prev, "about:blank")
		return nil
	}
	if nav.ErrorText != "" {
		return fmt.Errorf("the page didn't load (%s)", nav.ErrorText)
	}
	select {
	case <-t.loaded:
	case <-time.After(loadWait):
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// eval runs page.js's call in t's isolated world (made again for a new document) and decodes
// its value into out.
func (e *Executor) eval(ctx context.Context, t *tab, call string, out any) error {
	for try := 0; ; try++ {
		if t.world == 0 {
			var w struct {
				ID int `json:"executionContextId"`
			}
			if err := t.b.Call(ctx, t.session, "Page.createIsolatedWorld", map[string]any{"frameId": t.target, "worldName": worldName}, &w); err != nil {
				return err
			}
			t.world = w.ID
		}
		var res struct {
			Result struct {
				Value json.RawMessage `json:"value"`
			} `json:"result"`
			Exception *struct {
				Text string `json:"text"`
			} `json:"exceptionDetails"`
		}
		err := t.b.Call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": pageJS + "\n;" + call,
			"contextId": t.world, "returnByValue": true}, &res)
		var ce *Error
		if errors.As(err, &ce) && strings.Contains(ce.Message, "context") && try == 0 {
			t.world = 0 // the document changed: its world went with it
			continue
		}
		if err != nil {
			return err
		}
		if res.Exception != nil {
			return fmt.Errorf("the page script failed: %s", res.Exception.Text)
		}
		return json.Unmarshal(res.Result.Value, out)
	}
}

func jsArgs(a ...any) string {
	b, _ := json.Marshal(a)
	return strings.TrimSuffix(strings.TrimPrefix(string(b), "["), "]")
}

// snapshot lists the page's interactive elements (the main frame's) and stamps them with refs.
// shortcut: the main frame only; a page whose form is in an iframe needs a world per frame.
func (e *Executor) snapshot(ctx context.Context, t *tab) (computeruse.Snapshot, error) {
	gen := int(time.Now().UnixMilli() % 1_000_000_000)
	if t.snap != nil && gen <= t.snap.Gen {
		gen = t.snap.Gen + 1
	}
	var p struct {
		Token    string                    `json:"token"`
		URL      string                    `json:"url"`
		Title    string                    `json:"title"`
		Elements []computeruse.SnapElement `json:"elements"`
	}
	if err := e.eval(ctx, t, "snapCollect("+jsArgs(gen, snapshotMax, false)+")", &p); err != nil {
		return computeruse.Snapshot{}, err
	}
	var committed struct {
		OK bool `json:"ok"`
	}
	if err := e.eval(ctx, t, "snapCommit("+jsArgs(gen, map[string][2]int{p.Token: {0, len(p.Elements)}})+")", &committed); err != nil {
		return computeruse.Snapshot{}, err
	}
	if !committed.OK {
		return computeruse.Snapshot{}, errors.New("the page changed while it was read")
	}
	for i := range p.Elements {
		p.Elements[i].Ref = fmt.Sprintf("e%d", i+1) // snapCollect's k: 1, 2, … in order (one frame)
	}
	s := computeruse.Snapshot{Gen: gen, URL: p.URL, Title: p.Title, Elements: p.Elements}
	computeruse.CleanSnapshot(&s, snapshotMax)
	return s, nil
}

// quietSnapshot snapshots a page an action just ran on once it has stopped changing (the agent's
// quietSnapshot: what a press fetches arrives after the press).
func (e *Executor) quietSnapshot(ctx context.Context, t *tab) (computeruse.Snapshot, error) {
	deadline := time.Now().Add(actSettleMax)
	wait := actSettle
	var s computeruse.Snapshot
	var err error = errors.New("the page didn't settle")
	for {
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(wait):
		}
		next, nerr := e.snapshot(ctx, t)
		if nerr == nil && err == nil && computeruse.SameSnapshot(s, next) {
			return next, nil
		}
		if nerr == nil {
			s, err = next, nil
		}
		wait = actPoll
		if !time.Now().Before(deadline) {
			return s, err
		}
	}
}

// Observe opens the task's page on its first look (its start address, else its site), then
// snapshots it, reads its text and, when asked, screenshots it.
func (e *Executor) Observe(ctx context.Context, r Run, o computer.Observe) (computer.Observation, error) {
	t := e.tabFor(r.ID)
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := e.browser(ctx, r, t); err != nil {
		return computer.Observation{}, err
	}
	if t.url == "" {
		start := o.StartURL
		if start == "" && o.Target.Site != "" {
			start = "https://" + o.Target.Site
		}
		if start == "" {
			return computer.Observation{}, errors.New("the task has no page to start on")
		}
		if code, why := computeruse.CheckOpen(start, nil); code != "" {
			return computer.Observation{}, errors.New(why)
		}
		if err := e.navigate(ctx, t, start); err != nil {
			return computer.Observation{}, err
		}
	}
	var s computeruse.Snapshot
	var err error
	if t.acted {
		s, err = e.quietSnapshot(ctx, t)
	} else {
		s, err = e.snapshot(ctx, t)
	}
	if err != nil {
		return computer.Observation{}, err
	}
	t.snap, t.acted = &s, false
	if s.URL != "" {
		t.url = s.URL
	}
	obs := computer.Observation{URL: s.URL, Title: s.Title, Gen: s.Gen}
	for _, el := range s.Elements {
		obs.Elements = append(obs.Elements, computer.Element{Ref: el.Ref, Role: el.Role, Name: el.Name, Value: el.Value,
			Type: el.Type, Autocomplete: el.Autocomplete, State: el.State, Secure: el.Element().Secure,
			Context: el.Context, Position: el.Position, Target: el.Target})
	}
	var text struct {
		Text string `json:"text"`
	}
	if err := e.eval(ctx, t, "extractText("+jsArgs(pageTextChars)+")", &text); err == nil {
		obs.Text = computeruse.Defang(text.Text) // best effort, as on the agent
	}
	var robot struct {
		Captcha bool `json:"captcha"`
	}
	if err := e.eval(ctx, t, "robotCheck()", &robot); err == nil && robot.Captcha {
		obs.HandOff = computer.HandOffCaptcha
	}
	if o.Screenshot {
		var shot struct {
			Data string `json:"data"`
		}
		if err := t.b.Call(ctx, t.session, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 80}, &shot); err != nil {
			return computer.Observation{}, err
		}
		data, err := base64.StdEncoding.DecodeString(shot.Data)
		if err != nil {
			return computer.Observation{}, err
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return computer.Observation{}, fmt.Errorf("the screenshot is unreadable: %w", err)
		}
		t.captures++
		obs.Image = &computer.Image{MIME: "image/jpeg", Data: data, CaptureID: fmt.Sprintf("cap_%d", t.captures),
			Width: cfg.Width, Height: cfg.Height}
	}
	return obs, nil
}

// Act runs the batch's actions in order, each after the checks every browser executor makes,
// stopping at the first that fails. While a viewer has taken the tab over it does nothing and
// answers Paused; the batch that resumes the run (the Paused card's Continue) hands it back.
func (e *Executor) Act(ctx context.Context, r Run, b computer.Batch) (computer.ActResult, error) {
	switch {
	case b.Target.Kind != "browser":
		return computer.ActResult{}, errors.New("the server's browser does browser tasks only")
	case len(b.Actions) == 0:
		return computer.ActResult{}, errors.New("no actions")
	case len(b.Actions) > computeruse.MaxBatch:
		return computer.ActResult{}, fmt.Errorf("%d actions, at most %d per call", len(b.Actions), computeruse.MaxBatch)
	}
	t := e.tabFor(r.ID)
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := e.browser(ctx, r, t); err != nil {
		return computer.ActResult{}, err
	}
	if b.Resume {
		e.HandBack(r.ID)
	}
	var out computer.ActResult
	for i, a := range b.Actions {
		if e.held(r.ID) {
			out.Paused = true
			break
		}
		res := e.step(ctx, r, t, b.Target, i, a)
		out.Results = append(out.Results, res)
		if !res.OK {
			break
		}
		if a.Kind != "wait" && a.Kind != "screenshot" && a.Kind != "navigate" {
			t.acted = true
		}
	}
	return out, nil
}

// step is the agent's step(): validate, find the element in the last snapshot, the rules, the
// approval, then do it.
func (e *Executor) step(ctx context.Context, r Run, t *tab, target computeruse.Target, i int, a computeruse.Action) computer.StepResult {
	fail := func(code, format string, args ...any) computer.StepResult {
		return computer.StepResult{I: i, Code: code, Error: fmt.Sprintf(format, args...)}
	}
	if err := a.Validate(); err != nil {
		return fail("invalid_action", "%v", err)
	}
	if t.url == "" {
		return fail("not_found", "the task has no window yet: observe with a url first")
	}
	tgt := target
	tgt.Kind = "browser"
	if h := computeruse.HostPort(t.url); h != "" {
		tgt.Site = h
	}
	var el *computeruse.Element
	if a.Ref != "" {
		var se *computeruse.SnapElement
		if t.snap != nil {
			se = t.snap.Find(a.Ref)
		}
		if se == nil {
			return fail("stale_ref", "%s isn't in the last snapshot: take a new one", a.Ref)
		}
		el = se.Element()
	}
	c := computeruse.CheckBrowserStep(a, el, tgt, t.url, nil)
	if c.Code != "" {
		return fail(c.Code, "%s", c.Error)
	}
	if c.Verify && (e.Verify == nil || !e.Verify(ctx, r.HouseholdID, a.Approval, a.Digest(r.ID, tgt))) {
		return fail("bad_approval", "the approval isn't valid for this action (used, expired or for another)")
	}
	if code, err := e.do(ctx, t, a, el); err != nil {
		return fail(code, "%v", err)
	}
	return computer.StepResult{I: i, OK: true}
}

// do runs one checked action (the agent's do()).
func (e *Executor) do(ctx context.Context, t *tab, a computeruse.Action, el *computeruse.Element) (string, error) {
	elementAct := func(op, value string, keys []string) (string, error) {
		if len([]rune(value)) > actValueMax {
			return "invalid_argument", fmt.Errorf("value is longer than %d characters", actValueMax)
		}
		var n int
		if _, err := fmt.Sscanf(a.Ref, "e%d", &n); err != nil || t.snap == nil {
			return "stale_ref", errors.New("take a new snapshot")
		}
		if keys == nil {
			keys = []string{}
		}
		var res struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := e.eval(ctx, t, "actDo("+jsArgs(t.snap.Gen, n, op, value, keys, false)+")", &res); err != nil {
			return "failed", err
		}
		if res.Error != "" {
			return firstNonEmpty(res.Code, "failed"), errors.New(res.Error)
		}
		e.settle(ctx, t)
		return "", nil
	}
	switch a.Kind {
	case "press":
		return elementAct("press", "", nil)
	case "set_value", "select":
		if el != nil && computeruse.IsToggle(el) {
			return elementAct("check", a.Text, nil) // a state, not a toggle
		}
		return elementAct(a.Kind, a.Text, nil)
	case "type":
		if a.Ref != "" {
			return elementAct("set_value", a.Text, nil)
		}
	case "keypress":
		var keys []string
		for _, k := range a.Keys {
			if bk, ok := computeruse.BrowserKeys[strings.ToLower(k)]; ok {
				keys = append(keys, bk)
			}
		}
		if a.Ref != "" && len(keys) == len(a.Keys) {
			return elementAct("keys", "", keys)
		}
	case "navigate":
		if code, why := computeruse.CheckOpen(a.URL, nil); code != "" {
			return code, errors.New(why)
		}
		if err := e.navigate(ctx, t, a.URL); err != nil {
			return "failed", err
		}
		return "", nil
	case "wait":
		select {
		case <-time.After(time.Duration(a.MS) * time.Millisecond):
			return "", nil
		case <-ctx.Done():
			return "timeout", ctx.Err()
		}
	case "screenshot":
		return "", nil // the next observe takes it
	}
	if a.Kind == "scroll" {
		return "browser_window", errors.New("a browser task doesn't scroll: every element of the page is already listed, " +
			"whichever part is on screen. Press the one you need by its ref; if it isn't listed, open the section or search that leads to it")
	}
	return "browser_window", fmt.Errorf("a browser task acts on page elements by ref (press, set_value, select, "+
		"keypress with a ref and Enter, Escape, Tab or arrows; navigate); %s by coordinates or at the focus is for desktop tasks", a.Kind)
}

// settle waits (≤ 5 s) for a navigation an action started, and notes where the tab is.
func (e *Executor) settle(ctx context.Context, t *tab) {
	until := time.Now().Add(5 * time.Second)
	select {
	case <-time.After(150 * time.Millisecond): // a click's navigation starts a moment later
	case <-ctx.Done():
		return
	}
	for time.Now().Before(until) {
		var res struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		err := t.b.Call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": "document.readyState", "returnByValue": true}, &res)
		if err == nil && res.Result.Value == "complete" {
			break
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
	var info struct {
		TargetInfo struct {
			URL string `json:"url"`
		} `json:"targetInfo"`
	}
	if err := t.b.Call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": t.target}, &info); err == nil && info.TargetInfo.URL != "" {
		t.url = info.TargetInfo.URL
	}
}

// Stop closes the run's tab.
func (e *Executor) Stop(ctx context.Context, runID string) {
	e.mu.Lock()
	t := e.runs[runID]
	delete(e.runs, runID)
	if t != nil {
		t.closeLiveLocked()
	}
	e.mu.Unlock()
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.b != nil && t.target != "" {
		_ = t.b.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.target}, nil)
	}
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// Files answers the loop's computer_files for a run in Jarvis's browser: only listing Downloads
// (the member's downloads folder), which is all a browser errand has.
func (e *Executor) Files(_ context.Context, r Run, f computer.Files) (computer.FileInfo, error) {
	if f.Op != "list" || f.Path != computer.DownloadsDir {
		return computer.FileInfo{}, errors.New("Jarvis's own browser only has its Downloads")
	}
	dir := e.Pool.Downloads(r.UserID)
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return computer.FileInfo{Path: dir}, nil
	}
	if err != nil {
		return computer.FileInfo{}, err
	}
	info := computer.FileInfo{Path: dir}
	for _, en := range ents {
		fi, err := en.Info()
		if err != nil || !fi.Mode().IsRegular() && !fi.IsDir() {
			continue
		}
		info.Entries = append(info.Entries, computer.FileEntry{Name: en.Name(), Dir: fi.IsDir(), Bytes: fi.Size()})
	}
	return info, nil
}

// Download opens a file in the member's downloads folder by name (Files' entry); remove deletes
// it once the errand's result has it.
func (e *Executor) Download(userID int64, name string) (f *os.File, remove func(), err error) {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return nil, nil, errors.New("not a download")
	}
	p := filepath.Join(e.Pool.Downloads(userID), name)
	if f, err = os.Open(p); err != nil {
		return nil, nil, err
	}
	return f, func() { _ = os.Remove(p) }, nil
}
