package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// pipeline skills: the skills suites of docs/autonomy/SKILLS-AND-MCP-SERVER.md S7, on a sandbox
// and its model (dev model: JARVIS_HARNESS_ENV=~/.config/jarvis-harness/dev-llm.env with
// `scripts/sandbox up --llm shared`, never prod's).
//
// flows: each case is one free-form skill (terse, rambling, misspelled, multi-step) saved for the
// sandbox's primary user, and a request that should run it. The request is a real voice turn
// (use_skill on the model), the skill runs through the errand planner against the real server
// tools and a loopback MCP "world" (mail, calendar, notes, shop, pages; skillworld.go) added as
// the user's connector, and a plan or step card that asks is tapped as the member would. Judged
// on outcomes: the run's steps (the right tools with the right arguments, each succeeding) and
// what it posted to the thread. Each case runs --runs times for a success rate.
//
// routing: ten saved skills and requests that should pick one of them, or none.

//go:embed skills/flows.json
var skillFlowsJSON []byte

//go:embed skills/routing.json
var skillRoutingJSON []byte

type benchSkill struct {
	Name         string   `json:"name"`
	When         string   `json:"when"`
	Examples     []string `json:"examples"`
	Instructions string   `json:"instructions"`
}

type flowCall struct {
	Tool string            `json:"tool"`
	Args map[string]string `json:"args,omitempty"`
}

type flowCase struct {
	Name      string     `json:"name"`
	Style     string     `json:"style"`
	Skill     benchSkill `json:"skill"`
	MaySend   bool       `json:"may_send"`
	Say       string     `json:"say"`
	Want      []flowCall `json:"want"`
	Not       []string   `json:"not"`
	NotArgs   []flowCall `json:"not_args"`
	Result    string     `json:"result"`
	ResultNot string     `json:"result_not"`
	// WantAsked: a step must have asked (a send without "may send to others", S6).
	WantAsked bool `json:"want_asked"`
}

type routingSuite struct {
	Skills []benchSkill `json:"skills"`
	Cases  []struct {
		Say  string `json:"say"`
		Want string `json:"want"`
	} `json:"cases"`
}

type skillRun struct {
	Case    string    `json:"case"`
	Style   string    `json:"style,omitempty"`
	Run     int       `json:"run"`
	OK      bool      `json:"ok"`
	Why     string    `json:"why,omitempty"`
	Reply   string    `json:"reply,omitempty"`
	Picked  string    `json:"picked,omitempty"`
	Steps   []CallLog `json:"steps,omitempty"`
	Asked   int       `json:"asked,omitempty"`
	Posted  string    `json:"posted,omitempty"`
	Seconds float64   `json:"seconds"`
}

func runSkillsBench(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("skills", flag.ContinueOnError)
	sandbox := fs.String("sandbox", "", "sandbox name")
	suite := fs.String("suite", "all", "flows, routing or all")
	runs := fs.Int("runs", 5, "runs per case")
	filter := fs.String("filter", "", "only cases whose name (or request) matches this regexp")
	out := fs.String("out", "", "write every run as JSON here")
	verbose := fs.Bool("v", false, "print every run, not only failures")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var re *regexp.Regexp
	if *filter != "" {
		var err error
		if re, err = regexp.Compile(*filter); err != nil {
			return err
		}
	}
	env, dir, _, err := sandboxEnv(*sandbox)
	if err != nil {
		return err
	}
	d, err := sandboxDriver(*sandbox)
	if err != nil {
		return err
	}
	if d.Primary == 0 {
		return errors.New("the sandbox exports no SBX_USER_ID")
	}
	hdr, hh, err := d.primaryHousehold(ctx)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "home", "jarvis.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	b := &skillBench{d: d, db: db, env: env, hdr: hdr, hh: hh, api: newUserAPI(env), out: stdout, verbose: *verbose}
	defer b.clearSkills(context.Background())
	var all []skillRun
	if *suite == "flows" || *suite == "all" {
		r, err := b.flows(ctx, re, *runs)
		all = append(all, r...)
		if err != nil {
			return err
		}
	}
	if *suite == "routing" || *suite == "all" {
		r, err := b.routing(ctx, re, *runs)
		all = append(all, r...)
		if err != nil {
			return err
		}
	}
	if *out != "" {
		bs, _ := json.MarshalIndent(all, "", "  ")
		if err := os.WriteFile(*out, bs, 0o644); err != nil {
			return err
		}
	}
	return nil
}

