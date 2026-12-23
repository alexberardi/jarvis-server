package errands

import (
	"context"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// standingEnv is a running tenv with the real policy over the database, autonomy OFF (the
// default) and standing tasks on, and quick_search and email registered.
func standingEnv(t *testing.T) (*tenv, *policy.Store, []MenuEntry) {
	e := newTenv(t, true)
	e.set[SettingStanding] = true
	store := &policy.Store{DB: e.d}
	e.s.Policy, e.s.Rules = &policy.Policy{Rules: store}, store
	e.tools.Register(&fakeTool{name: "quick_search", def: toolDef("quick_search", "Search"),
		result: servertools.Obj("message", "3 stories")})
	e.tools.Register(&fakeTool{name: "email", def: toolDef("email", "Email"), result: servertools.Obj("message", "sent")})
	return e, store, append(weatherMenu(t), MenuEntry{Command: "quick_search", Args: pyjson.NewObject()},
		MenuEntry{Command: "email", Args: pyjson.NewObject()})
}

func (e *tenv) draftFor(sched, every string, menu []MenuEntry) {
	e.t.Helper()
	if err := e.s.DraftErrand(context.Background(), DraftRequest{HouseholdID: hh, NodeID: "node-1", UserID: ptr(7),
		Goal: "top 3 AI news stories", Menu: menu, ScheduleID: sched, SetupEvery: every}); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
}

func (e *tenv) newestPlan() *planRow {
	e.t.Helper()
	var id string
	if err := e.d.Read.QueryRow(`SELECT id FROM cc_errand_plans ORDER BY rowid DESC LIMIT 1`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	p, _ := e.s.getPlan(context.Background(), id, hh)
	return p
}

func buttonLabels(md map[string]any) []string {
	var out []string
	for _, el := range md["interactive_elements"].([]any) {
		out = append(out, el.(map[string]any)["label"].(string))
	}
	return out
}

func schedRules(t *testing.T, s *policy.Store, sched string) []string {
	t.Helper()
	rules, err := s.ListRules(context.Background(), hh)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rules {
		if r.ScopeKind == policy.ScopeSchedule && r.ScopeID == sched {
			out = append(out, r.Tool)
		}
	}
	return out
}

func TestStandingTaskApprovedOnceRunsOnItsOwn(t *testing.T) {
	e, store, menu := standingEnv(t)
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the top AI news", `{"query": "top 3 AI news today"}`)))
	e.draftFor("sch_1", "every day", menu)
	setup := e.newestPlan()
	cards := e.cards.all()
	if len(cards) != 1 || cards[0].Title != standingTitlePrefix+"AI news" || setup.State != "draft" || setup.ScheduleID != "sch_1" {
		t.Fatalf("cards %v, plan %+v", e.cards.titles(), setup)
	}
	if got := strings.Join(buttonLabels(cards[0].Metadata), "|"); got != "Run this every day|Not now" {
		t.Fatalf("buttons = %s", got)
	}
	if e.nodes.ran() != nil {
		t.Fatal("the setup ran something")
	}
	if r := e.tap(CallbackApproveStanding, map[string]any{"plan_id": setup.ID, "revision": 1, "others": false}); !r.Success {
		t.Fatalf("approve: %+v", r)
	}
	if got := strings.Join(schedRules(t, store, "sch_1"), ","); got != "quick_search" || e.planState(setup.ID) != "launched" {
		t.Fatalf("rules %q, setup %s", got, e.planState(setup.ID))
	}
	// The schedule fires: the run goes on its own, autonomy off and no tap.
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the top AI news", `{"query": "top 3 AI news today"}`)))
	e.draftFor("sch_1", "", menu)
	run := e.newestPlan()
	if run.WorkflowID == "" || e.wfState(run.WorkflowID) != "done" || e.wf(run.WorkflowID).Kind != KindAutorun {
		t.Fatalf("run = %+v (cards %v)", run, e.cards.titles())
	}
	if !hasTitlePrefix(e.cards.all(), ranTitlePrefix) {
		t.Fatalf("cards = %v", e.cards.titles())
	}
	if up, _ := e.cards.update(run.InboxItemID); !strings.Contains(up.Body, "because you approved this standing task") {
		t.Fatalf("ran card body %q", up.Body)
	}
	// Another member can't approve for this schedule; a stale tap is handled.
	if r := e.s.handleApproveStanding(context.Background(), CallbackContext{HouseholdID: hh, UserID: 8,
		Data: map[string]any{"plan_id": setup.ID}}); r.Success {
		t.Fatalf("another member approved: %+v", r)
	}
}

func TestStandingTaskAsksForWhatsNew(t *testing.T) {
	e, store, menu := standingEnv(t)
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the news", `{"query": "AI news"}`),
		step("email", "Email it to Bob", `{"action": "send", "to": "bob@example.com"}`),
		step("make_phone_call", "Call Costco", `{"business": "Costco", "goal": "gas price"}`)))
	e.draftFor("sch_1", "every Friday", menu)
	setup := e.newestPlan()
	card := e.cards.all()[0]
	if got := strings.Join(buttonLabels(card.Metadata), "|"); got != "Run this every Friday|Run this every Friday, sending included|Not now" {
		t.Fatalf("buttons = %s", got)
	}
	if !strings.Contains(card.Body, "Call Costco (asks every time)") || !strings.Contains(card.Body, "Email it to Bob (sends to someone else") {
		t.Fatalf("body = %q", card.Body)
	}
	e.tap(CallbackApproveStanding, map[string]any{"plan_id": setup.ID, "revision": 1, "others": false})
	if got := strings.Join(schedRules(t, store, "sch_1"), ","); got != "quick_search" {
		t.Fatalf("rules = %q: sending or the call was approved", got)
	}
	// A fire with a new step asks on the plan card, naming it, with "allow from now on".
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the news", `{"query": "AI news"}`),
		step("get_news", "Read the headlines", `{}`)))
	e.draftFor("sch_1", "", menu)
	run := e.newestPlan()
	last := e.cards.all()[len(e.cards.all())-1]
	if run.State != "draft" || !strings.Contains(last.Body, "haven't approved: Read the headlines") ||
		buttonLabels(last.Metadata)[0] != "Run, and allow from now on" {
		t.Fatalf("plan %s, card %q %v", run.State, last.Body, buttonLabels(last.Metadata))
	}
	if r := e.tap(CallbackApprove, map[string]any{"plan_id": run.ID, "revision": 1, "allow_from_now_on": true}); !r.Success {
		t.Fatalf("run: %+v", r)
	}
	e.idle()
	if got := strings.Join(schedRules(t, store, "sch_1"), ","); got != "get_news,quick_search" {
		t.Fatalf("rules = %q", got)
	}
}

