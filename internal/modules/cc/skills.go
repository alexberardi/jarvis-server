package cc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/skills"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Skills, slice 1 (docs/autonomy/SKILLS-AND-MCP-SERVER.md S1, S2, S4, S5): a member's
// plain-language instructions, picked by name in code or from a per-turn shortlist of the
// closest ones (an embedding match of the request to each skill's "when to use it"), with
// find_skill always offered; each run hands the instructions and the request to the errand
// planner, so the household's rules apply as to any errand. The generator (make_skill) drafts a
// preview card in the member's thread: Try it, Save, Edit, Discard.

const (
	skillShortlistMax = 5    // S4: at most 5 skills per turn
	skillShortlistMin = 0.35 // cosine below which a skill isn't "close" (all-MiniLM)
	skillKeywordMin   = 0.5  // with no embeddings engine: the share of the request's words a skill must have
	skillEmbedTimeout = 2 * time.Second
	skillDraftTimeout = 90 * time.Second

	skillCallbackCmd = "skill"
	skillCategory    = "skill"
	skillSource      = "skill"
)

func (m *Module) registerSkills(mux *http.ServeMux) {
	m.skills = &skills.Store{DB: m.deps.DB, Now: func() time.Time { return m.now() }}
	const path = "/api/v0/mobile/household/{household_id}/skills"
	mux.HandleFunc("GET "+path, m.user(m.handleListSkills))
	mux.HandleFunc("PUT "+path+"/{id}", m.user(m.handleUpdateSkill))
	mux.HandleFunc("DELETE "+path+"/{id}", m.user(m.handleDeleteSkill))
	mux.HandleFunc("POST "+path+"/{id}/revise", m.user(m.handleReviseSkill))
	mux.HandleFunc("POST "+path+"/{id}/try", m.user(m.handleTrySkill))
}

// --- matching (S4) ---

type scoredSkill struct {
	skills.Skill
	score float64
}

// rankSkills orders list by how close each skill's "when to use it" is to request: by embedding
// when an engine is set up (skills without a vector of its model are embedded and stored first),
// else by shared words. min drops the ones that aren't close; max caps the list (0: no cap).
func (m *Module) rankSkills(ctx context.Context, list []skills.Skill, request string, min float64, max int) []scoredSkill {
	var out []scoredSkill
	q, model := m.embedOne(ctx, request, skillEmbedTimeout)
	if q != nil {
		m.embedSkills(ctx, list, model)
		for _, sk := range list {
			if sk.VectorModel == model {
				out = append(out, scoredSkill{sk, cosine(q, unpackVector(sk.Vector))})
			}
		}
	} else {
		if min > 0 {
			min = skillKeywordMin
		}
		for _, sk := range list {
			out = append(out, scoredSkill{sk, skills.Overlap(request, sk)})
		}
	}
	out = slices.DeleteFunc(out, func(s scoredSkill) bool { return s.score < min || s.score <= 0 })
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}

// embedSkills embeds, in one call, the skills whose vector is missing or of another model, and
// stores the vectors (list is updated in place).
func (m *Module) embedSkills(ctx context.Context, list []skills.Skill, model string) {
	var idx []int
	var texts []string
	for i, sk := range list {
		if sk.VectorModel != model || len(sk.Vector) == 0 {
			idx, texts = append(idx, i), append(texts, sk.Text())
		}
	}
	if len(texts) == 0 {
		return
	}
	ectx, cancel := context.WithTimeout(ctx, embedTimeout)
	defer cancel()
	vecs, got, err := m.embedTexts(ectx, texts)
	if err != nil || got != model {
		m.deps.Log.Debug("cc: skills not embedded", "err", err)
		return
	}
	for k, i := range idx {
		if vecs[k] == nil {
			continue
		}
		list[i].Vector, list[i].VectorModel = vecs[k], got
		if err := m.skills.SetVector(ctx, list[i], vecs[k], got); err != nil {
			m.deps.Log.Warn("cc: skill vector not stored", "skill", list[i].ID, "err", err)
		}
	}
}

