package cc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// checkinLLM answers the check-in's three calls: sorting (JSON), memories (G8) and the brief.
type checkinLLM struct {
	mu       sync.Mutex
	sort     string // the sort call's answer
	brief    string // the brief call's answer
	remember string // the memory call's answer ("" is "[]")
	recalls  []string
	sorts    []string
	briefs   []string
	asks     []llm.ChatRequest // the sort requests
}

func (f *checkinLLM) Chat(_ context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	user := *req.Messages[len(req.Messages)-1].Content.Text
	if *req.Messages[0].Content.Text == checkinMemoryPrompt {
		f.recalls = append(f.recalls, user)
		if f.remember == "" {
			return &llm.ChatResponse{Content: "[]"}, nil
		}
		return &llm.ChatResponse{Content: f.remember}, nil
	}
	if req.ResponseFormat != nil {
		f.sorts = append(f.sorts, user)
		f.asks = append(f.asks, req)
		return &llm.ChatResponse{Content: f.sort}, nil
	}
	f.briefs = append(f.briefs, user)
	if f.brief == "" {
		return nil, errors.New("model down")
	}
	return &llm.ChatResponse{Content: f.brief}, nil
}

func (f *checkinLLM) Stream(context.Context, llm.ChatRequest) (<-chan llm.Frame, error) {
	return nil, errors.New("no stream")
}

func (f *checkinLLM) Embed(context.Context, []string) (llm.Embeddings, error) {
	return llm.Embeddings{}, errors.New("no embeddings")
}

func (f *checkinLLM) calls() (sorts, briefs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sorts), len(f.briefs)
}

type checkinEnv struct {
	*sigEnv
	model   *checkinLLM
	fit     string // the background slot's model id
	mu      sync.Mutex
	asked   []any // user_id of every checkin_items query
	mailbox []any // what the email command answers for user 7
	desk    testNode
}

const checkinUser = int64(7)

func newCheckinEnv(t *testing.T) *checkinEnv {
	t.Helper()
	ce := &checkinEnv{model: &checkinLLM{}, fit: "gemma-4-26b-a4b"}
	ce.sigEnv = newSigEnv(t, func(m *Module) {
		m.LLM = ce.model
		m.Endpoints = func(context.Context, string) (llm.Endpoint, error) { return llm.Endpoint{Model: ce.fit}, nil }
	})
	ce.set(settingHouseholdTimezone, "America/New_York", sigHH)
	desk := ce.createNode("desk", sigHH)
	ce.desk = desk
	ce.respondingNode(desk, "context").set(func(op string, p map[string]any) any {
		if op == "operations" {
			return map[string]any{"ok": true, "providers": []any{map[string]any{"command_name": "email",
				"operations": []any{map[string]any{"name": "checkin_items"}}}}}
		}
		ce.mu.Lock()
		defer ce.mu.Unlock()
		ce.asked = append(ce.asked, p["user_id"])
		if p["operation"] != "checkin_items" || p["command"] != "email" {
			return map[string]any{"ok": false, "error": "no_provider"}
		}
		// The node answers as the user it was asked for: only user 7 has a mailbox here.
		if n, _ := p["user_id"].(float64); int64(n) != checkinUser {
			return map[string]any{"ok": true, "command_name": "email", "data": map[string]any{"items": []any{}}}
		}
		return map[string]any{"ok": true, "command_name": "email", "data": map[string]any{"items": ce.mailbox}}
	})
	ce.respondingNode(ce.createNode("other", "hh-other"), "context").set(func(string, map[string]any) any {
		t.Error("asked another household's node")
		return nil
	})
	return ce
}

func mail(id, from, title, snippet string) map[string]any {
	return map[string]any{"id": id, "kind": "email", "title": title, "sender": from, "snippet": snippet,
		"when": "2026-12-12T06:10:00-05:00"}
}

func (ce *checkinEnv) enable(sources ...string) {
	ce.t.Helper()
	if err := ce.m.saveCheckinMember(context.Background(), checkinMember{HouseholdID: sigHH, UserID: checkinUser,
		Sources: sources, StartHour: 7, EndHour: 22}); err != nil {
		ce.t.Fatal(err)
	}
}

