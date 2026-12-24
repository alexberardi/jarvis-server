package cc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
)

// N7: while the live cloud brain refuses, the first voice turn of the outage says so and names
// who was told; later turns of the same outage fail as before; a new outage says it again.
func TestBrainDownSpokenOnce(t *testing.T) {
	var problem *llm.BrainProblem
	ve := newVoiceEnv(t, prompts.Qwen3_8B, func(m *Module) {
		m.BrainProblem = func() (llm.BrainProblem, bool) {
			if problem == nil {
				return llm.BrainProblem{}, false
			}
			return *problem, true
		}
		m.HouseholdAdmins = func(context.Context) (map[string][]int64, error) {
			return map[string][]int64{voiceHH: {8, 7}, "hh-other": {8, 9}}, nil
		}
	})
	ve.start("c1", weatherTool)
	ask := func(path string) map[string]any {
		ve.eng.push(engineReply{status: 402, content: "no credit"})
		return ve.turn(path, "c1", "what's the weather", nil).json()
	}

	// No outage recorded (the llm layer judged the refusal the request's own fault): fails as before.
	if r := ask("/api/v0/voice/command"); r["stop_reason"] != "error" {
		t.Fatalf("no outage: %v", r)
	}
	problem = &llm.BrainProblem{Kind: llm.BrainCredit, Reason: "Claude says so.", Since: time.Unix(100, 0)}
	r := ask("/api/v0/voice/command")
	if r["stop_reason"] != "complete" || r["assistant_message"] != "I can't answer questions right now; sam has been told." {
		t.Fatalf("first failed turn: %v", r)
	}
	if r := ask("/api/v0/voice/command"); r["stop_reason"] != "error" {
		t.Fatalf("said twice: %v", r)
	}
	// The next outage is said again, on the streamed path too (spoken by TTS).
	problem = &llm.BrainProblem{Kind: llm.BrainKey, Reason: "Claude stopped.", Since: time.Unix(200, 0)}
	ve.eng.push(engineReply{status: 401, content: "revoked"})
	ve.turn("/api/v0/voice/command/stream", "c1", "what's the weather", nil).want(200)
	if said := strings.Join(ve.tts.said(), " "); !strings.Contains(said, "sam has been told") {
		t.Fatalf("stream said %q", said)
	}
}

// Every household admin hears once (an admin of two households once), nobody else.
func TestBrainDownTellsAdmins(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_8B, func(m *Module) {
		m.HouseholdAdmins = func(context.Context) (map[string][]int64, error) {
			return map[string][]int64{voiceHH: {8}, "hh-other": {8, 9}}, nil
		}
	})
	ve.m.BrainDown(llm.BrainProblem{Kind: llm.BrainCredit, Reason: "Claude says your key has run out of credit."})
	ve.notify.mu.Lock()
	defer ve.notify.mu.Unlock()
	if len(ve.notify.pushes) != 2 {
		t.Fatalf("pushes %+v", ve.notify.pushes)
	}
	for _, p := range ve.notify.pushes {
		if p.TargetType != "user" || (p.TargetID != "8" && p.TargetID != "9") || p.Title != "Jarvis can't think right now" ||
			!strings.HasPrefix(p.Body, "Claude says your key has run out of credit.") || p.Data["type"] != "brain_problem" {
			t.Fatalf("push %+v", p)
		}
	}
}