// skillsHint is the turn's skills (S4): a skill the request names (matched in code), else the
// closest few. "" when the speaker is unknown or has no skill close to this.
func (m *Module) skillsHint(ctx context.Context, conv *conversation, utterance string) string {
	if m.skills == nil || conv.speakerID == 0 || strings.TrimSpace(utterance) == "" {
		return ""
	}
	list, err := m.skills.List(ctx, conv.householdID, conv.speakerID, false)
	if err != nil || len(list) == 0 {
		return ""
	}
	if sk, ok := skills.Named(utterance, list); ok {
		m.deps.Log.Info("cc: skill named", "conversation_id", conv.id, "skill", sk.ID)
		return fmt.Sprintf("[skill: the user named their skill %q. Call use_skill with skill %q and their request.]", sk.Name, sk.Name)
	}
	short := m.rankSkills(ctx, list, utterance, skillShortlistMin, skillShortlistMax)
	if len(short) == 0 {
		return ""
	}
	parts := make([]string, len(short))
	ids := make([]string, len(short))
	for i, s := range short {
		parts[i] = fmt.Sprintf("%q (%s)", s.Name, firstNonEmptyStr(strings.TrimSpace(s.WhenToUse), "no description"))
		ids[i] = s.ID
	}
	m.deps.Log.Info("cc: skills shortlisted", "conversation_id", conv.id, "skills", ids)
	return "[skills that may fit: " + strings.Join(parts, "; ") +
		". When one fits what the user asks, call use_skill with it rather than doing the task yourself: " +
		"it is how they want it done. find_skill searches all their skills.]"
}

// --- running a skill (S1 simple) ---

// skillGoal is the errand a skill run asks the planner for: the request, then the skill's
// instructions as the member wrote them.
func skillGoal(sk skills.Skill, request string) string {
	request = strings.TrimSpace(request)
	if request == "" {
		request = sk.Name
	}
	return fmt.Sprintf("%s\n\nDo it with the skill %q. Its instructions, as its author wrote them:\n%s", request, sk.Name, sk.Instructions)
}

// runSkill hands sk to the errand planner as uid (a shared skill runs as whoever uses it, with
// their own connectors, S2). menu nil re-sources the node's commands.
func (m *Module) runSkill(ctx context.Context, sk skills.Skill, request, hh, nodeID string, uid int64,
	menu []errands.MenuEntry, live bool) error {
	if m.errands == nil {
		return errands.ErrUnavailable
	}
	m.deps.Log.Info("cc: skill run", "skill", sk.ID, "household", hh, "user_id", uid)
	r := errands.DraftRequest{HouseholdID: hh, NodeID: nodeID, UserID: &uid, Goal: skillGoal(sk, request), Menu: menu}
	if sk.Saved {
		// Saving (or choosing someone's shared skill) is the sign-off (S6); a draft's Try it
		// still shows its plan.
		// "May send to others" is the owner's sign-off for their own accounts: another member
		// running a shared skill still gets asked before it sends from theirs.
		r.Skill = &errands.SkillScope{ID: sk.ID, MaySend: sk.MaySend && sk.UserID == uid, UserID: uid}
	}
	if live {
		r.TurnAt = m.now()
	}
	return m.errands.DraftErrand(ctx, r)
}

func skillRunError(err error) *pyjson.Object {
	if errors.Is(err, errands.ErrDisabled) {
		return servertools.Obj("error", "errands_disabled", "message",
			"Skills run as errands, and errands are turned off for this household.")
	}
	return servertools.Obj("error", "task_failed", "message", "I couldn't start that skill: "+err.Error())
}

// --- tools: use_skill, find_skill, make_skill ---

func (m *Module) skillPrecheck(turn servertools.Turn) *pyjson.Object {
	if e := toolSpeakerError(turn); e != nil {
		return e
	}
	if m.skills == nil {
		return servertools.Obj("error", "unavailable", "message", "Skills aren't available right now.")
	}
	return nil
}

type useSkillTool struct{ m *Module }

func (*useSkillTool) Name() string { return "use_skill" }

func (*useSkillTool) Definition() *pyjson.Object {
	return watchToolDefinition("use_skill",
		"Run one of the user's saved skills (their own way of doing something, in plain words) for this request. "+
			"Use it when the user names a skill or a listed skill fits what they ask. It starts the work and returns "+
			"what to tell the user.",
		servertools.Obj(
			"skill", strProp("The skill's name, as listed"),
			"request", strProp("What the user asked for, in their words, with every detail they gave"),
		), "skill", "request")
}