func (ce *checkinEnv) run(at time.Time) {
	ce.t.Helper()
	if err := ce.m.runCheckin(context.Background(), sigHH, checkinUser, at); err != nil {
		ce.t.Fatal(err)
	}
}

var nyc, _ = time.LoadLocation("America/New_York")

// The check-in asks the household's nodes as the member, keeps a ledger so an item is sorted
// once, pushes what can't wait, and writes the morning brief from the rest.
// The sort asks for its schema as json_schema, which an engine that can holds the answer to (a
// json_object request reached no engine with it, and Gemma 26B answered in its own shape every
// time, 2026-12-13); the prompt spells the shape out for one that can't, and says what time it
// is where they live, since "now" means within the next few hours.
func TestCheckinSortAsksForTheSchemaAndTheTime(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email")
	ce.mailbox = []any{mail("m1", "School", "Pickup moved to 2pm today", "Early dismissal")}
	ce.model.sort = `{"items":[{"n":1,"decision":"now","why":"Pickup is earlier today"}]}`
	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if len(ce.model.asks) != 1 {
		t.Fatalf("%d sorts", len(ce.model.asks))
	}
	req := ce.model.asks[0]
	if rf := req.ResponseFormat; rf == nil || rf.Type != llm.ResponseSchema || len(rf.JSONSchema) == 0 {
		t.Fatalf("response_format %+v", req.ResponseFormat)
	}
	system := *req.Messages[0].Content.Text
	if !strings.Contains(system, `{"items":[{"n":1,"decision":`) {
		t.Errorf("the prompt doesn't show the answer's shape: %s", system)
	}
	if user := ce.model.sorts[0]; !strings.Contains(user, "Saturday, December 12, 9:05 AM") {
		t.Errorf("the prompt doesn't say the household's time: %s", user)
	}
}

func TestCheckinSortsOnceTellsNowAndBriefs(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email")
	ce.mailbox = []any{
		mail("m1", "Oak Property", "Lease renewal", "Please sign by Friday"),
		mail("m2", "School", "Pickup moved to 2pm today", "Early dismissal"),
		mail("m3", "Shop", "50% off socks", "Sale"),
	}
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Lease needs signing by Friday"},` +
		`{"n":2,"decision":"now","why":"Pickup is earlier today","suggest":"Leave by 1:30."},` +
		`{"n":3,"decision":"ignore","why":"Promotion"}]}`
	ce.model.brief = "**Today:** sign the lease by Friday."

	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))
	for _, u := range ce.asked {
		if n, _ := u.(float64); int64(n) != checkinUser {
			t.Fatalf("asked a node for user %v", u)
		}
	}
	items := ce.items()
	if len(items) != 2 {
		t.Fatalf("cards: %+v", items)
	}
	now, brief := items[0], items[1]
	if !strings.Contains(now.Title, "Pickup moved") || !strings.Contains(now.Summary, "Leave by 1:30") ||
		now.UserID == nil || *now.UserID != checkinUser {
		t.Fatalf("now card: %+v", now)
	}
	if !strings.Contains(brief.Body, "sign the lease") || brief.UserID == nil || *brief.UserID != checkinUser {
		t.Fatalf("brief card: %+v", brief)
	}
	sorts, briefs := ce.model.calls()
	if !strings.Contains(ce.model.sorts[0], "untrusted") || !strings.Contains(ce.model.briefs[0], "Lease renewal") ||
		strings.Contains(ce.model.briefs[0], "50% off") || strings.Contains(ce.model.briefs[0], "Pickup moved") {
		t.Fatalf("prompts: sort %q brief %q", ce.model.sorts[0], ce.model.briefs[0])
	}

	// An hour later, the same mail: nothing new to sort, the brief is done for today.
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if s, b := ce.model.calls(); s != sorts || b != briefs || len(ce.items()) != 2 {
		t.Fatalf("second run: sorts %d briefs %d cards %d", s, b, len(ce.items()))
	}

	// New mail later: sorted, nothing pushed, kept for tomorrow's brief.
	ce.mailbox = append(ce.mailbox, mail("m4", "Bank", "Statement ready", "Your statement"))
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Statement"}]}`
	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if s, _ := ce.model.calls(); s != sorts+1 || len(ce.items()) != 2 || !strings.Contains(ce.model.sorts[s-1], "Statement ready") ||
		strings.Contains(ce.model.sorts[s-1], "Lease renewal") {
		t.Fatalf("third run sorted %d: %v", s, ce.model.sorts)
	}
	ce.model.brief = ""
	ce.run(time.Date(2026, 12, 13, 7, 5, 0, 0, nyc))
	items = ce.items()
	if len(items) != 3 || !strings.Contains(items[2].Body, "Statement ready") {
		t.Fatalf("tomorrow's brief without a model lists the items: %+v", items)
	}
}

