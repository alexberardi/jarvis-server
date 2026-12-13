package cc

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The Autonomy page's API (docs/autonomy/PLAN.md P3; decision 2026-12-13-autonomy-page): the
// household's tool rules and the activity log. Any member reads the rules and their own
// activity; a household admin changes rules and sees everyone's activity.

const autonomyToolTimeout = 3 * time.Second // a node that doesn't answer is left out of the catalogue

func (m *Module) registerAutonomyAPI(mux *http.ServeMux) {
	const base = "/api/v0/mobile/household/{household_id}/autonomy"
	mux.HandleFunc("GET "+base, m.user(m.handleGetAutonomy))
	mux.HandleFunc("PUT "+base+"/rules", m.user(m.handlePutAutonomyRule))
	mux.HandleFunc("DELETE "+base+"/rules/{rule_id}", m.user(m.handleDeleteAutonomyRule))
	mux.HandleFunc("GET "+base+"/activity", m.user(m.handleGetAutonomyActivity))
}

// autonomyCaller checks membership and reports whether the caller may change rules.
func (m *Module) autonomyCaller(w http.ResponseWriter, r *http.Request, u authn.User) (hh string, admin, ok bool) {
	hh = r.PathValue("household_id")
	if _, member, err := m.Auth.HouseholdRole(r.Context(), u.ID, hh); err != nil || !member {
		detail(w, http.StatusForbidden, "Not a member of this household")
		return "", false, false
	}
	return hh, m.requireRole(r.Context(), u.ID, hh, authn.RoleAdmin) == nil, true
}

type ruleView struct {
	ID        int64  `json:"id"`
	Scope     string `json:"scope"`
	ScopeID   string `json:"scope_id"`
	Tool      string `json:"tool"`
	Target    string `json:"target"`
	Effect    string `json:"effect"`
	Note      string `json:"note"`
	UpdatedBy *int64 `json:"updated_by"`
	UpdatedAt string `json:"updated_at"`
}

type toolView struct {
	Name                   string `json:"name"`
	Description            string `json:"description"`
	IsRisky                bool   `json:"is_risky"`
	RunWithoutConfirmation bool   `json:"run_without_confirmation"`
}

func viewRule(r policy.Rule) ruleView {
	return ruleView{ID: r.ID, Scope: r.ScopeKind, ScopeID: r.ScopeID, Tool: r.Tool, Target: r.Target, Effect: string(r.Effect),
		Note: r.Note, UpdatedBy: r.UpdatedBy, UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339)}
}

func (m *Module) handleGetAutonomy(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, admin, ok := m.autonomyCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	rules, err := m.autonomy.ListRules(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	views := make([]ruleView, 0, len(rules))
	for _, x := range rules {
		views = append(views, viewRule(x))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"can_edit": admin, "rules": views,
		"tools": m.autonomyTools(ctx, hh, u.ID, rules)})
}

// autonomyTools is what a rule can name: the server tools and the commands of the household's
// nodes that answer now (the errand planner's menu), plus any tool an existing rule names.
func (m *Module) autonomyTools(ctx context.Context, hh string, uid int64, rules []policy.Rule) []toolView {
	var menu []errands.MenuEntry
	if m.errands != nil {
		var (
			mu        sync.Mutex
			wg        sync.WaitGroup
			available []*pyjson.Object
		)
		nodes := errandNodes{m}
		for _, id := range (nodeContext{m}).liveNodes(ctx, hh) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if cmds, ok := nodes.ReportCommands(ctx, id, autonomyToolTimeout); ok {
					mu.Lock()
					available = append(available, cmds...)
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		menu = m.errands.FullMenu(ctx, available, hh, &uid)
	}
	seen := map[string]bool{}
	var out []toolView
	for _, e := range menu {
		if !seen[e.Command] {
			seen[e.Command] = true
			out = append(out, toolView{Name: e.Command, Description: e.Description, IsRisky: e.IsRisky,
				RunWithoutConfirmation: e.RunWithoutConfirmation})
		}
	}
	for _, x := range rules {
		if !seen[x.Tool] {
			seen[x.Tool] = true
			out = append(out, toolView{Name: x.Tool})
		}
	}
	slices.SortFunc(out, func(a, b toolView) int { return strings.Compare(a.Name, b.Name) })
	if out == nil {
		out = []toolView{}
	}
	return out
}

func (m *Module) handlePutAutonomyRule(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.autonomyCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin); err != nil {
		m.writeErr(w, err)
		return
	}
	var body struct {
		Tool   string `json:"tool"`
		Target string `json:"target"`
		Effect string `json:"effect"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		detail(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	if len([]rune(body.Note)) > 500 {
		detail(w, http.StatusBadRequest, "note: at most 500 characters")
		return
	}
	uid := u.ID
	// Household rules only: goal and watch rules are granted on their own cards.
	saved, err := m.autonomy.PutRule(ctx, policy.Rule{HouseholdID: hh, ScopeKind: policy.ScopeHousehold, Tool: body.Tool,
		Target: body.Target, Effect: policy.Effect(body.Effect), Note: strings.TrimSpace(body.Note), UpdatedBy: &uid})
	if err != nil {
		if strings.HasPrefix(err.Error(), "policy: invalid rule") {
			detail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "policy: "))
			return
		}
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, viewRule(saved))
}

func (m *Module) handleDeleteAutonomyRule(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.autonomyCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin); err != nil {
		m.writeErr(w, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("rule_id"), 10, 64)
	if err != nil {
		detail(w, http.StatusNotFound, "Rule not found")
		return
	}
	found, err := m.autonomy.DeleteRule(ctx, hh, id)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if !found {
		detail(w, http.StatusNotFound, "Rule not found")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (m *Module) handleGetAutonomyActivity(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, admin, ok := m.autonomyCaller(w, r, u)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var (
		evs []policy.Event
		err error
	)
	if admin {
		evs, err = m.autonomy.Events(r.Context(), hh, limit)
	} else {
		evs, err = m.autonomy.UserEvents(r.Context(), hh, u.ID, limit)
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(evs))
	for _, e := range evs {
		out = append(out, map[string]any{"id": e.ID, "user_id": e.UserID, "source": e.Source, "source_id": e.SourceID,
			"tool": e.Tool, "effect": string(e.Effect), "outcome": e.Outcome, "rule_id": e.RuleID, "reason": e.Reason,
			"created_at": e.CreatedAt.UTC().Format(time.RFC3339)})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"events": out, "all_members": admin})
}