func TestStandingTasksOffAskEachTime(t *testing.T) {
	e, _, menu := standingEnv(t)
	e.set[SettingStanding] = false
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the news", `{"query": "AI news"}`)))
	e.draftFor("sch_1", "every day", menu)
	if !hasTitlePrefix(e.cards.all(), planTitlePrefix) || hasTitlePrefix(e.cards.all(), standingTitlePrefix) {
		t.Fatalf("cards = %v", e.cards.titles())
	}
}

type noReviewer struct{}

func (noReviewer) Review(context.Context, string, policy.Action) (bool, string, error) {
	return false, "Searches for something else", nil
}

// Auto-review still checks every standing-task step: a "no" asks, and the card says why rather
// than calling the step new.
func TestStandingTaskAutoReviewStillAsks(t *testing.T) {
	e, store, menu := standingEnv(t)
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the news", `{"query": "AI news"}`)))
	e.draftFor("sch_1", "every day", menu)
	e.tap(CallbackApproveStanding, map[string]any{"plan_id": e.newestPlan().ID, "revision": 1})
	e.s.Policy = &policy.Policy{Rules: store, Review: noReviewer{}}
	e.llm.say("plan", planJSON("AI news", step("quick_search", "Find the news", `{"query": "AI news"}`)))
	e.draftFor("sch_1", "", menu)
	last := e.cards.all()[len(e.cards.all())-1]
	if e.newestPlan().State != "draft" || !strings.Contains(last.Body, "a check wanted you to look first (Find the news: Searches for something else)") ||
		strings.Contains(last.Body, "haven't approved") {
		t.Fatalf("card %q", last.Body)
	}
}

// A plan with nothing an approval can cover gets a card saying it asks each time, not silence
// after the tool promised a plan.
func TestStandingTaskNothingToApprove(t *testing.T) {
	e, _, menu := standingEnv(t)
	e.llm.say("plan", planJSON("Book", step("quick_search", "Call the dentist's office", `{"query": "x", "business": "Dr. Lee"}`)))
	e.draftFor("sch_1", "every week", menu)
	cards := e.cards.all()
	last := cards[len(cards)-1]
	if !strings.HasPrefix(last.Title, standingTitlePrefix) || !strings.Contains(last.Body, "needs your OK each time (Call the dentist's office)") ||
		last.Metadata["interactive_elements"] != nil {
		t.Fatalf("card %q %q %v", last.Title, last.Body, last.Metadata)
	}
}