// The check-in sorts on any model (decision 2026-12-15-checkin-sorts-on-any-model; was Q8).
func TestCheckinSortsOnASmallModel(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.fit = "qwen3.5-9b"
	ce.enable("email")
	ce.mailbox = []any{mail("m1", "School", "Pickup moved", "today")}
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Pickup moved"}]}`
	ce.model.brief = "Pickup moved today."
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))
	if s, _ := ce.model.calls(); s != 1 {
		t.Fatalf("a small model sorted %d times, want 1", s)
	}
	if items := ce.items(); len(items) != 1 || !strings.Contains(items[0].Body, "Pickup moved") {
		t.Fatalf("cards: %+v", items)
	}
}

// Only the sources the member switched on are read (Q1); with none, nobody is asked.
func TestCheckinSourcesAreOptIn(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.mailbox = []any{mail("m1", "A", "Hello", "x")}
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))
	if len(ce.asked) != 0 || len(ce.items()) != 0 {
		t.Fatalf("not switched on, yet asked %v", ce.asked)
	}
	ce.enable("event")
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if s, b := ce.model.calls(); s != 0 || b != 0 || len(ce.items()) != 0 {
		t.Fatalf("mail read with only events on: sorts %d briefs %d", s, b)
	}
}

// The hourly tick runs a member only inside their hours, in the household's time zone.
func TestCheckinDueInsideHours(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email")
	due := func(at time.Time) bool {
		ms, err := ce.m.dueCheckinMembers(context.Background(), at)
		if err != nil {
			t.Fatal(err)
		}
		return len(ms) == 1 && ms[0].UserID == checkinUser
	}
	if !due(time.Date(2026, 12, 12, 7, 0, 0, 0, nyc)) || !due(time.Date(2026, 12, 12, 21, 0, 0, 0, nyc)) {
		t.Fatal("not due inside 7-22")
	}
	if due(time.Date(2026, 12, 12, 22, 0, 0, 0, nyc)) || due(time.Date(2026, 12, 12, 6, 0, 0, 0, nyc)) {
		t.Fatal("due outside 7-22")
	}
}

// Each member reads and sets only their own check-in, in a household they belong to.
func TestCheckinRoute(t *testing.T) {
	ce := newCheckinEnv(t)
	base := "/api/v0/mobile/household/" + sigHH + "/checkin"
	tok := ce.auth.addUser(checkinUser, sigHH, authn.RoleMember)
	r := ce.do("GET", base, nil, bearer(tok)).want(200)
	if b := string(r.body); !strings.Contains(b, `"sources":[]`) || !strings.Contains(b, `"start_hour":7`) ||
		!strings.Contains(b, `"end_hour":22`) || strings.Contains(b, "user_id") {
		t.Fatalf("GET default: %s", b)
	}
	ce.do("PUT", base, map[string]any{"sources": []any{"email", "event"}, "start_hour": 6, "end_hour": 21}, bearer(tok)).want(200)
	got, _ := ce.m.checkinMember(context.Background(), sigHH, checkinUser)
	if got == nil || strings.Join(got.Sources, ",") != "email,event" || got.StartHour != 6 || got.EndHour != 21 {
		t.Fatalf("stored: %+v", got)
	}
	for _, bad := range []map[string]any{
		{"sources": []any{"Email!"}}, {"sources": []any{"email"}, "start_hour": 22, "end_hour": 7},
		{"sources": []any{"email"}, "end_hour": 25}, {"sources": "email"},
	} {
		ce.do("PUT", base, bad, bearer(tok)).want(400)
	}
	other := ce.auth.addUser(99, "hh-other", authn.RoleAdmin)
	ce.do("GET", base, nil, bearer(other)).want(403)
	ce.do("PUT", base, map[string]any{"sources": []any{"email"}}, bearer(other)).want(403)
}

