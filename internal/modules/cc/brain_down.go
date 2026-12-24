package cc

import (
	"context"
	"strconv"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// The brain-down fallback (docs/SIMPLE-SETUP.md N7): when the live cloud brain starts refusing
// requests, every household's admins (who set Jarvis up) are told once, and the first voice
// turn it fails says so instead of failing silently.

const brainDownTitle = "Jarvis can't think right now"

// BrainDown tells every household admin that the live brain refuses requests; the llm layer
// calls it once per outage (llm.Module.OnBrainDown).
func (m *Module) BrainDown(p llm.BrainProblem) {
	if m.Notify == nil || m.HouseholdAdmins == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admins, err := m.HouseholdAdmins(ctx)
	if err != nil {
		m.deps.Log.Warn("cc: brain down: listing admins failed", "err", err)
		return
	}
	told := map[int64]bool{}
	for _, ids := range admins {
		for _, id := range ids {
			if told[id] {
				continue
			}
			told[id] = true
			if _, err := m.Notify.Notify(ctx, nil, sourceService, notifications.Notification{
				TargetType: "user", TargetID: strconv.FormatInt(id, 10), Title: brainDownTitle,
				Body:     p.Reason + " Jarvis can't answer questions until it's fixed.",
				Priority: "high", Data: map[string]any{"type": "brain_problem", "kind": p.Kind},
			}); err != nil {
				m.deps.Log.Warn("cc: brain down: push failed", "user_id", id, "err", err)
			}
		}
	}
}

// brainDownReply turns the first voice turn an outage fails into the sentence speakers say
// once per outage; any other turn is returned as it is.
func (m *Module) brainDownReply(ctx context.Context, hh string, res engineResult) engineResult {
	if res.Stop != stopError || m.BrainProblem == nil {
		return res
	}
	p, ok := m.BrainProblem()
	if !ok {
		return res
	}
	m.brainMu.Lock()
	said := m.brainSaid.Equal(p.Since)
	m.brainSaid = p.Since
	m.brainMu.Unlock()
	if said {
		return res
	}
	return engineResult{Stop: stopComplete, EndOfExchange: true,
		Message: "I can't answer questions right now; " + m.adminName(ctx, hh) + " has been told."}
}

// adminName is the household's first admin's name, for the spoken sentence.
func (m *Module) adminName(ctx context.Context, hh string) string {
	const anyone = "whoever set Jarvis up"
	if m.HouseholdAdmins == nil || m.Names == nil {
		return anyone
	}
	admins, err := m.HouseholdAdmins(ctx)
	if err != nil || len(admins[hh]) == 0 {
		return anyone
	}
	names, err := m.Names.UserNames(ctx, admins[hh][:1])
	if n := names[admins[hh][0]]; err == nil && n != "" {
		return n
	}
	return anyone
}