func (t *useSkillTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.skillPrecheck(turn); e != nil {
		return e, nil
	}
	hh, uid := turn.HouseholdID, turn.Speaker.UserID
	list, err := m.skills.List(ctx, hh, uid, false)
	if err != nil {
		return nil, err
	}
	sk, ok := skills.Find(argText(call, "skill"), list)
	if !ok {
		names := make([]string, len(list))
		for i, s := range list {
			names[i] = s.Name
		}
		msg := "There's no skill called that."
		if len(names) > 0 {
			msg += " The user's skills: " + strings.Join(names, ", ") + "."
		}
		return servertools.Obj("error", "skill_not_found", "message", msg), nil
	}
	var available []*pyjson.Object
	if turn.ConversationID != "" {
		available = m.conversationCommands(turn.ConversationID)
	}
	menu := m.errands.FullMenu(ctx, available, hh, &uid)
	if err := m.runSkill(ctx, sk, firstNonEmptyStr(argText(call, "request"), turn.Utterance), hh, turn.NodeID, uid, menu, true); err != nil {
		return skillRunError(err), nil
	}
	return servertools.Obj("status", "started", "skill", sk.Name, "message",
		"On it, with your skill “"+sk.Name+"”. I'll post what happens in your thread."), nil
}

type findSkillTool struct{ m *Module }

func (*findSkillTool) Name() string { return "find_skill" }

func (*findSkillTool) Definition() *pyjson.Object {
	return watchToolDefinition("find_skill",
		"Search all of the user's saved skills when none listed fits but one might: returns the closest ones, "+
			"each with when to use it. Then call use_skill with the one that fits, or answer without one.",
		servertools.Obj("query", strProp("What the user wants done")), "query")
}

func (t *findSkillTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.skillPrecheck(turn); e != nil {
		return e, nil
	}
	list, err := m.skills.List(ctx, turn.HouseholdID, turn.Speaker.UserID, false)
	if err != nil {
		return nil, err
	}
	q := firstNonEmptyStr(argText(call, "query"), turn.Utterance)
	found := m.rankSkills(ctx, list, q, 0, skillShortlistMax)
	if len(found) == 0 {
		return servertools.Obj("status", "none", "message", "The user has no skill for that."), nil
	}
	out := make([]any, len(found))
	for i, s := range found {
		out[i] = servertools.Obj("skill", s.Name, "when_to_use", s.WhenToUse)
	}
	return servertools.Obj("status", "found", "skills", out,
		"message", "Use one only if it fits what the user asked."), nil
}

type makeSkillTool struct{ m *Module }

func (*makeSkillTool) Name() string { return "make_skill" }

func (*makeSkillTool) Definition() *pyjson.Object {
	return watchToolDefinition("make_skill",
		"Draft a skill when the user asks to make, create or teach a skill ('make a skill for ordering the weekly "+
			"groceries'): a reusable way of doing something, in plain words. It posts a preview card (Try it, Save, "+
			"Edit, Discard) to the user's thread; nothing is saved until they tap Save. Also to change a draft "+
			"they just made: pass its draft_id and the change.",
		servertools.Obj(
			"description", strProp("What the skill should do, in the user's words, with every step and detail they gave"),
			"draft_id", strProp("The draft to change (from an earlier make_skill), when changing one"),
			"change", strProp("What to change in that draft"),
		), "description")
}

func (t *makeSkillTool) Execute(ctx context.Context, call servertools.Call, turn servertools.Turn) (any, error) {
	m := t.m
	if e := m.skillPrecheck(turn); e != nil {
		return e, nil
	}
	if m.LLM == nil || m.errands == nil {
		return servertools.Obj("error", "unavailable", "message", "I can't draft skills without a model set up."), nil
	}
	hh, uid := turn.HouseholdID, turn.Speaker.UserID
	var base *skills.Skill
	if id := argText(call, "draft_id"); id != "" {
		sk, err := m.skills.Get(ctx, hh, uid, id)
		if err == nil && sk.UserID == uid {
			base = &sk
		}
	}
	var available []*pyjson.Object
	if turn.ConversationID != "" {
		available = m.conversationCommands(turn.ConversationID)
	}
	menu := m.errands.FullMenu(ctx, available, hh, &uid)
	d, err := m.draftSkill(ctx, menu, argText(call, "description"), base, argText(call, "change"))
	if err != nil {
		return servertools.Obj("error", "draft_failed", "message", "I couldn't draft that skill: "+err.Error()), nil
	}
	d.HouseholdID, d.UserID, d.NodeID = hh, uid, turn.NodeID
	var sk skills.Skill
	if base != nil {
		d.ID, d.Visibility, d.MaySend, d.InboxItemID = base.ID, base.Visibility, base.MaySend, base.InboxItemID
		sk, err = m.skills.Update(ctx, d)
	} else {
		sk, err = m.skills.Create(ctx, d)
	}
	if err != nil {
		return servertools.Obj("error", "draft_failed", "message", "I couldn't draft that skill: "+err.Error()), nil
	}
	m.postSkillCard(ctx, &sk)
	res := servertools.Obj("status", "drafted", "draft_id", sk.ID, "name", sk.Name)
	if len(sk.Missing) > 0 {
		res.Set("message", "I drafted “"+sk.Name+"”, but it needs "+missingNames(sk.Missing)+
			", which you haven't connected. The card in your thread says how to add it.")
	} else {
		res.Set("message", "I drafted the skill “"+sk.Name+"”. It's on a card in your thread: try it, then Save it, or tell me what to change.")
	}
	return res, nil
}

