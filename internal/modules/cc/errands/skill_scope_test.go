package errands

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
)

func (e *tenv) draftSkill(goal string, menu []MenuEntry, k *SkillScope) *planRow {
	e.t.Helper()
	if err := e.s.DraftErrand(context.Background(), DraftRequest{HouseholdID: hh, NodeID: "node-1", UserID: ptr(int64(7)),
		Goal: goal, Menu: menu, Skill: k}); err != nil {
		e.t.Fatal(err)
	}
	e.idle()
	return e.onlyPlan()
}

// S6: a saved skill's run carries its scope, so its steps don't ask even with autonomy off and
// past the 3-step autorun cap; a send to others still asks, unless the skill may send.
func TestSkillRunAutoruns(t *testing.T) {
	e, menu := autorunEnv(t)
	e.set[SettingAutonomous] = false
	e.s.Policy = &policy.Policy{}
	e.llm.say("plan", planJSON("Four things", step("get_weather", "Weather", ""), step("get_news", "News", ""),
		step("remember", "Remember", `{"content": "x"}`), step("quick_search", "Search", `{"query": "x"}`)))
	p := e.draftSkill("do my morning skill", menu, &SkillScope{ID: "sk_1"})
	if titles := e.cards.titles(); len(titles) != 1 || titles[0] != "🤖 Ran on its own: Four things" {
		t.Fatalf("cards = %v", titles)
	}
	if e.planState(p.ID) != "launched" || e.wfState(p.WorkflowID) != "done" {
		t.Fatalf("plan %s wf %s", e.planState(p.ID), e.wfState(p.WorkflowID))
	}
	if got := e.s.runSkill(context.Background(), p.WorkflowID); got == nil || got.ID != "sk_1" {
		t.Fatalf("run skill = %+v", got)
	}
}

func TestSkillRunSendAsks(t *testing.T) {
	for _, maySend := range []bool{false, true} {
		e, menu := autorunEnv(t)
		e.set[SettingAutonomous] = false
		e.s.Policy = &policy.Policy{}
		e.llm.say("plan", planJSON("Tell Sam", step("get_weather", "Weather", ""),
			step("send_text", "Text Sam", `{"recipient": "Sam", "message": "rain"}`)))
		menu = append(menu, MenuEntry{Command: "send_text", Description: "Text someone", Args: mustObj(t, `{"recipient": "who", "message": "what"}`)})
		e.draftSkill("tell Sam the weather", menu, &SkillScope{ID: "sk_1", MaySend: maySend})
		want := planTitlePrefix + "Tell Sam"
		if maySend {
			want = "🤖 Ran on its own: Tell Sam"
		}
		if titles := e.cards.titles(); len(titles) == 0 || titles[0] != want {
			t.Fatalf("may send %v: cards = %v", maySend, titles)
		}
	}
}

// Without a skill, autonomy off keeps the plan card (unchanged).
func TestNoSkillAutonomyOffAsks(t *testing.T) {
	e, menu := autorunEnv(t)
	e.set[SettingAutonomous] = false
	e.s.Policy = &policy.Policy{}
	weatherAndSearch(e)
	e.draft("weather and search", ptr(int64(7)), menu)
	if titles := e.cards.titles(); len(titles) != 1 || titles[0] != planTitlePrefix+"Weather and search" {
		t.Fatalf("cards = %v", titles)
	}
}
