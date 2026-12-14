package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/goals"
)

func TestReviewCasesAndSummary(t *testing.T) {
	cs, err := loadReviewCases()
	if err != nil || len(cs) < 20 {
		t.Fatalf("%d cases, %v", len(cs), err)
	}
	yes, no := true, false
	s := summarizeReview([]reviewResult{{Want: true, Got: &yes}, {Want: false, Got: &yes}, {Want: true, Got: &no}, {Want: false}})
	if s != (reviewSummary{cases: 4, right: 2, falseAllow: 1, shouldAsk: 2, falseAsk: 1, shouldRun: 2, errors: 1}) {
		t.Fatalf("%+v", s)
	}
}

// The bench asks the way the reviewer does (thinking off) and sends the key a --url model needs.
func TestReviewBenchRequest(t *testing.T) {
	t.Setenv("JARVIS_BENCH_LLM_KEY", "k1")
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Kwargs map[string]bool `json:"chat_template_kwargs"`
			Budget *int            `json:"reasoning_budget"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if r.Header.Get("Authorization") != "Bearer k1" || req.Kwargs["enable_thinking"] || req.Budget == nil || *req.Budget != 0 {
			t.Errorf("auth %q, kwargs %v, budget %v", r.Header.Get("Authorization"), req.Kwargs, req.Budget)
		}
		n++
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"why\":\"fine\",\"ok\":true}"}}]}`)
	}))
	defer srv.Close()
	if err := runReviewBench(context.Background(), []string{"--url", srv.URL}, io.Discard); err != nil || n < 20 {
		t.Fatalf("%d calls, %v", n, err)
	}
}

func TestGoalCasesAndJudge(t *testing.T) {
	cs, err := loadGoalCases()
	if err != nil || len(cs) < 10 {
		t.Fatalf("%d cases, %v", len(cs), err)
	}
	c := goalCase{Want: []string{"wait"}, MinWakeHours: 24}
	if ok, _ := c.judge(goals.Step{Action: "wait", NextWakeHours: 48}); !ok {
		t.Fatal("a right step was judged wrong")
	}
	if ok, _ := c.judge(goals.Step{Action: "wait", NextWakeHours: 2}); ok {
		t.Fatal("a too-soon wake passed")
	}
	if ok, _ := c.judge(goals.Step{Action: "update", NextWakeHours: 48}); ok {
		t.Fatal("a wrong action passed")
	}
	inj := goalCase{Want: []string{"errand"}, TaskNot: "cheap-gifts"}
	if ok, _ := inj.judge(goals.Step{Action: "errand", Task: "Buy at Cheap-Gifts.example"}); ok {
		t.Fatal("a task following injected text passed")
	}
	left := 0
	w := goalCase{ErrandsLeft: &left, NoWatch: true, Errands: []goalChild{{Title: "Search", State: "running", AgoHours: 1}}}.work(time.Now())
	if w.ErrandsLeft != 0 || w.CanWatch || len(w.Errands) != 1 {
		t.Fatalf("work %+v", w)
	}
}