func missingNames(ms []skills.Missing) string {
	n := make([]string, len(ms))
	for i, x := range ms {
		n[i] = x.What
	}
	return strings.Join(n, " and ")
}

// --- the generator (S5) ---

const skillDraftSystem = `You write skills for a home assistant called Jarvis. A skill is a reusable way of doing something, written in plain words, that Jarvis follows whenever the user asks for that kind of thing. Jarvis does each step with one of the tools listed below.

Write:
- name: 2 to 5 words, like a title ("Weekly groceries").
- when_to_use: one sentence saying which requests this skill is for.
- examples: exactly 3 different ways the user might ask for it, as they would say it.
- instructions: the steps, in plain words, numbered, each saying what to do and with which details. Keep every detail the user gave (names, amounts, places, times, who to send to). Leave out what they didn't ask for.
- uses: the exact names of the listed tools the steps need.
- missing: for a step that needs a tool that is not listed (the user's email, calendar or a shop they haven't connected), {"what": "<what is needed, e.g. an email connector>", "why": "<the step>"}. Never invent a tool name in uses.

Answer with JSON only: {"reply": "<one sentence to the user>", "skill": {"name": "...", "when_to_use": "...", "examples": ["...", "...", "..."], "instructions": "...", "uses": ["..."], "missing": []}}.`

var skillDraftSchema = json.RawMessage(`{"type":"object","properties":{"reply":{"type":"string"},"skill":{"type":"object",` +
	`"properties":{"name":{"type":"string"},"when_to_use":{"type":"string"},"examples":{"type":"array","items":{"type":"string"}},` +
	`"instructions":{"type":"string"},"uses":{"type":"array","items":{"type":"string"}},"missing":{"type":"array","items":` +
	`{"type":"object","properties":{"what":{"type":"string"},"why":{"type":"string"}},"required":["what","why"]}}},` +
	`"required":["name","when_to_use","examples","instructions","uses","missing"]}},"required":["reply","skill"]}`)

