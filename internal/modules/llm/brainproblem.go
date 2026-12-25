package llm

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/brainpresets"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Brain problem kinds (docs/SIMPLE-SETUP.md N7), as the "Key works" check classifies a refusal.
const (
	BrainKey         = "key"         // 401/403: the key was revoked or is wrong
	BrainCredit      = "credit"      // 402/429: out of credit, or refusing for now
	BrainUnreachable = "unreachable" // no answer at all
	BrainError       = "error"       // a 5xx after the retries
)

// BrainProblem is why the live label's remote brain refused its last request, kept until a
// request succeeds (N7). Provider is the cloud card's name ("" for another computer);
// BillingURL is where credit is added, for a cloud card.
type BrainProblem struct {
	Kind       string    `json:"kind"`
	Provider   string    `json:"provider,omitempty"`
	Company    string    `json:"company,omitempty"`
	BillingURL string    `json:"billing_url,omitempty"`
	Reason     string    `json:"reason"`
	Since      time.Time `json:"since"`
}

// BrainProblem reports the live brain's current problem; false while it answers, or once live
// no longer thinks in the cloud ("Switch to this computer for now", another brain picked).
func (s *Service) BrainProblem() (BrainProblem, bool) {
	// "" is a settings table without the engine's keys (tests): the outage alone decides.
	if e := s.settings.String(context.Background(), "llm.live.engine", settings.Scope{}); e != "" && e != "remote" {
		return BrainProblem{}, false
	}
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if s.problem == nil {
		return BrainProblem{}, false
	}
	return *s.problem, true
}

// noteRemote records the outcome of one request to the live label's remote brain: a refusal
// starts (or continues) an outage, any answer ends it. OnBrainDown runs once per outage, at its
// start. A request the caller cancelled or timed out says nothing about the brain.
func (s *Service) noteRemote(ctx context.Context, ep Endpoint, err error) {
	if !ep.Remote || ep.Label != LabelLive {
		return
	}
	kind := ""
	var ae *APIError
	switch {
	case err == nil:
	case errors.As(err, &ae):
		switch {
		case ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden:
			kind = BrainKey
		case ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusTooManyRequests:
			kind = BrainCredit
		case ae.Status >= 500:
			kind = BrainError
		default:
			return // the request's own fault (400: too long, bad history), not the brain's
		}
	case ctx.Err() != nil:
		return
	default:
		kind = BrainUnreachable
	}
	s.pmu.Lock()
	if kind == "" {
		s.problem = nil
		s.pmu.Unlock()
		return
	}
	started := s.problem == nil
	if started || s.problem.Kind != kind {
		since := s.now()
		if !started {
			since = s.problem.Since
		}
		p := brainProblem(kind, ep.BaseURL)
		p.Since = since
		s.problem = &p
	}
	p, notify := *s.problem, s.onBrainDown
	s.pmu.Unlock()
	if started {
		s.log.Warn("llm: live brain refused", "kind", kind, "provider", p.Provider)
		if notify != nil {
			go notify(p)
		}
	}
}

// brainProblem says a problem in plain words, naming the cloud card the address belongs to.
func brainProblem(kind, baseURL string) BrainProblem {
	p := BrainProblem{Kind: kind}
	name := "The computer Jarvis thinks with"
	if c, ok := brainpresets.ForURL(baseURL); ok {
		p.Provider, p.Company, p.BillingURL, name = c.Name, c.Company, c.BillingURL, c.Name
	}
	switch kind {
	case BrainKey:
		p.Reason = name + " stopped accepting Jarvis's key."
	case BrainCredit:
		p.Reason = name + " says your key has run out of credit, or is refusing requests for now."
	case BrainUnreachable:
		p.Reason = "Jarvis can't reach the computer it thinks with. Check it is switched on."
		if p.Provider != "" {
			p.Reason = "Jarvis can't reach " + name + ". Check this computer is online."
		}
	default:
		p.Reason = name + " is having a problem answering."
	}
	return p
}
