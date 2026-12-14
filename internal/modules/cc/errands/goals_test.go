package errands

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
)

// A goal's errand keeps its goal_id from draft to run; when the run ends the goal hears, and
// GoalErrands lists it with its run's state.
func TestGoalErrandReportsBack(t *testing.T) {
	e := newTenv(t, true)
	var mu sync.Mutex
	var heard []ChildReport
	e.s.GoalChild = func(_ context.Context, goalID, h string, r ChildReport) {
		mu.Lock()
		defer mu.Unlock()
		if goalID == "gl_1" && h == hh {
			heard = append(heard, r)
		}
	}
	e.llm.say("plan", planJSON("Weather", step("get_weather", "Check weather", "")))
	e.llm.say("compose", "Rain tomorrow.")
	e.nodes.outputs["get_weather"] = servertools.Obj("success", true)
	if err := e.s.DraftErrand(context.Background(), DraftRequest{HouseholdID: hh, NodeID: "node-1", UserID: ptr(7),
		Goal: "weather", Menu: weatherMenu(t), GoalID: "gl_1"}); err != nil {
		t.Fatal(err)
	}
	e.idle()
	p := e.onlyPlan()
	launch(t, e, p)
	e.idle()
	mu.Lock()
	got := append([]ChildReport(nil), heard...)
	mu.Unlock()
	if len(got) != 1 || got[0].Status != "success" || got[0].Message != "Rain tomorrow." {
		t.Fatalf("heard %+v", got)
	}
	list, err := e.s.GoalErrands(context.Background(), hh, "gl_1", time.Time{})
	if err != nil || len(list) != 1 || list[0].State != "done" || list[0].Calls {
		t.Fatalf("goal errands %+v %v", list, err)
	}
	if other, _ := e.s.GoalErrands(context.Background(), "hh-other", "gl_1", time.Time{}); len(other) != 0 {
		t.Fatal("another household's goal errands leaked")
	}
}