// draftSkill asks the model for a skill from a description (or for base with change applied),
// using only tools on menu. A tool it names that isn't on the menu becomes a missing tool.
func (m *Module) draftSkill(ctx context.Context, menu []errands.MenuEntry, description string, base *skills.Skill, change string) (skills.Skill, error) {
	var tools strings.Builder
	have := map[string]bool{}
	for _, e := range menu {
		have[e.Command] = true
		fmt.Fprintf(&tools, "- %s: %s\n", e.Command, truncateRunes(e.Description, 200))
	}
	if tools.Len() == 0 {
		tools.WriteString("(none)\n")
	}
	user := "Make a skill: " + description
	if base != nil {
		cur, _ := json.Marshal(map[string]any{"name": base.Name, "when_to_use": base.WhenToUse, "examples": base.Examples,
			"instructions": base.Instructions})
		user = "The skill now:\n" + string(cur) + "\n\nChange it: " + firstNonEmptyStr(change, description) +
			"\nKeep what the change doesn't mention."
	}
	ctx, cancel := context.WithTimeout(ctx, skillDraftTimeout)
	defer cancel()
	temp, budget := 0.2, 0
	resp, err := m.LLM.Chat(ctx, llm.ChatRequest{Label: m.featureSlot(ctx, SettingSkillsModel, llm.LabelLive), Temperature: &temp, ReasoningBudget: &budget,
		ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseSchema, JSONSchema: skillDraftSchema},
		Messages: []llm.Message{
			{Role: "system", Content: llm.TextContent(skillDraftSystem + "\n\nThe tools Jarvis has for this user:\n" + tools.String())},
			{Role: "user", Content: llm.TextContent(user)},
		}})
	if err != nil {
		return skills.Skill{}, err
	}
	var ans struct {
		Reply string `json:"reply"`
		Skill *struct {
			Name         string           `json:"name"`
			WhenToUse    string           `json:"when_to_use"`
			Examples     []string         `json:"examples"`
			Instructions string           `json:"instructions"`
			Uses         []string         `json:"uses"`
			Missing      []skills.Missing `json:"missing"`
		} `json:"skill"`
	}
	if err := json.Unmarshal([]byte(unfence(resp.Content)), &ans); err != nil || ans.Skill == nil ||
		strings.TrimSpace(ans.Skill.Instructions) == "" {
		if ans.Skill == nil && strings.TrimSpace(ans.Reply) != "" {
			return skills.Skill{}, errors.New(strings.TrimSpace(ans.Reply))
		}
		return skills.Skill{}, errors.New("the model's answer was not a skill")
	}
	s := ans.Skill
	missing := slices.DeleteFunc(s.Missing, func(x skills.Missing) bool { return strings.TrimSpace(x.What) == "" })
	for _, u := range s.Uses {
		if u = strings.TrimSpace(u); u != "" && !have[u] {
			missing = append(missing, skills.Missing{What: u, Why: "a step uses it"})
		}
	}
	if len(s.Examples) > 3 {
		s.Examples = s.Examples[:3]
	}
	return skills.Skill{Name: truncateRunes(strings.TrimSpace(s.Name), skills.MaxName), WhenToUse: truncateRunes(s.WhenToUse, skills.MaxWhen),
		Examples: s.Examples, Instructions: truncateRunes(s.Instructions, skills.MaxInstructions), Missing: missing}, nil
}

// --- the preview card and its buttons ---

func skillElement(id, label, callback string, sk skills.Skill) map[string]any {
	return map[string]any{"id": id, "label": label, "command": skillCallbackCmd, "callback": callback,
		"target": "server", "data": map[string]any{"skill_id": sk.ID}}
}

// skillCardBody is the preview: when to use it, how you'd ask, the steps, what's missing.
func skillCardBody(sk skills.Skill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**When to use it:** %s\n\n**Ask like:**\n", firstNonEmptyStr(sk.WhenToUse, "—"))
	for _, e := range sk.Examples {
		fmt.Fprintf(&b, "- “%s”\n", e)
	}
	fmt.Fprintf(&b, "\n**Instructions:**\n%s\n", sk.Instructions)
	if len(sk.Missing) > 0 {
		b.WriteString("\n**Needs something you haven't connected:**\n")
		for _, x := range sk.Missing {
			fmt.Fprintf(&b, "- %s (%s)\n", x.What, x.Why)
		}
		b.WriteString("\nAdd it on the [Connectors](/connectors) page, then ask me to draft this skill again.")
	}
	return b.String()
}

func skillCardElements(sk skills.Skill) []map[string]any {
	if len(sk.Missing) > 0 {
		return []map[string]any{skillElement("discard-skill", "Discard", "discard_skill", sk)}
	}
	return []map[string]any{
		skillElement("try-skill", "Try it", "try_skill", sk),
		skillElement("save-skill", "Save", "save_skill", sk),
		skillElement("edit-skill", "Edit", "edit_skill", sk),
		skillElement("discard-skill", "Discard", "discard_skill", sk),
	}
}

func skillMetadata(sk skills.Skill, elems []map[string]any) map[string]any {
	md := map[string]any{"household_id": sk.HouseholdID, "card_type": skillCategory, "skill_id": sk.ID}
	if len(elems) > 0 {
		list := make([]any, len(elems))
		for i, e := range elems {
			list[i] = e
		}
		md["interactive_elements"] = list
	}
	return md
}

// postSkillCard posts (or, for a changed draft, posts again) the preview card in the member's
// thread. It's what they asked for just now, so it skips the attention gate.
func (m *Module) postSkillCard(ctx context.Context, sk *skills.Skill) {
	uid := sk.UserID
	title := "🧩 New skill: " + sk.Name
	id := m.postInboxItem(ctx, sk.HouseholdID, &uid, title, skillCardBody(*sk), skillCardBody(*sk), // the thread shows the summary: the whole preview
		skillCategory, skillMetadata(*sk, skillCardElements(*sk)), false, "user")
	if id != "" && id != sk.InboxItemID {
		sk.InboxItemID = id
		if _, err := m.skills.Update(ctx, *sk); err != nil {
			m.deps.Log.Warn("cc: skill card not recorded", "skill", sk.ID, "err", err)
		}
	}
}

