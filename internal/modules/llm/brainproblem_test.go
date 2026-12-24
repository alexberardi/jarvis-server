package llm

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/brainpresets"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// N7: a live cloud brain that refuses (402: out of credit) is a brain problem until a request
// succeeds; whoever listens hears once per outage, not once per failed request.
func TestBrainProblemOutage(t *testing.T) {
	old := remoteRetryDelays
	remoteRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { remoteRetryDelays = old })

	e := setup(t)
	s := e.m.Service()
	downs := make(chan BrainProblem, 4)
	s.pmu.Lock()
	s.onBrainDown = func(p BrainProblem) { downs <- p }
	s.pmu.Unlock()

	cloud := newFakeEngine()
	t.Cleanup(cloud.close)
	e.res.set(LabelLive, Endpoint{BaseURL: cloud.srv.URL, Model: "m", Remote: true}, nil)
	ask := func() error {
		_, err := s.Chat(e.ctx, ChatRequest{Label: LabelLive, Messages: []Message{msg("user", "hi")}})
		return err
	}

	if _, ok := s.BrainProblem(); ok {
		t.Fatal("problem before any request")
	}
	cloud.script(fakeReply{Status: 402, Body: `{"error":"no credit"}`}, fakeReply{Status: 402, Body: `{}`})
	if ask() == nil || ask() == nil {
		t.Fatal("402 answered")
	}
	p, ok := s.BrainProblem()
	if !ok || p.Kind != BrainCredit || p.Provider != "" || !strings.Contains(p.Reason, "credit") || p.Since.IsZero() {
		t.Fatalf("after 402: %+v %v", p, ok)
	}
	select {
	case got := <-downs:
		if got.Kind != BrainCredit {
			t.Fatalf("told %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("nobody told")
	}
	select {
	case got := <-downs:
		t.Fatalf("told twice in one outage: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}

	// A request the caller's own fault (400) leaves the outage as it is.
	cloud.script(fakeReply{Status: 400, Body: `{}`})
	_ = ask()
	if _, ok := s.BrainProblem(); !ok {
		t.Fatal("a 400 ended the outage")
	}

	cloud.script(fakeReply{Content: "OK"})
	if err := ask(); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.BrainProblem(); ok {
		t.Fatalf("still a problem after an answer: %+v", p)
	}

	// The next outage is told again; a revoked key is its own kind.
	cloud.script(fakeReply{Status: 401, Body: `{}`})
	_ = ask()
	if p, _ := s.BrainProblem(); p.Kind != BrainKey {
		t.Fatalf("after 401: %+v", p)
	}
	select {
	case <-downs:
	case <-time.After(2 * time.Second):
		t.Fatal("second outage not told")
	}

	// The background label's failures are not the live brain's.
	cloud.script(fakeReply{Content: "OK"})
	_ = ask()
	e.res.set(LabelBackground, Endpoint{BaseURL: cloud.srv.URL, Model: "m", Remote: true}, nil)
	cloud.script(fakeReply{Status: 401, Body: `{}`})
	_, _ = s.Chat(e.ctx, ChatRequest{Label: LabelBackground, Priority: PriorityBackground, Messages: []Message{msg("user", "hi")}})
	if p, ok := s.BrainProblem(); ok {
		t.Fatalf("background refusal is a live problem: %+v", p)
	}
}

func TestBrainProblemWords(t *testing.T) {
	p := brainProblem(BrainCredit, "https://api.anthropic.com/v1")
	if p.Provider != "Claude" || p.Company != "Anthropic" || p.BillingURL == "" ||
		p.Reason != "Claude says your key has run out of credit, or is refusing requests for now." {
		t.Fatalf("%+v", p)
	}
	if p := brainProblem(BrainUnreachable, "http://192.168.1.20:11434/v1"); p.Provider != "" ||
		p.Reason != "Jarvis can't reach the computer it thinks with. Check it is switched on." {
		t.Fatalf("%+v", p)
	}
	for _, c := range brainpresets.Cloud {
		if got, ok := brainpresets.ForURL(c.URL); !ok || got.ID != c.ID || c.BillingURL == "" || c.Company == "" {
			t.Errorf("%s: %+v %v", c.ID, got, ok)
		}
	}
	// Cancelled by the caller: says nothing about the brain.
	s := NewService(ServiceConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.noteRemote(ctx, Endpoint{Label: LabelLive, Remote: true}, context.Canceled)
	if _, ok := s.BrainProblem(); ok {
		t.Fatal("a cancelled request is a problem")
	}
}

// N7: "Switch to this computer for now" ends the problem at once: it stands only while live
// thinks in the cloud, so the banner goes and speakers stop blaming the cloud brain.
func TestBrainProblemEndsWhenLiveRunsHere(t *testing.T) {
	e := setup(t, func(m *Module) {
		m.ExtraDefinitions = []settings.Definition{{Key: "llm.live.engine", Category: "engine.live", Type: settings.String, Default: "remote"}}
	})
	s := e.m.Service()
	s.pmu.Lock()
	s.problem = &BrainProblem{Kind: BrainCredit, Reason: "out of credit"}
	s.pmu.Unlock()
	if _, ok := s.BrainProblem(); !ok {
		t.Fatal("no problem while live is remote")
	}
	if err := e.m.Settings().Set(e.ctx, "llm.live.engine", "local", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.BrainProblem(); ok {
		t.Fatalf("still a problem with live on this computer: %+v", p)
	}
}