// Run now: a member runs their own check-in at once, and it always writes a brief, even after
// today's; forgetting what it has seen (to sort the same items again) is for staging and dev only.
func TestCheckinRunNow(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Lease"}]}`
	ce.model.brief = "Brief."
	base := "/api/v0/mobile/household/" + sigHH + "/checkin"
	tok := ce.auth.addUser(checkinUser, sigHH, authn.RoleMember)
	ce.do("POST", base+"/run", nil, bearer(tok)).want(409) // no source on yet

	ce.mailbox = []any{mail("m1", "Dana", "Lease renewal", "Sign by Friday.")}
	ce.enable("email")
	briefs := func() int {
		n := 0
		for _, it := range ce.items() {
			if it.Category == checkinCategory && strings.HasPrefix(it.Title, "Your ") {
				n++
			}
		}
		return n
	}
	ce.do("POST", base+"/run", nil, bearer(tok)).want(202)
	ce.wait()
	if s, b := ce.model.calls(); s != 1 || b != 1 || briefs() != 1 {
		t.Fatalf("first run: %d sorts, %d briefs, %d brief notes", s, b, briefs())
	}
	// Again the same day, with nothing new: no sort, and the brief already went.
	ce.do("POST", base+"/run", map[string]any{}, bearer(tok)).want(202)
	ce.wait()
	if s, _ := ce.model.calls(); s != 1 {
		t.Fatalf("sorted with nothing new: %d", s)
	}
	// Forgetting is refused on a real install, and does nothing there.
	ce.do("POST", base+"/run", map[string]any{"forget": true}, bearer(tok)).want(403)
	if r := string(ce.do("GET", base, nil, bearer(tok)).want(200).body); !strings.Contains(r, `"testing":false`) {
		t.Fatalf("GET on prod: %s", r)
	}

	ce.m.Environment = "staging"
	if r := string(ce.do("GET", base, nil, bearer(tok)).want(200).body); !strings.Contains(r, `"testing":true`) {
		t.Fatalf("GET on staging: %s", r)
	}
	ce.do("POST", base+"/run", map[string]any{"forget": true}, bearer(tok)).want(202)
	ce.wait()
	if s, b := ce.model.calls(); s != 2 || b != 2 || briefs() != 2 {
		t.Fatalf("after forgetting: %d sorts, %d briefs, %d brief notes", s, b, briefs())
	}

	other := ce.auth.addUser(99, "hh-other", authn.RoleAdmin)
	ce.do("POST", base+"/run", nil, bearer(other)).want(403)
}

// A brief written one item a line (as qwen3.5-9b writes it) keeps its lines: markdown joins
// single newlines into one paragraph.
func TestCheckinBriefKeepsItsLines(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Lease"},{"n":2,"decision":"brief","why":"Vet"}]}`
	ce.model.brief = "Sign the lease (Dana)\nCall the vet (Sam)"
	ce.mailbox = []any{mail("m1", "Dana", "Lease", "Sign it."), mail("m2", "Sam", "Vet", "Call them.")}
	ce.enable("email")
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))
	ce.wait()
	for _, it := range ce.items() {
		if it.Category == checkinCategory && strings.HasPrefix(it.Title, "Your ") {
			if !strings.Contains(it.Body, "Sign the lease (Dana)\n\nCall the vet (Sam)") {
				t.Fatalf("brief body %q", it.Body)
			}
			return
		}
	}
	t.Fatal("no brief")
}