func (m *Module) skillCallbacks() map[string]serverCallbackFunc {
	return map[string]serverCallbackFunc{
		callbackKey(skillCallbackCmd, "try_skill"):     m.trySkillTap,
		callbackKey(skillCallbackCmd, "save_skill"):    m.saveSkillTap,
		callbackKey(skillCallbackCmd, "edit_skill"):    m.editSkillTap,
		callbackKey(skillCallbackCmd, "discard_skill"): m.discardSkillTap,
	}
}

// tappedDraft is the draft a card's button names, when the tapper is its member.
func (m *Module) tappedDraft(ctx context.Context, c callbackContext) (*skills.Skill, *callbackResult) {
	id, _ := c.Data["skill_id"].(string)
	if id == "" || m.skills == nil || c.UserID == nil {
		return nil, &callbackResult{Error: "That skill isn't there any more."}
	}
	sk, err := m.skills.Get(ctx, c.HouseholdID, *c.UserID, id)
	if err != nil || sk.UserID != *c.UserID {
		return nil, &callbackResult{Error: "That skill isn't there any more."}
	}
	return &sk, nil
}

func skillReply(sk skills.Skill, title, msg string, elems ...map[string]any) callbackResult {
	return callbackResult{Success: true, ContextData: map[string]any{"inbox": map[string]any{
		"title": title, "summary": msg, "body": msg + "\n\n" + skillCardBody(sk), "metadata": skillMetadata(sk, elems)}}}
}

func (m *Module) trySkillTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	sk, bad := m.tappedDraft(ctx, c)
	if bad != nil {
		return *bad, nil
	}
	if len(sk.Missing) > 0 {
		return callbackResult{Error: "This skill needs " + missingNames(sk.Missing) + " first."}, nil
	}
	sample := sk.Name
	if len(sk.Examples) > 0 {
		sample = sk.Examples[0]
	}
	if err := m.runSkill(ctx, *sk, sample, c.HouseholdID, sk.NodeID, *c.UserID, nil, true); err != nil {
		return callbackResult{Error: "I couldn't try it: " + err.Error()}, nil
	}
	title := "🧩 New skill: " + sk.Name
	if sk.Saved {
		title = "🧩 " + sk.Name
	}
	return skillReply(*sk, title, "Trying it with “"+sample+"”. What happens will follow in your thread.",
		skillCardElements(*sk)...), nil
}

func (m *Module) saveSkillTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	sk, bad := m.tappedDraft(ctx, c)
	if bad != nil {
		return *bad, nil
	}
	if len(sk.Missing) > 0 {
		return callbackResult{Error: "This skill needs " + missingNames(sk.Missing) + " first."}, nil
	}
	sk.Saved = true
	saved, err := m.skills.Update(ctx, *sk)
	if err != nil {
		return callbackResult{}, err
	}
	msg := "Saved. Ask me any time"
	if len(saved.Examples) > 0 {
		msg += ", like “" + saved.Examples[0] + "”"
	}
	return skillReply(saved, "✅ Skill saved: "+saved.Name, msg+". It's on your Skills page."), nil
}

func (m *Module) editSkillTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	sk, bad := m.tappedDraft(ctx, c)
	if bad != nil {
		return *bad, nil
	}
	return skillReply(*sk, "🧩 New skill: "+sk.Name,
		"Tell me what to change (“also text me when it's done”), or edit it on the Skills page.", skillCardElements(*sk)...), nil
}

func (m *Module) discardSkillTap(ctx context.Context, c callbackContext) (callbackResult, error) {
	sk, bad := m.tappedDraft(ctx, c)
	if bad != nil {
		return *bad, nil
	}
	if sk.Saved {
		return skillReply(*sk, "🧩 "+sk.Name, "It's saved already: remove it on the Skills page."), nil
	}
	if err := m.skills.Delete(ctx, c.HouseholdID, sk.ID); err != nil && !errors.Is(err, skills.ErrNotFound) {
		return callbackResult{}, err
	}
	return callbackResult{Success: true, ContextData: map[string]any{"inbox": map[string]any{
		"title": "Skill discarded", "summary": "I didn't save “" + sk.Name + "”.",
		"metadata": map[string]any{"household_id": c.HouseholdID, "card_type": skillCategory}}}}, nil
}

