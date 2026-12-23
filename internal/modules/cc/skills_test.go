package cc

import (
	"context"
	"hash/fnv"
	"strings"
	"sync"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/skills"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// bowLLM is scriptLLM with a bag-of-words embedder: each word (stemmed by skills.Normalize and a
// plural cut) lights one of 64 dimensions, so texts sharing words are close.
type bowLLM struct {
	*scriptLLM
	mu     sync.Mutex
	embeds int // texts embedded
}

func (b *bowLLM) Embed(_ context.Context, texts []string) (llm.Embeddings, error) {
	b.mu.Lock()
	b.embeds += len(texts)
	b.mu.Unlock()
	out := llm.Embeddings{Model: "bow"}
	for _, t := range texts {
		v := make([]float64, 64)
		for _, w := range strings.Fields(skills.Normalize(t)) {
			w = strings.TrimSuffix(w, "s")
			h := fnv.New32a()
			h.Write([]byte(w))
			v[h.Sum32()%64]++
		}
		out.Vectors = append(out.Vectors, v)
	}
	return out, nil
}

type skillEnv struct {
	*goalEnv
}

func newSkillEnv(t *testing.T, embed bool) *skillEnv {
	t.Helper()
	ge := newGoalEnv(t)
	withErrandQueue(t, ge.env)
	if embed {
		ge.m.LLM = &bowLLM{scriptLLM: ge.llm}
	}
	return &skillEnv{ge}
}

func (se *skillEnv) save(uid int64, name, when, instructions string, shared bool, examples ...string) skills.Skill {
	se.t.Helper()
	s := skills.Skill{HouseholdID: sigHH, UserID: uid, Name: name, WhenToUse: when, Instructions: instructions,
		Examples: examples, Saved: true}
	if shared {
		s.Visibility = skills.Household
	}
	out, err := se.m.skills.Create(se.ctx, s)
	if err != nil {
		se.t.Fatal(err)
	}
	return out
}

func (se *skillEnv) hint(uid int64, utterance string) string {
	return se.m.skillsHint(se.ctx, &conversation{id: "c1", householdID: sigHH, speakerID: uid}, utterance)
}

// use_skill runs a member's skill (or a shared one) through the errand planner: the plan job
// carries the request and the skill's instructions, as the member who asked.
func TestUseSkillRunsThroughErrands(t *testing.T) {
	se := newSkillEnv(t, false)
	gro := se.save(7, "Weekly groceries", "ordering the weekly groceries", "1. Read my shopping list.\n2. Order it from FreshCo for Saturday.", false)
	bins := se.save(8, "Bin night", "taking the bins out", "Remind me at 8pm to take the bins out.", true)
	bins.MaySend = true
	if _, err := se.m.skills.Update(se.ctx, bins); err != nil {
		t.Fatal(err)
	}
	use := &useSkillTool{m: se.m}
	if r := se.tool(use, 0, "skill", gro.Name, "request", "x"); r["error"] != "no_speaker" {
		t.Fatalf("unknown speaker: %v", r)
	}
	if r := se.tool(use, 8, "skill", gro.Name, "request", "x"); r["error"] != "skill_not_found" {
		t.Fatalf("another member's private skill: %v", r)
	}
	r := se.tool(use, 7, "skill", "weekly groceries", "request", "do the groceries, and add oat milk")
	if r["status"] != "started" || !strings.Contains(r["message"].(string), "Weekly groceries") {
		t.Fatalf("use: %v", r)
	}
	jobs := se.planJobs()
	if len(jobs) != 1 || !strings.Contains(jobs[0], "add oat milk") || !strings.Contains(jobs[0], "Order it from FreshCo") ||
		!strings.Contains(jobs[0], `"user_id":7`) || !strings.Contains(jobs[0], `"skill":{"id":"`+gro.ID+`","user_id":7}`) {
		t.Fatalf("plan jobs %v", jobs)
	}
	// A shared skill runs as whoever uses it.
	if r := se.tool(use, 7, "skill", "Bin night", "request", "bins"); r["status"] != "started" {
		t.Fatalf("shared: %v", r)
	}
	// The owner's "may send to others" is for their own accounts: another member's run asks.
	if jobs = se.planJobs(); len(jobs) != 2 || !strings.Contains(jobs[1], `"user_id":7`) || strings.Contains(jobs[1], "may_send") {
		t.Fatalf("shared skill ran as %v", jobs)
	}
	if r := se.tool(use, 8, "skill", "Bin night", "request", "bins"); r["status"] != "started" {
		t.Fatalf("owner: %v", r)
	}
	if jobs = se.planJobs(); len(jobs) != 3 || !strings.Contains(jobs[2], `"may_send":true,"user_id":8`) {
		t.Fatalf("owner's run %v", jobs)
	}
	if r := se.tool(use, 7, "skill", "boat", "request", "x"); r["error"] != "skill_not_found" ||
		!strings.Contains(r["message"].(string), "Weekly groceries, Bin night") && !strings.Contains(r["message"].(string), "Bin night, Weekly groceries") {
		t.Fatalf("no such skill: %v", r)
	}
}

// S4: a named skill is picked in code; otherwise the closest few, at most 5, and none when
// nothing is close. Unknown speakers get none.
func TestSkillsHintKeywords(t *testing.T) {
	se := newSkillEnv(t, false)
	se.save(7, "Weekly groceries", "ordering the weekly groceries from FreshCo", "x", false, "order the groceries")
	se.save(7, "Inbox zero", "clearing out my email inbox", "y", false, "clean up my email")
	if h := se.hint(7, "run weekly groceries now"); !strings.Contains(h, `named their skill "Weekly groceries"`) {
		t.Fatalf("named: %q", h)
	}
	if h := se.hint(7, "can you clean up my email"); !strings.Contains(h, `"Inbox zero"`) || strings.Contains(h, "groceries") {
		t.Fatalf("shortlist: %q", h)
	}
	if h := se.hint(7, "what's the weather tomorrow"); h != "" {
		t.Fatalf("nothing close: %q", h)
	}
	if h := se.hint(0, "run weekly groceries"); h != "" {
		t.Fatalf("unknown speaker: %q", h)
	}
	if h := se.hint(8, "run weekly groceries"); h != "" {
		t.Fatalf("another member's private skill: %q", h)
	}
}

func TestSkillsHintEmbeddingsCapped(t *testing.T) {
	se := newSkillEnv(t, true)
	for _, n := range []string{"one", "two", "three", "four", "five", "six", "seven"} {
		se.save(7, "Garden "+n, "watering the garden plants", "water "+n, false)
	}
	se.save(7, "Taxes", "filing the yearly tax return", "file", false)
	h := se.hint(7, "please water the garden plants")
	if strings.Count(h, `"Garden `) != skillShortlistMax || strings.Contains(h, "Taxes") {
		t.Fatalf("shortlist not capped at %d: %q", skillShortlistMax, h)
	}
	fake := se.m.LLM.(*bowLLM)
	first := fake.embeds
	if first != 9 { // 8 skills in one call, then the request
		t.Fatalf("embedded %d texts", first)
	}
	se.hint(7, "water the garden")
	if fake.embeds != first+1 {
		t.Fatalf("skills embedded again: %d", fake.embeds-first)
	}
	if h := se.hint(7, "book a table for dinner"); h != "" {
		t.Fatalf("nothing close: %q", h)
	}
	// find_skill searches every skill, with no closeness floor, capped too.
	r := se.tool(&findSkillTool{m: se.m}, 7, "query", "my tax return")
	if found := r["skills"].([]any); len(found) == 0 || found[0].(map[string]any)["skill"] != "Taxes" {
		t.Fatalf("find_skill: %v", r)
	}
}

const draftJSON = `{"reply": "Here it is.", "skill": {"name": "Weekly groceries", "when_to_use": "ordering the weekly groceries",
 "examples": ["do the groceries", "order the weekly shop", "groceries time"], "instructions": "1. Read the shopping list.\n2. Order it.",
 "uses": %s, "missing": %s}}`

// S5: make_skill drafts with the member's own tools and posts a preview card; nothing is a
// skill until Save. A step needing a tool the member lacks is named, and the card can't save.
func TestMakeSkillPreviewAndButtons(t *testing.T) {
	se := newSkillEnv(t, false)
	se.llm.answers = []string{strings.ReplaceAll(strings.ReplaceAll(draftJSON, "%s", "[]"), "\n", "")}
	r := se.tool(&makeSkillTool{m: se.m}, 7, "description", "order my weekly groceries from my shopping list")
	if r["status"] != "drafted" {
		t.Fatalf("make: %v", r)
	}
	id := r["draft_id"].(string)
	req := se.llm.reqs[0]
	if req.Label != llm.LabelLive || req.ResponseFormat == nil || !strings.Contains(lastText(req.Messages[0]), "The tools Jarvis has for this user") {
		t.Fatalf("generator request %+v", req)
	}
	if l, _ := se.m.skills.List(se.ctx, sigHH, 7, false); len(l) != 0 {
		t.Fatalf("a draft is a skill before Save: %v", l)
	}
	items := se.items()
	card := items[len(items)-1]
	elems := card.Metadata["interactive_elements"].([]any)
	if len(elems) != 4 || !strings.Contains(card.Body, "do the groceries") || card.UserID == nil || *card.UserID != 7 {
		t.Fatalf("card %+v", card)
	}
	cb := func(uid int64, name string) callbackResult {
		c := callbackContext{HouseholdID: sigHH, UserID: &uid, Data: map[string]any{"skill_id": id}}
		res, err := se.m.skillCallbacks()[callbackKey(skillCallbackCmd, name)](se.ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := cb(8, "save_skill"); res.Error == "" {
		t.Fatal("another member saved the draft")
	}
	if res := cb(7, "try_skill"); res.Error != "" || len(se.planJobs()) != 1 || !strings.Contains(se.planJobs()[0], "do the groceries") {
		t.Fatalf("try: %+v %v", res, se.planJobs())
	}
	if res := cb(7, "save_skill"); !res.Success {
		t.Fatalf("save: %+v", res)
	}
	if l, _ := se.m.skills.List(se.ctx, sigHH, 7, false); len(l) != 1 || l[0].Name != "Weekly groceries" {
		t.Fatalf("saved: %v", l)
	}
	if res := cb(7, "discard_skill"); !strings.Contains(res.ContextData["inbox"].(map[string]any)["summary"].(string), "saved already") {
		t.Fatalf("discard after save: %+v", res)
	}

	// An invented tool in uses becomes a missing one: the card only discards, Save refuses.
	se.llm.answers = []string{strings.ReplaceAll(strings.Replace(strings.Replace(draftJSON, "%s", `["gmail_send"]`, 1), "%s",
		`[{"what": "a calendar connector", "why": "step 3 adds it to the calendar"}]`, 1), "\n", "")}
	r = se.tool(&makeSkillTool{m: se.m}, 7, "description", "email the list and put it on my calendar")
	if r["status"] != "drafted" || !strings.Contains(r["message"].(string), "a calendar connector and gmail_send") {
		t.Fatalf("missing: %v", r)
	}
	id = r["draft_id"].(string)
	items = se.items()
	card = items[len(items)-1]
	if elems := card.Metadata["interactive_elements"].([]any); len(elems) != 1 || !strings.Contains(card.Body, "(/connectors)") {
		t.Fatalf("card with a missing tool %+v", card)
	}
	if res := cb(7, "save_skill"); res.Error == "" {
		t.Fatal("a skill with a missing tool was saved")
	}
	if res := cb(7, "discard_skill"); !res.Success {
		t.Fatalf("discard: %+v", res)
	}
	if _, err := se.m.skills.Get(se.ctx, sigHH, 7, id); err == nil {
		t.Fatal("discarded draft still stored")
	}
}

// The Skills page's API: a member's own and the shared ones; only the owner (or an admin, for a
// shared one) edits; only the owner shares.
func TestSkillRoutes(t *testing.T) {
	se := newSkillEnv(t, false)
	fa := se.env.auth
	owner, other, admin := fa.addUser(7, sigHH, authn.RoleMember), fa.addUser(8, sigHH, authn.RoleMember), fa.addUser(9, sigHH, authn.RoleAdmin)
	outsider := fa.addUser(10, "hh-other", authn.RoleMember)
	base := "/api/v0/mobile/household/" + sigHH + "/skills"
	mine := se.save(7, "Weekly groceries", "groceries", "order them", false, "do the groceries")
	shared := se.save(7, "Bin night", "bins", "remind me", true)
	draft, _ := se.m.skills.Create(se.ctx, skills.Skill{HouseholdID: sigHH, UserID: 7, Name: "Draft", Instructions: "x"})

	r := se.do("GET", base, nil, bearer(owner)).want(200).json()
	if len(r["skills"].([]any)) != 2 || len(r["drafts"].([]any)) != 1 {
		t.Fatalf("owner lists %v", r)
	}
	r = se.do("GET", base, nil, bearer(other)).want(200).json()
	if s := r["skills"].([]any); len(s) != 1 || s[0].(map[string]any)["can_edit"] != false || len(r["drafts"].([]any)) != 0 {
		t.Fatalf("other lists %v", r)
	}
	se.do("GET", "/api/v0/mobile/household/"+sigHH+"/skills", nil, bearer(outsider)).want(403)

	se.do("PUT", base+"/"+mine.ID, map[string]any{"name": "x"}, bearer(other)).want(404)
	se.do("PUT", base+"/"+shared.ID, map[string]any{"name": "x"}, bearer(other)).want(403)
	se.do("PUT", base+"/"+shared.ID, map[string]any{"may_send": true}, bearer(owner)).want(200)
	se.do("PUT", base+"/"+shared.ID, map[string]any{"name": "Bins"}, bearer(admin)).want(200)
	if got, _ := se.m.skills.Get(se.ctx, sigHH, 7, shared.ID); !got.MaySend {
		t.Fatal("an admin's rename cleared may_send")
	}
	// An admin's rewrite isn't what the owner allowed to send: it turns may_send off.
	r = se.do("PUT", base+"/"+shared.ID, map[string]any{"instructions": "remind me at 8pm"}, bearer(admin)).want(200).json()
	if got, _ := se.m.skills.Get(se.ctx, sigHH, 7, shared.ID); got.MaySend || r["may_send"] != false {
		t.Fatalf("admin rewrite kept may_send: %v", r)
	}
	se.do("PUT", base+"/"+shared.ID, map[string]any{"visibility": "private"}, bearer(admin)).want(403)
	se.do("PUT", base+"/"+mine.ID, map[string]any{"name": ""}, bearer(owner)).want(400)
	r = se.do("PUT", base+"/"+mine.ID, map[string]any{"visibility": "household", "examples": []string{"groceries please"}}, bearer(owner)).want(200).json()
	if r["visibility"] != "household" {
		t.Fatalf("share: %v", r)
	}
	se.do("PUT", base+"/"+draft.ID, map[string]any{"saved": true}, bearer(owner)).want(200)

	r = se.do("POST", base+"/"+mine.ID+"/try", map[string]any{}, bearer(other)).want(202).json()
	if r["request"] != "groceries please" || len(se.planJobs()) != 1 || !strings.Contains(se.planJobs()[0], `"user_id":8`) {
		t.Fatalf("try as another member: %v %v", r, se.planJobs())
	}

	se.llm.answers = []string{`{"reply": "Done.", "skill": {"name": "Weekly groceries", "when_to_use": "groceries", "examples": ["a", "b", "c"],` +
		` "instructions": "order them, and text me when it's placed", "uses": [], "missing": []}}`}
	r = se.do("POST", base+"/"+mine.ID+"/revise", map[string]any{"change": "text me when it's placed"}, bearer(owner)).want(200).json()
	if !strings.Contains(r["instructions"].(string), "text me") {
		t.Fatalf("revise: %v", r)
	}
	if got, _ := se.m.skills.Get(se.ctx, sigHH, 7, mine.ID); got.Instructions != "order them" {
		t.Fatalf("revise saved: %q", got.Instructions)
	}
	se.do("DELETE", base+"/"+mine.ID, nil, bearer(other)).want(403)
	se.do("DELETE", base+"/"+mine.ID, nil, bearer(owner)).want(204)
}

// The skill tools are offered only for a known speaker.
func TestSkillToolsGated(t *testing.T) {
	se := newSkillEnv(t, false)
	for _, n := range []string{"use_skill", "find_skill", "make_skill"} {
		if _, ok := se.m.tools.Get(n); !ok {
			t.Fatalf("%s not registered", n)
		}
		r := se.tool(map[string]servertools.ServerTool{"use_skill": &useSkillTool{m: se.m}, "find_skill": &findSkillTool{m: se.m},
			"make_skill": &makeSkillTool{m: se.m}}[n], 0, "skill", "x", "query", "x", "description", "x")
		if r["error"] != "no_speaker" {
			t.Fatalf("%s for an unknown speaker: %v", n, r)
		}
	}
}