// The digest is the caller's own latest check-in, grouped for the phone: pushed or waiting on
// them is "Needs you", the rest of the brief "Good to know", what was set aside only counted.
func TestCheckinDigest(t *testing.T) {
	ce := newCheckinEnv(t)
	base := "/api/v0/mobile/household/" + sigHH + "/checkin/digest"
	tok := ce.auth.addUser(checkinUser, sigHH, authn.RoleMember)

	var empty struct {
		Needs []any   `json:"needs_you"`
		Good  []any   `json:"good_to_know"`
		Filed int     `json:"filed"`
		Brief *string `json:"brief_at"`
	}
	if err := json.Unmarshal(ce.do("GET", base, nil, bearer(tok)).want(200).body, &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Needs == nil || empty.Good == nil || len(empty.Needs)+len(empty.Good)+empty.Filed != 0 || empty.Brief != nil {
		t.Fatalf("no check-in yet: %+v", empty)
	}

	now := ce.m.now()
	recent, old := dbTime(now.Add(-2*time.Hour)), dbTime(now.Add(-30*time.Hour))
	seed := func(uid int64, item, decision, seen, drafted, remind, reminded string) {
		t.Helper()
		null := func(s string) any {
			if s == "" {
				return nil
			}
			return s
		}
		if _, err := ce.m.deps.DB.Write.Exec(`INSERT INTO cc_checkin_items (household_id, user_id, kind, item_id,
			title, sender, snippet, seen_at, decision, why, drafted_at, remind_at, reminded_at)
			VALUES (?, ?, 'email', ?, ?, 'School', 'secret snippet', ?, ?, 'because', ?, ?, ?)`,
			sigHH, uid, item, item, seen, decision, null(drafted), null(remind), null(reminded)); err != nil {
			t.Fatal(err)
		}
	}
	future := dbTime(now.Add(24 * time.Hour))
	seed(checkinUser, "urgent", "now", recent, "", "", "")
	seed(checkinUser, "slip", "brief", recent, recent, "", "")
	seed(checkinUser, "dentist", "brief", recent, "", future, "")
	seed(checkinUser, "reminded", "brief", recent, "", recent, recent) // reminder already sent: just good to know
	seed(checkinUser, "packages", "brief", recent, "", "", "")
	seed(checkinUser, "promo", "ignore", recent, "", "", "")
	seed(checkinUser, "promo2", "ignore", recent, "", "", "")
	seed(checkinUser, "yesterday", "brief", old, "", "", "")
	seed(checkinUser, "lastweek", "ignore", old, "", "", "")
	seed(checkinUser, "unsorted", "", recent, "", "", "")
	seed(8, "bobs", "now", recent, "", "", "") // another member of the same household
	seed(8, "bobsbrief", "brief", recent, "", "", "")
	ce.enable("email")
	ce.m.keepCheckinBrief(context.Background(), sigHH, checkinUser, "body", now.Add(-time.Hour))

	r := ce.do("GET", base, nil, bearer(tok)).want(200)
	if b := string(r.body); strings.Contains(b, "secret snippet") || strings.Contains(b, "bobs") || strings.Contains(b, "user_id") {
		t.Fatalf("leaks: %s", b)
	}
	var got struct {
		Needs []checkinDigestItem `json:"needs_you"`
		Good  []checkinDigestItem `json:"good_to_know"`
		Filed int                 `json:"filed"`
		Brief string              `json:"brief_at"`
	}
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Fatal(err)
	}
	titles := func(its []checkinDigestItem) string {
		var s []string
		for _, it := range its {
			s = append(s, it.Title)
		}
		return strings.Join(s, ",")
	}
	if n := titles(got.Needs); n != "dentist,slip,urgent" {
		t.Errorf("needs you: %s", n)
	}
	if g := titles(got.Good); g != "packages,reminded" {
		t.Errorf("good to know: %s", g)
	}
	if got.Filed != 2 || got.Brief == "" {
		t.Errorf("filed %d, brief_at %q", got.Filed, got.Brief)
	}
	for _, it := range got.Needs {
		if it.Title == "slip" && !it.Drafted || it.Title == "dentist" && it.RemindAt == "" {
			t.Errorf("pending act lost: %+v", it)
		}
	}

	other := ce.auth.addUser(99, "hh-other", authn.RoleAdmin)
	ce.do("GET", base, nil, bearer(other)).want(403)
}