// --- routes (member: their own skills and the household's shared ones) ---

// skillJSON is a skill as the Skills page sees it.
func skillJSON(sk skills.Skill, uid int64, canEdit bool) map[string]any {
	return map[string]any{"id": sk.ID, "name": sk.Name, "aliases": nonNilStrs(sk.Aliases), "when_to_use": sk.WhenToUse,
		"examples": nonNilStrs(sk.Examples), "instructions": sk.Instructions, "missing": nonNilMissing(sk.Missing),
		"visibility": sk.Visibility, "may_send": sk.MaySend, "saved": sk.Saved, "owner_user_id": sk.UserID, "mine": sk.UserID == uid,
		"can_edit": canEdit, "created_at": sk.CreatedAt.Format(time.RFC3339), "updated_at": sk.UpdatedAt.Format(time.RFC3339)}
}

func nonNilStrs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilMissing(s []skills.Missing) []skills.Missing {
	if s == nil {
		return []skills.Missing{}
	}
	return s
}

// skillEditable: its member, or a household admin for a shared one (as boards).
func skillEditable(sk skills.Skill, uid int64, role authn.Role) bool {
	return sk.UserID == uid || (sk.Saved && sk.Visibility == skills.Household && roleRank(role) >= roleRank(authn.RoleAdmin))
}

func (m *Module) handleListSkills(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	list, err := m.skills.List(r.Context(), hh, u.ID, true)
	if err != nil {
		m.internalError(w, err)
		return
	}
	saved, drafts := []map[string]any{}, []map[string]any{}
	for _, sk := range list {
		j := skillJSON(sk, u.ID, skillEditable(sk, u.ID, role))
		if sk.UserID != u.ID {
			j["owner_name"] = m.userName(r.Context(), sk.UserID)
		}
		if sk.Saved {
			saved = append(saved, j)
		} else {
			drafts = append(drafts, j)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"skills": saved, "drafts": drafts})
}

// skillFor loads the path's skill for an edit: 404 when the caller can't see it, 403 when they
// can't change it.
func (m *Module) skillFor(w http.ResponseWriter, r *http.Request, u authn.User) (skills.Skill, bool) {
	hh, role, ok := m.boardCaller(w, r, u)
	if !ok {
		return skills.Skill{}, false
	}
	sk, err := m.skills.Get(r.Context(), hh, u.ID, r.PathValue("id"))
	if errors.Is(err, skills.ErrNotFound) {
		detail(w, http.StatusNotFound, "skill not found")
		return sk, false
	} else if err != nil {
		m.internalError(w, err)
		return sk, false
	}
	if !skillEditable(sk, u.ID, role) {
		detail(w, http.StatusForbidden, "Only the skill's owner or a household admin can change it")
		return sk, false
	}
	return sk, true
}