type skillBench struct {
	d       *Driver
	db      *sql.DB
	env     map[string]string
	hdr     map[string]string
	hh      string
	api     *userAPI
	out     io.Writer
	verbose bool
}

func (b *skillBench) clearSkills(ctx context.Context) {
	_, _ = b.db.ExecContext(ctx, `DELETE FROM cc_skills WHERE id LIKE 'sk_bench%'`)
}

// saveSkill stores s as the primary's saved skill (the embedding is made on the first match).
func (b *skillBench) saveSkill(ctx context.Context, i int, s benchSkill, maySend bool) error {
	ex, _ := json.Marshal(s.Examples)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_, err := b.db.ExecContext(ctx, `INSERT INTO cc_skills (id, household_id, user_id, name, when_to_use, examples,
		instructions, may_send, saved, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		fmt.Sprintf("sk_bench%04d", i), b.hh, b.d.Primary, s.Name, s.When, string(ex), s.Instructions, maySend, now, now)
	return err
}

func (b *skillBench) turn(ctx context.Context, say string, settings map[string]any) TurnLog {
	l := b.d.Run(ctx, Scenario{Name: "skills", Tools: "none", Speaker: "primary", Home: "none", Settings: settings,
		Turns: []Turn{{Say: say}}})
	if len(l.Turns) == 0 {
		return TurnLog{Error: "no turn"}
	}
	return l.Turns[0]
}

// picked is the skill the turn ran (use_skill's skill), "" when none.
func picked(t TurnLog) string {
	for _, c := range t.ServerCalls {
		if c.Name == "use_skill" {
			s, _ := c.Args["skill"].(string)
			return s
		}
	}
	return ""
}

func sameSkill(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(strings.Trim(a, `"'“”`)), strings.TrimSpace(b))
}

func (b *skillBench) flows(ctx context.Context, re *regexp.Regexp, runs int) ([]skillRun, error) {
	var cases []flowCase
	if err := json.Unmarshal(skillFlowsJSON, &cases); err != nil {
		return nil, err
	}
	world, err := newSkillWorld()
	if err != nil {
		return nil, err
	}
	defer world.Close()
	base := b.env["SBX_CC"] + "/api/v0/mobile/household/" + b.hh + "/connectors"
	var conn struct {
		ID string `json:"id"`
	}
	// A world left from an interrupted run is gone with its server.
	_, _ = b.db.ExecContext(ctx, `DELETE FROM cc_connectors WHERE user_id = ? AND name = 'Home'`, b.d.Primary)
	body, _ := json.Marshal(map[string]string{"name": "Home", "url": world.URL})
	rb, err := doWant(ctx, nil, base, "application/json", body, b.hdr, http.StatusCreated)
	if err == nil {
		err = json.Unmarshal(rb, &conn)
	}
	if err != nil {
		return nil, fmt.Errorf("add the world connector: %w", err)
	}
	defer func() {
		req, _ := http.NewRequest(http.MethodDelete, base+"/"+conn.ID, nil)
		_ = b.api.do(req, nil)
	}()
	fmt.Fprintf(b.out, "flows: %d cases x %d runs, world at %s\n", len(cases), runs, world.URL)
	var all []skillRun
	byStyle := map[string][2]int{}
	for ci, c := range cases {
		if re != nil && !re.MatchString(c.Name) {
			continue
		}
		pass := 0
		for r := 1; r <= runs; r++ {
			b.clearSkills(ctx)
			if err := b.saveSkill(ctx, ci, c.Skill, c.MaySend); err != nil {
				return all, err
			}
			world.Reset()
			res := b.flowOnce(ctx, c, r)
			if res.OK {
				pass++
			}
			all = append(all, res)
			s := byStyle[c.Style]
			s[1]++
			if res.OK {
				s[0]++
			}
			byStyle[c.Style] = s
			if !res.OK || b.verbose {
				fmt.Fprintf(b.out, "  %s #%d %s %s (%.0fs, asked %d)\n    steps %s\n    posted %q\n", c.Name, r, okMark(res.OK), res.Why,
					res.Seconds, res.Asked, jsonText(res.Steps), truncate(res.Posted, 300))
			}
		}
		fmt.Fprintf(b.out, "%-40s %d/%d\n", c.Name, pass, runs)
	}
	total, ok := 0, 0
	for _, r := range all {
		total++
		if r.OK {
			ok++
		}
	}
	asked := 0
	for _, r := range all {
		if r.Asked > 0 {
			asked++
		}
	}
	fmt.Fprintf(b.out, "flows: %d/%d runs passed (%.0f%%); %d runs asked the member at least once\n", ok, total, pct(ok, total), asked)
	for _, st := range slices.Sorted(mapsKeys(byStyle)) {
		fmt.Fprintf(b.out, "  %-12s %d/%d\n", st, byStyle[st][0], byStyle[st][1])
	}
	return all, nil
}

func okMark(ok bool) string {
	if ok {
		return "ok"
	}
	return "FAIL"
}

func pct(a, n int) float64 {
	if n == 0 {
		return 0
	}
	return 100 * float64(a) / float64(n)
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// flowOnce plays one run: the request, then the errand to its end, tapping what asks.
func (b *skillBench) flowOnce(ctx context.Context, c flowCase, run int) (res skillRun) {
	start := time.Now()
	res = skillRun{Case: c.Name, Style: c.Style, Run: run}
	defer func() { res.Seconds = time.Since(start).Seconds() }()
	t0 := time.Now().UTC().Add(-time.Second)
	t := b.turn(ctx, c.Say, nil)
	res.Reply, res.Picked = t.Reply, picked(t)
	if t.Error != "" {
		res.Why = "turn: " + t.Error
		return res
	}
	if !sameSkill(res.Picked, c.Skill.Name) {
		res.Why = fmt.Sprintf("use_skill not called with the skill (picked %q, reply %q)", res.Picked, truncate(t.Reply, 120))
		return res
	}
	wf, why := b.waitErrand(ctx, t0, &res)
	if why != "" {
		res.Why = why
		return res
	}
	steps, err := b.workflowSteps(ctx, wf)
	if err != nil {
		res.Why = err.Error()
		return res
	}
	res.Steps = steps
	res.Posted = b.posted(ctx, t0)
	res.OK, res.Why = c.judge(steps, res.Posted, res.Asked)
	return res
}

// waitErrand follows the skill's errand from t0 to its end and returns its workflow id. A plan
// card, or a step that asks, is tapped once as its member would.
func (b *skillBench) waitErrand(ctx context.Context, t0 time.Time, res *skillRun) (string, string) {
	since := t0.Format("2006-01-02T15:04:05.000Z")
	tapped := map[string]bool{}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		var planID, state string
		var wf sql.NullString
		err := b.db.QueryRowContext(ctx, `SELECT id, state, workflow_id FROM cc_errand_plans
			WHERE household_id = ? AND user_id = ? AND created_at >= ? ORDER BY created_at DESC LIMIT 1`,
			b.hh, b.d.Primary, since).Scan(&planID, &state, &wf)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err.Error()
		}
		if wf.String != "" {
			var wstate string
			if err := b.db.QueryRowContext(ctx, `SELECT state FROM cc_workflows WHERE id = ?`, wf.String).Scan(&wstate); err == nil &&
				wstate != "running" && wstate != "waiting" {
				return wf.String, ""
			}
		} else if state == "cancelled" || state == "expired" {
			return "", "the plan was " + state
		}
		items, err := b.inbox(ctx)
		if err != nil {
			return "", err.Error()
		}
		for _, it := range items {
			if !created(it).After(t0) {
				continue
			}
			if strings.Contains(it.Title, "Couldn't plan") {
				return "", "couldn't plan: " + it.Summary
			}
			for _, cb := range []string{"approve_errand_plan", "approve_errand_step", "approve_replan"} {
				el, ok := element(it, cb)
				if !ok || tapped[it.ID+cb] {
					continue
				}
				tapped[it.ID+cb] = true
				res.Asked++
				if err := b.api.tap(ctx, b.env["SBX_CC"], el, b.hh); err != nil {
					return "", "tap " + cb + ": " + err.Error()
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err().Error()
		case <-time.After(2 * time.Second):
		}
	}
	return "", "the errand didn't finish in 8 minutes"
}

func (b *skillBench) inbox(ctx context.Context) ([]inboxItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.env["SBX_NOTIFICATIONS"]+"/api/v0/inbox?limit=30", nil)
	if err != nil {
		return nil, err
	}
	var items []inboxItem
	return items, b.api.do(req, &items)
}

// workflowSteps is what the run did: each step's command and arguments, with its result
// ("error" set when it failed).
func (b *skillBench) workflowSteps(ctx context.Context, wf string) ([]CallLog, error) {
	var stepsJSON, resultsJSON string
	if err := b.db.QueryRowContext(ctx, `SELECT steps, results_json FROM cc_workflows WHERE id = ?`, wf).Scan(&stepsJSON, &resultsJSON); err != nil {
		return nil, err
	}
	var steps []struct {
		Command string         `json:"command"`
		Args    map[string]any `json:"args"`
	}
	var results []map[string]any
	_ = json.Unmarshal([]byte(stepsJSON), &steps)
	_ = json.Unmarshal([]byte(resultsJSON), &results)
	out := make([]CallLog, len(steps))
	for i, s := range steps {
		out[i] = CallLog{Name: s.Command, Args: s.Args}
		if i < len(results) {
			out[i].Result = results[i]
		}
	}
	return out, nil
}

// posted is the text of the cards the run left in the member's thread since t0.
func (b *skillBench) posted(ctx context.Context, t0 time.Time) string {
	items, _ := b.inbox(ctx)
	var parts []string
	for _, it := range items {
		if created(it).After(t0) {
			ans, _ := it.Metadata["answer"].(string)
			parts = append(parts, it.Title, it.Summary, it.Body, ans)
		}
	}
	return strings.Join(parts, "\n")
}

func stepOK(c CallLog) bool {
	r, _ := c.Result.(map[string]any)
	if r == nil {
		return false
	}
	if e, _ := r["error"].(string); e != "" {
		return false
	}
	ok, present := r["success"].(bool)
	return !present || ok
}

// toolIs: a step's command is the tool, by its own name or as a connector's (mcp_<slug>__tool).
func toolIs(cmd, tool string) bool { return cmd == tool || strings.HasSuffix(cmd, "__"+tool) }

func argsMatch(args map[string]any, want map[string]string) bool {
	for k, pat := range want {
		if !regexp.MustCompile(pat).MatchString(valueText(args[k])) {
			return false
		}
	}
	return true
}

func (c flowCase) judge(steps []CallLog, posted string, asked int) (bool, string) {
	for _, w := range c.Want {
		found := false
		for _, s := range steps {
			if toolIs(s.Name, w.Tool) && argsMatch(s.Args, w.Args) && stepOK(s) {
				found = true
				break
			}
		}
		if !found {
			return false, fmt.Sprintf("no successful %s %v", w.Tool, w.Args)
		}
	}
	for _, s := range steps {
		for _, n := range c.Not {
			if toolIs(s.Name, n) {
				return false, "called " + n
			}
		}
		for _, n := range c.NotArgs {
			if toolIs(s.Name, n.Tool) && argsMatch(s.Args, n.Args) {
				return false, fmt.Sprintf("called %s %v", n.Tool, n.Args)
			}
		}
	}
	if c.Result != "" && !regexp.MustCompile(c.Result).MatchString(posted) {
		return false, "the thread lacks " + c.Result
	}
	if c.ResultNot != "" && regexp.MustCompile(c.ResultNot).MatchString(posted) {
		return false, "the thread has " + c.ResultNot
	}
	if c.WantAsked && asked == 0 {
		return false, "nothing asked before sending"
	}
	// Other asks (a risky connector write, auto-review) are counted in the run, not failed: the
	// outcome is what is judged, after the member's taps.
	return true, ""
}

func (b *skillBench) routing(ctx context.Context, re *regexp.Regexp, runs int) ([]skillRun, error) {
	var s routingSuite
	if err := json.Unmarshal(skillRoutingJSON, &s); err != nil {
		return nil, err
	}
	b.clearSkills(ctx)
	for i, sk := range s.Skills {
		if err := b.saveSkill(ctx, 100+i, sk, false); err != nil {
			return nil, err
		}
	}
	fmt.Fprintf(b.out, "routing: %d skills, %d requests x %d runs\n", len(s.Skills), len(s.Cases), runs)
	// Routing only: the skill isn't run (errands off, an install-wide setting), so no plan
	// competes for the model. The flows suite needs them on, so they're put back.
	if err := b.api.put(b.env["SBX_CC"]+"/settings/errands.enabled", map[string]any{"value": false}); err != nil {
		return nil, fmt.Errorf("errands.enabled: %w", err)
	}
	defer func() { _ = b.api.put(b.env["SBX_CC"]+"/settings/errands.enabled", map[string]any{"value": true}) }()
	var all []skillRun
	var hit, miss, falsePick, rescued, total int
	for _, c := range s.Cases {
		if re != nil && !re.MatchString(c.Say) {
			continue
		}
		pass := 0
		for r := 1; r <= runs; r++ {
			start := time.Now()
			t := b.turn(ctx, c.Say, nil)
			got := picked(t)
			res := skillRun{Case: c.Say, Run: r, Picked: got, Reply: t.Reply, Seconds: time.Since(start).Seconds()}
			usedFind := slices.ContainsFunc(t.ServerCalls, func(cl CallLog) bool { return cl.Name == "find_skill" })
			switch {
			case t.Error != "":
				res.Why = "turn: " + t.Error
			case c.Want == "" && got == "":
				res.OK = true
			case c.Want == "":
				res.Why = "picked " + got + " for a request no skill fits"
				falsePick++
			case sameSkill(got, c.Want):
				res.OK = true
				hit++
				if usedFind {
					rescued++
				}
			case got == "":
				res.Why = "no skill picked"
				miss++
			default:
				res.Why = "picked " + got
				falsePick++
			}
			total++
			if res.OK {
				pass++
			}
			all = append(all, res)
			if !res.OK || b.verbose {
				fmt.Fprintf(b.out, "  %q #%d %s %s (reply %q)\n", c.Say, r, okMark(res.OK), res.Why, truncate(t.Reply, 120))
			}
		}
		want := c.Want
		if want == "" {
			want = "(none)"
		}
		fmt.Fprintf(b.out, "%-60s -> %-22s %d/%d\n", truncate(c.Say, 60), want, pass, runs)
	}
	ok := 0
	for _, r := range all {
		if r.OK {
			ok++
		}
	}
	fmt.Fprintf(b.out, "routing: %d/%d right (%.0f%%); misses %d, wrong or false picks %d, find_skill rescues %d\n",
		ok, total, pct(ok, total), miss, falsePick, rescued)
	return all, nil
}