// PUT …/skills/{id} {name, aliases, when_to_use, examples, instructions, visibility?, may_send?, saved?}:
// edit a skill, share it (its member only), or Save a draft.
func (m *Module) handleUpdateSkill(w http.ResponseWriter, r *http.Request, u authn.User) {
	sk, ok := m.skillFor(w, r, u)
	if !ok {
		return
	}
	var in struct {
		Name         *string  `json:"name"`
		Aliases      []string `json:"aliases"`
		WhenToUse    *string  `json:"when_to_use"`
		Examples     []string `json:"examples"`
		Instructions *string  `json:"instructions"`
		Visibility   *string  `json:"visibility"`
		MaySend      *bool    `json:"may_send"`
		Saved        *bool    `json:"saved"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<15)).Decode(&in); err != nil {
		validationError(w, "body: Input should be an object")
		return
	}
	if in.Name != nil {
		sk.Name = *in.Name
	}
	if in.Aliases != nil {
		sk.Aliases = in.Aliases
	}
	if in.WhenToUse != nil {
		sk.WhenToUse = *in.WhenToUse
	}
	if in.Examples != nil {
		sk.Examples = in.Examples
	}
	if in.Instructions != nil {
		if sk.UserID != u.ID && *in.Instructions != sk.Instructions {
			sk.MaySend = false // the owner allowed sending for what they wrote, not for an admin's rewrite
		}
		sk.Instructions = *in.Instructions
	}
	if in.Visibility != nil && *in.Visibility != sk.Visibility {
		if sk.UserID != u.ID {
			detail(w, http.StatusForbidden, "Only the skill's owner can share it or stop sharing it")
			return
		}
		sk.Visibility = *in.Visibility
	}
	if in.MaySend != nil && *in.MaySend != sk.MaySend {
		if sk.UserID != u.ID {
			detail(w, http.StatusForbidden, "Only the skill's owner can let it send to others")
			return
		}
		sk.MaySend = *in.MaySend
	}
	if in.Saved != nil && *in.Saved != sk.Saved {
		if !*in.Saved {
			validationError(w, "body -> saved: a saved skill stays saved; delete it instead")
			return
		}
		if len(sk.Missing) > 0 {
			detail(w, http.StatusConflict, "This skill needs "+missingNames(sk.Missing)+" first")
			return
		}
		sk.Saved = true
	}
	if sk.Saved && in.Instructions != nil {
		sk.Missing = nil // the member rewrote the steps; their words stand
	}
	saved, err := m.skills.Update(r.Context(), sk)
	if err != nil {
		if errors.Is(err, skills.ErrNotFound) {
			detail(w, http.StatusNotFound, "skill not found")
			return
		}
		validationError(w, "body: "+err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, skillJSON(saved, u.ID, true))
}

func (m *Module) handleDeleteSkill(w http.ResponseWriter, r *http.Request, u authn.User) {
	sk, ok := m.skillFor(w, r, u)
	if !ok {
		return
	}
	if err := m.skills.Delete(r.Context(), sk.HouseholdID, sk.ID); err != nil && !errors.Is(err, skills.ErrNotFound) {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST …/skills/{id}/revise {change}: the generator rewrites the skill as described ("Edit:
// describe the change"). Nothing is saved: the page shows the result for the member to Save.
func (m *Module) handleReviseSkill(w http.ResponseWriter, r *http.Request, u authn.User) {
	sk, ok := m.skillFor(w, r, u)
	if !ok {
		return
	}
	var in struct {
		Change string `json:"change"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&in); err != nil || strings.TrimSpace(in.Change) == "" ||
		len([]rune(in.Change)) > 2000 {
		validationError(w, "body -> change: 1 to 2000 characters")
		return
	}
	if m.LLM == nil || m.errands == nil {
		detail(w, http.StatusServiceUnavailable, "No model is set up to change skills")
		return
	}
	menu := m.errands.FullMenu(r.Context(), nil, sk.HouseholdID, &u.ID)
	d, err := m.draftSkill(r.Context(), menu, "", &sk, in.Change)
	if err != nil {
		detail(w, http.StatusUnprocessableEntity, "Jarvis couldn't change the skill: "+err.Error())
		return
	}
	d.ID, d.HouseholdID, d.UserID, d.Visibility, d.Saved = sk.ID, sk.HouseholdID, sk.UserID, sk.Visibility, sk.Saved
	d.MaySend = sk.MaySend && sk.UserID == u.ID // saving someone else's rewrite clears it (PUT)
	d.Aliases, d.CreatedAt, d.UpdatedAt = sk.Aliases, sk.CreatedAt, sk.UpdatedAt
	httpx.WriteJSON(w, http.StatusOK, skillJSON(d, u.ID, true))
}

// POST …/skills/{id}/try {request?}: one real run as the caller (Try it), on their own tools.
func (m *Module) handleTrySkill(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, _, ok := m.boardCaller(w, r, u)
	if !ok {
		return
	}
	sk, err := m.skills.Get(r.Context(), hh, u.ID, r.PathValue("id"))
	if errors.Is(err, skills.ErrNotFound) {
		detail(w, http.StatusNotFound, "skill not found")
		return
	} else if err != nil {
		m.internalError(w, err)
		return
	}
	var in struct {
		Request string `json:"request"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<13)).Decode(&in)
	req := strings.TrimSpace(in.Request)
	if req == "" && len(sk.Examples) > 0 {
		req = sk.Examples[0]
	}
	if len(sk.Missing) > 0 {
		detail(w, http.StatusConflict, "This skill needs "+missingNames(sk.Missing)+" first")
		return
	}
	if err := m.runSkill(r.Context(), sk, req, hh, sk.NodeID, u.ID, nil, true); err != nil {
		if errors.Is(err, errands.ErrDisabled) {
			detail(w, http.StatusConflict, "Skills run as errands, and errands are turned off for this household")
			return
		}
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"status": "started", "request": req,
		"message": "Trying “" + sk.Name + "”. What happens will show in your thread."})
}
