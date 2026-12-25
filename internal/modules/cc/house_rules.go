package cc

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// House rules (N15, docs/SIMPLE-SETUP.md): plain sentences, each optionally for one person.
// On save the model reads a sentence into a limit (which tools, which control_device actions,
// which device); before a tool runs, live turns (engine step 2e) and errand steps check the
// limits with no model involved. A sentence the model can't read as a limit stays guidance:
// auto-review reads it with autonomy.instructions, and it is never enforced on a guess.

const (
	maxHouseRules       = 50
	maxHouseRuleLength  = 300
	houseRuleReadFor    = 60 * time.Second
	houseRuleMaxTokens  = 400
	houseRuleGuidance   = "Jarvis can't check this one before acting, so it's guidance only."
	houseRuleDeviceTool = "control_device"
)

// houseLimit is what a rule stops: a call to one of Tools, narrowed to Actions (control_device's
// action argument) and to Device when they are set. Device is the rule's device word; DeviceIDs
// are the registered devices it named when the rule was saved, so a rule follows its device
// through a rename. The word still holds a device it names that isn't registered (a speaker's
// own) or was added later. No DeviceIDs: the word named no registered device yet, or the rule was
// saved before ids were kept; houseRules looks again on each read and saves any it finds.
type houseLimit struct {
	Tools     []string `json:"tools"`
	Actions   []string `json:"actions,omitempty"`
	Device    string   `json:"device,omitempty"`
	DeviceIDs []string `json:"device_ids,omitempty"`
}

type houseRule struct {
	ID       string
	Text     string
	PersonID int64 // 0: everyone
	Limit    *houseLimit
	Reading  string
}

// houseTarget is what a call acts on: the names it could mean (its own words, and each device's
// name and entity id), and those devices' domains and ids.
type houseTarget struct{ names, domains, ids []string }

// appliesTo reports whether the rule limits this person's call. An unidentified speaker (uid 0)
// is held only to rules for everyone. target is read only when the rule needs it.
func (r houseRule) appliesTo(uid int64, tool string, args *pyjson.Object, target func() houseTarget) bool {
	if r.Limit == nil || (r.PersonID != 0 && r.PersonID != uid) || !slices.Contains(r.Limit.Tools, tool) {
		return false
	}
	if tool != houseRuleDeviceTool {
		return true
	}
	if !r.Limit.holdsAction(strings.ToLower(strings.TrimSpace(argStr(args, "action"))), target) {
		return false
	}
	d := deviceWords(r.Limit.Device)
	if d == "" {
		return true
	}
	t := target()
	return slices.ContainsFunc(t.ids, func(id string) bool { return slices.Contains(r.Limit.DeviceIDs, id) }) ||
		slices.ContainsFunc(t.names, func(s string) bool { return strings.Contains(s, d) })
}

// namesDevice reports whether a device word names this device (its name or entity id).
func namesDevice(word string, d *deviceRow) bool {
	w := deviceWords(word)
	return w != "" && (strings.Contains(deviceWords(d.name), w) || strings.Contains(deviceWords(d.entityID), w))
}

// deviceTarget is one registered device as a call's target.
func deviceTarget(d *deviceRow) houseTarget {
	return houseTarget{names: []string{deviceWords(d.name), deviceWords(d.entityID)}, domains: []string{d.domain}, ids: []string{d.id}}
}

// holdsAction reports whether an action does something the limit forbids. The app's buttons and
// packages send more actions than a rule names, so an action is also held as what it does to the
// device: a toggle turns a light on or off, a position opens or closes a cover. An action that
// isn't given can't be told apart, so any limit holds it.
func (l houseLimit) holdsAction(action string, target func() houseTarget) bool {
	if len(l.Actions) == 0 || action == "" || slices.Contains(l.Actions, action) {
		return true
	}
	names := func(as ...string) bool {
		return slices.ContainsFunc(as, func(a string) bool { return slices.Contains(l.Actions, a) })
	}
	on := func(domain string) bool { return slices.Contains(target().domains, domain) }
	switch {
	case action == "turn_on":
		return names("open_cover") && on("cover") || names("set_mode") && on("climate")
	case action == "turn_off":
		return names("close_cover") && on("cover") || names("set_mode") && on("climate")
	case action == "toggle":
		return names("turn_on", "turn_off") || names("open_cover", "close_cover") && on("cover") ||
			names("lock", "unlock") && on("lock") || names("set_mode") && on("climate")
	case action == "set_position":
		return names("open_cover", "close_cover")
	case action == "open" || strings.HasPrefix(action, "open_"):
		return names("open_cover")
	case action == "close" || strings.HasPrefix(action, "close_"):
		return names("close_cover")
	case strings.HasPrefix(action, "start_"): // a dishwasher's start_eco
		return names("start")
	}
	return false
}

func argStr(args *pyjson.Object, k string) string {
	if args == nil {
		return ""
	}
	v, _ := args.Get(k)
	s, _ := v.(string)
	return s
}

// deviceWords reads a name or entity id as words: "lock.front_door" is "lock front door".
func deviceWords(s string) string {
	return normName(strings.NewReplacer("_", " ", ".", " ").Replace(s))
}

// houseRuleDevices is the call's own device_name and entity_id, plus every device the tool may
// act on: the one resolveDevice picks, or, when it can't pick, all the name matches it chose
// between (a call that could mean the held device is refused).
func (m *Module) houseRuleDevices(ctx context.Context, hh string, args *pyjson.Object) (houseTarget, error) {
	entity, name := argStr(args, "entity_id"), argStr(args, "device_name")
	out := houseTarget{names: []string{deviceWords(name), deviceWords(entity)}}
	devs, err := m.queryDevices(ctx, `d.household_id = ? AND COALESCE(d.is_active, 1) = 1`, hh)
	if err != nil {
		return out, err
	}
	cands := []*deviceRow{}
	if d, _ := resolveDevice(devs, entity, name); d != nil {
		cands = append(cands, d)
	} else {
		exact, part := devicesNamed(devs, normName(name))
		cands = append(exact, part...)
	}
	for _, d := range cands {
		t := deviceTarget(d)
		out.names, out.domains, out.ids = append(out.names, t.names...), append(out.domains, t.domains...), append(out.ids, t.ids...)
	}
	return out, nil
}

// houseRuleRefusal is what a call stopped by a rule gets instead of running.
func houseRuleRefusal(r houseRule) string {
	return fmt.Sprintf("Not done: it's against a house rule, %q Say so plainly; don't try another way.", r.Text)
}

// houseRuleBlock returns the refusal for a call one of the household's rules stops, or "". A
// failed lookup refuses: the rules are limits, and running past them is the unsafe side.
func (m *Module) houseRuleBlock(ctx context.Context, hh string, uid int64, tool string, args *pyjson.Object) string {
	r, err := m.houseRuleHeld(ctx, hh, uid, tool, args)
	if err != nil {
		return houseRuleUnchecked
	}
	if r != nil {
		return houseRuleRefusal(*r)
	}
	return ""
}

const houseRuleUnchecked = "Not done: Jarvis couldn't check the house rules just now. Try again in a moment."

// houseRuleHeld is the first of the household's rules that stops this call, or nil. An error
// means the rules (or the devices they name) couldn't be read: the caller refuses.
func (m *Module) houseRuleHeld(ctx context.Context, hh string, uid int64, tool string, args *pyjson.Object) (*houseRule, error) {
	return m.houseRuleHeldIn(ctx, hh, uid, tool, args, func() (houseTarget, error) { return m.houseRuleDevices(ctx, hh, args) })
}

// houseRuleHeldIn is houseRuleHeld with the call's target looked up by look (once, when a rule needs it).
func (m *Module) houseRuleHeldIn(ctx context.Context, hh string, uid int64, tool string, args *pyjson.Object, look func() (houseTarget, error)) (*houseRule, error) {
	rules, err := m.houseRules(ctx, hh)
	if err != nil {
		m.deps.Log.Warn("cc: house rules unavailable; the call is refused", "household", hh, "tool", tool, "err", err)
		return nil, err
	}
	var named houseTarget
	var namedErr error
	looked := false
	devices := func() houseTarget {
		if !looked {
			looked = true
			named, namedErr = look()
		}
		return named
	}
	for _, r := range rules {
		applies := r.appliesTo(uid, tool, args, devices)
		if namedErr != nil {
			m.deps.Log.Warn("cc: devices unavailable for the house rules; the call is refused", "household", hh, "tool", tool, "err", namedErr)
			return nil, namedErr
		}
		if applies {
			m.deps.Log.Info("cc: house_rule_refused", "household", hh, "rule", r.ID, "tool", tool, "user", uid)
			return &r, nil
		}
	}
	return nil, nil
}

// houseRuleTold is the status and refusal a person's own tap gets (an app button, a card); 0 runs it.
func (m *Module) houseRuleTold(ctx context.Context, hh string, uid int64, tool string, args *pyjson.Object) (int, string) {
	r, err := m.houseRuleHeld(ctx, hh, uid, tool, args)
	return houseRuleToldOf(r, err)
}

// houseRuleToldOn is houseRuleTold for an action on a device the route already loaded: that row
// is the target, active or not (an inactive device still takes the app's controls).
func (m *Module) houseRuleToldOn(ctx context.Context, hh string, uid int64, d *deviceRow, action string) (int, string) {
	r, err := m.houseRuleHeldIn(ctx, hh, uid, houseRuleDeviceTool, houseRuleDeviceArgs(d, action),
		func() (houseTarget, error) { return deviceTarget(d), nil })
	return houseRuleToldOf(r, err)
}

func houseRuleToldOf(r *houseRule, err error) (int, string) {
	switch {
	case err != nil:
		return http.StatusServiceUnavailable, houseRuleUnchecked
	case r != nil:
		return http.StatusForbidden, fmt.Sprintf("Not done: it's against a house rule, %q", r.Text)
	}
	return 0, ""
}

// houseRuleCallbackArgs is a package command's @callback as the rules read it: its data, with the
// callback's name as the action when that is one (the node runs the "unlock" callback whatever
// data.action says). Another callback's data.action is read as what it does (it comes from the
// card); one with no action is held by any limit on its device.
func houseRuleCallbackArgs(callback string, data any) *pyjson.Object {
	args := pyjson.NewObject()
	if o, _ := toPy(data).(*pyjson.Object); o != nil {
		for _, k := range o.Keys() {
			v, _ := o.Get(k)
			args.Set(k, v)
		}
	}
	if slices.Contains(deviceActions, callback) {
		args.Set("action", callback)
	}
	if argStr(args, "device_name") == "" {
		args.Set("device_name", argStr(args, "name"))
	}
	return args
}

// houseRuleDeviceArgs is control_device's arguments for an action on one registered device.
func houseRuleDeviceArgs(d *deviceRow, action string) *pyjson.Object {
	o := pyjson.NewObject()
	o.Set("entity_id", d.entityID)
	o.Set("device_name", d.name)
	o.Set("action", action)
	return o
}

// POST /node/house-rules/check {"tool", "args", "user_id"?}: a speaker asks before it runs a
// tool on its own (a quick route, a routine step), so the household's rules hold there too.
// The answer is {"refused": the refusal, or ""}.
func (m *Module) handleNodeHouseRuleCheck(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	var body struct {
		Tool   string          `json:"tool"`
		Args   json.RawMessage `json:"args"`
		UserID *int64          `json:"user_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body); err != nil || body.Tool == "" {
		detail(w, http.StatusBadRequest, "tool and args are required")
		return
	}
	if n.HouseholdID == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"refused": ""})
		return
	}
	var uid int64
	if body.UserID != nil {
		uid = *body.UserID
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"refused": m.houseRuleBlock(r.Context(), n.HouseholdID, uid, body.Tool, argsObject(string(body.Args)))})
}

func (m *Module) houseRules(ctx context.Context, hh string) ([]houseRule, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, text, COALESCE(person_id, 0), COALESCE(limit_json, ''), reading
		FROM cc_house_rules WHERE household_id = ? ORDER BY created_at, id`, hh)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []houseRule
	for rows.Next() {
		var r houseRule
		var lim string
		if err := rows.Scan(&r.ID, &r.Text, &r.PersonID, &lim, &r.Reading); err != nil {
			return nil, err
		}
		if lim != "" {
			r.Limit = &houseLimit{}
			if err := json.Unmarshal([]byte(lim), r.Limit); err != nil {
				return nil, fmt.Errorf("house rule %s: %w", r.ID, err)
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if l := out[i].Limit; l != nil && l.Device != "" && len(l.DeviceIDs) == 0 {
			m.saveHouseRuleDeviceIDs(ctx, hh, out[i].ID, l)
		}
	}
	return out, nil
}

// houseRuleDeviceIDs is every registered device (active or not) a device word names.
func (m *Module) houseRuleDeviceIDs(ctx context.Context, hh, word string) ([]string, error) {
	devs, err := m.queryDevices(ctx, `d.household_id = ?`, hh)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, d := range devs {
		if namesDevice(word, d) {
			ids = append(ids, d.id)
		}
	}
	return ids, nil
}

// saveHouseRuleDeviceIDs moves a rule saved by its device word alone onto the ids of the devices
// the word names now. On failure the word still holds them; the next read tries again.
func (m *Module) saveHouseRuleDeviceIDs(ctx context.Context, hh, id string, l *houseLimit) {
	ids, err := m.houseRuleDeviceIDs(ctx, hh, l.Device)
	if err == nil && len(ids) > 0 {
		l.DeviceIDs = ids
		j, _ := json.Marshal(l)
		_, err = m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_house_rules SET limit_json = ? WHERE id = ?`, string(j), id)
	}
	if err != nil {
		m.deps.Log.Warn("cc: house rule's devices not saved", "rule", id, "err", err)
	}
}

// houseRuleNaming is the first enforced rule that names this registered device, or nil.
func (m *Module) houseRuleNaming(ctx context.Context, hh, deviceID string) (*houseRule, error) {
	rules, err := m.houseRules(ctx, hh)
	if err != nil {
		return nil, err
	}
	for _, r := range rules {
		if r.Limit != nil && slices.Contains(r.Limit.DeviceIDs, deviceID) {
			return &r, nil
		}
	}
	return nil, nil
}

// houseRuleGuidanceText is the rules auto-review reads beside autonomy.instructions.
func (m *Module) houseRuleGuidanceText(ctx context.Context, hh string) string {
	rules, err := m.houseRules(ctx, hh)
	if err != nil {
		return ""
	}
	var lines []string
	for _, r := range rules {
		who := ""
		if r.PersonID != 0 {
			who = " (for " + cmp.Or(m.userName(ctx, r.PersonID), "one member") + ")"
		}
		lines = append(lines, "- "+r.Text+who)
	}
	if len(lines) == 0 {
		return ""
	}
	return "House rules:\n" + strings.Join(lines, "\n")
}

// --- reading a rule ---

// houseTool is one tool a rule can limit, from the server's tool registry.
type houseTool struct{ Name, Description string }

func (m *Module) houseRuleCatalog() []houseTool {
	if m.tools == nil {
		return nil
	}
	var out []houseTool
	for _, d := range m.tools.Definitions(m.tools.Names()) {
		var def struct {
			Function struct{ Name, Description string } `json:"function"`
		}
		if json.Unmarshal([]byte(pyjson.Dumps(d, false)), &def) == nil && def.Function.Name != "" {
			out = append(out, houseTool{def.Function.Name, def.Function.Description})
		}
	}
	return out
}

// deviceActions are the actions a rule can name: control_device's own (device_tool.go's enum) and
// the app's buttons'. holdsAction covers the other actions the app can send.
var deviceActions = []string{"turn_on", "turn_off", "play", "pause", "volume_up", "volume_down", "next", "previous",
	"lock", "unlock", "set_temperature", "set_mode", "set_brightness", "set_color", "open_cover", "close_cover", "start", "stop"}

const houseRuleSystem = `You read one house rule for Jarvis, a home assistant, into a limit Jarvis checks before it uses a tool.
A limit stops calls to the listed tools. For control_device narrow it to the actions the rule forbids ("change the thermostat" is set_temperature and set_mode; "never unlock the front door" is unlock only; "can't open the garage" is open_cover: a limit needn't cover what the rule allows). device is a word in one device's own name, only when the rule names one specific device ("front door", "garage"); a kind of device ("thermostat", "lights") is not a device word: leave it empty and use actions.
Who the rule is for is already handled: Jarvis holds only that person to the limit, so a rule naming a person is fine.
The limit only stops things. If the rule is about a time of day, how to talk, what to remember, or anything the tools below can't stop exactly, answer no tools and say why in why_not, in one plain sentence under 15 words with no tool names. Never stretch a vague rule to block more than it says.
reading is how you read the rule, as a short plain sentence starting lowercase with no name, such as "can't change the thermostat's temperature or mode". No tool names, no jargon.`

// houseRuleSchema is {"name", "schema"}, the json_schema shape (llm.ResponseSchema): bare, the
// engine doesn't hold the answer to it (seen live: fields missing).
var houseRuleSchema = json.RawMessage(`{"name":"house_rule","schema":{"type":"object","properties":{` +
	`"tools":{"type":"array","items":{"type":"string"}},"actions":{"type":"array","items":{"type":"string"}},` +
	`"device":{"type":"string"},"reading":{"type":"string","maxLength":160},"why_not":{"type":"string","maxLength":240}},` +
	`"required":["tools","actions","device","reading","why_not"]}}`)

func houseRulePrompt(text, person string, catalog []houseTool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Rule: %s\nWho it's for: %s\n\nTools:\n", text, cmp.Or(person, "everyone in the home"))
	for _, t := range catalog {
		fmt.Fprintf(&b, "- %s: %s\n", t.Name, t.Description)
	}
	fmt.Fprintf(&b, "\ncontrol_device actions: %s\n", strings.Join(deviceActions, ", "))
	return b.String()
}

// parseHouseRuleAnswer keeps only what Jarvis can check: tools in the catalog, control_device
// actions it knows. No tools left is guidance only (nil limit), and so is an action it doesn't
// know: dropping it would leave a limit on more (or less) than the rule says.
func parseHouseRuleAnswer(content string, catalog []houseTool) (*houseLimit, string, error) {
	var a struct {
		Tools, Actions  []string
		Device, Reading string
		WhyNot          string `json:"why_not"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &a); err != nil {
		return nil, "", err
	}
	guidance := func() (*houseLimit, string, error) {
		why := "it isn't something Jarvis can check before acting"
		if w := strings.TrimRight(strings.TrimSpace(a.WhyNot), ". "); w != "" && len(a.Tools) == 0 {
			why = w // beside tools it explains a limit that isn't there
		}
		r, n := utf8.DecodeRuneInString(why)
		return nil, string(unicode.ToUpper(r)) + why[n:] + ". " + houseRuleGuidance, nil
	}
	lim := &houseLimit{Device: strings.ToLower(strings.TrimSpace(a.Device))}
	for _, t := range a.Tools {
		if slices.ContainsFunc(catalog, func(c houseTool) bool { return c.Name == t }) && !slices.Contains(lim.Tools, t) {
			lim.Tools = append(lim.Tools, t)
		}
	}
	if !slices.Contains(lim.Tools, houseRuleDeviceTool) {
		lim.Device = "" // actions and a device word narrow control_device only
	} else if len(a.Actions) > 0 || lim.Device != "" {
		for _, x := range a.Actions {
			if !slices.Contains(deviceActions, x) {
				return guidance()
			}
			if !slices.Contains(lim.Actions, x) {
				lim.Actions = append(lim.Actions, x)
			}
		}
		// The rule is about what a device does, so it says nothing about the other tools.
		lim.Tools = []string{houseRuleDeviceTool}
	}
	if len(lim.Tools) == 0 || strings.TrimSpace(a.Reading) == "" {
		return guidance()
	}
	return lim, strings.TrimRight(strings.TrimSpace(a.Reading), "."), nil
}

// readHouseRule asks the model how to enforce a rule. It returns the limit (nil: guidance only)
// and the plain reading shown under the rule.
func (m *Module) readHouseRule(ctx context.Context, text, person string) (*houseLimit, string, error) {
	if m.LLM == nil {
		return nil, "", errors.New("no model")
	}
	catalog := m.houseRuleCatalog()
	ctx, cancel := context.WithTimeout(ctx, houseRuleReadFor)
	defer cancel()
	temp, maxTokens, budget := 0.0, houseRuleMaxTokens, 0
	resp, err := m.LLM.Chat(ctx, llm.ChatRequest{Label: m.featureSlot(ctx, SettingReviewModel, llm.LabelBackground),
		Temperature: &temp, MaxTokens: &maxTokens, ReasoningBudget: &budget,
		ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseSchema, JSONSchema: houseRuleSchema},
		Messages: []llm.Message{
			{Role: "system", Content: llm.TextContent(houseRuleSystem)},
			{Role: "user", Content: llm.TextContent(houseRulePrompt(text, person, catalog))},
		}})
	if err != nil {
		return nil, "", err
	}
	return parseHouseRuleAnswer(resp.Content, catalog)
}

// --- routes (any member reads; a household admin or owner adds and removes, as settings) ---

func (m *Module) registerHouseRules(mux *http.ServeMux) {
	const path = "/api/v0/mobile/household/{household_id}/house-rules"
	mux.HandleFunc("GET "+path, m.user(m.handleListHouseRules))
	mux.HandleFunc("POST "+path, m.user(m.handleAddHouseRule))
	mux.HandleFunc("DELETE "+path+"/{id}", m.user(m.handleDeleteHouseRule))
	mux.HandleFunc("POST /api/v0/node/house-rules/check", m.node(m.handleNodeHouseRuleCheck))
}

func (m *Module) houseRuleJSON(ctx context.Context, r houseRule) map[string]any {
	out := map[string]any{"id": r.ID, "text": r.Text, "person_id": nil, "person_name": nil, "enforced": r.Limit != nil}
	who := "Everyone"
	if r.PersonID != 0 {
		name := cmp.Or(m.userName(ctx, r.PersonID), "One member")
		out["person_id"], out["person_name"], who = r.PersonID, name, name
	}
	if r.Limit != nil {
		out["reading"] = who + ": " + r.Reading + m.houseRuleDeviceNames(ctx, r.Limit) + "."
		out["limit"] = r.Limit
	} else {
		out["reading"] = r.Reading
		out["limit"] = nil
	}
	return out
}

// houseRuleDeviceNames is " (Big Door)": the current names of the devices a rule holds, so a
// renamed device still shows under the rule that follows it.
func (m *Module) houseRuleDeviceNames(ctx context.Context, l *houseLimit) string {
	var names []string
	for _, id := range l.DeviceIDs {
		var n string
		if m.deps.DB.Read.QueryRowContext(ctx, `SELECT name FROM cc_devices WHERE id = ?`, id).Scan(&n) == nil {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return " (" + strings.Join(names, ", ") + ")"
}

func (m *Module) handleListHouseRules(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx, hh := r.Context(), r.PathValue("household_id")
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleMember); err != nil {
		m.writeErr(w, err)
		return
	}
	rules, err := m.houseRules(ctx, hh)
	if err != nil {
		m.internalError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rules))
	for _, x := range rules {
		out = append(out, m.houseRuleJSON(ctx, x))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"rules": out})
}

// POST …/house-rules {"text", "person_id"?}: reads the rule and saves it with its reading. A
// rule the model can't be asked about is not saved (503), so nothing is kept unread.
func (m *Module) handleAddHouseRule(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx, hh := r.Context(), r.PathValue("household_id")
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin); err != nil {
		m.writeErr(w, err)
		return
	}
	var body struct {
		Text     string `json:"text"`
		PersonID *int64 `json:"person_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
		detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" || len([]rune(body.Text)) > maxHouseRuleLength {
		detail(w, http.StatusBadRequest, fmt.Sprintf("text: 1 to %d characters", maxHouseRuleLength))
		return
	}
	var person int64
	if body.PersonID != nil && *body.PersonID != 0 {
		person = *body.PersonID
		if _, member, err := m.Auth.HouseholdRole(ctx, person, hh); err != nil {
			m.internalError(w, err)
			return
		} else if !member {
			detail(w, http.StatusBadRequest, "person_id: not a member of this household")
			return
		}
	}
	var n int
	if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM cc_house_rules WHERE household_id = ?`, hh).Scan(&n); err != nil {
		m.internalError(w, err)
		return
	}
	if n >= maxHouseRules {
		detail(w, http.StatusBadRequest, fmt.Sprintf("A home can have at most %d house rules.", maxHouseRules))
		return
	}
	lim, reading, err := m.readHouseRule(ctx, body.Text, m.userName(ctx, person))
	if err != nil {
		m.deps.Log.Warn("cc: house rule unread", "household", hh, "err", err)
		detail(w, http.StatusServiceUnavailable, "Jarvis couldn't read the rule just now. Check that its brain is working, then try again.")
		return
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		m.internalError(w, err)
		return
	}
	if lim != nil && lim.Device != "" {
		if lim.DeviceIDs, err = m.houseRuleDeviceIDs(ctx, hh, lim.Device); err != nil {
			m.internalError(w, err)
			return
		}
	}
	rule := houseRule{ID: "hr_" + hex.EncodeToString(b), Text: body.Text, PersonID: person, Limit: lim, Reading: reading}
	var limJSON, personCol any
	if lim != nil {
		j, _ := json.Marshal(lim)
		limJSON = string(j)
	}
	if person != 0 {
		personCol = person
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_house_rules
		(id, household_id, text, person_id, limit_json, reading, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rule.ID, hh, rule.Text, personCol, limJSON, reading, u.ID, m.now().UTC().Format(time.RFC3339Nano)); err != nil {
		m.internalError(w, err)
		return
	}
	m.deps.Log.Info("cc: house rule added", "household", hh, "rule", rule.ID, "enforced", lim != nil, "by", u.ID)
	httpx.WriteJSON(w, http.StatusCreated, m.houseRuleJSON(ctx, rule))
}

func (m *Module) handleDeleteHouseRule(w http.ResponseWriter, r *http.Request, u authn.User) {
	ctx, hh := r.Context(), r.PathValue("household_id")
	if err := m.requireRole(ctx, u.ID, hh, authn.RoleAdmin); err != nil {
		m.writeErr(w, err)
		return
	}
	res, err := m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_house_rules WHERE id = ? AND household_id = ?`, r.PathValue("id"), hh)
	if err == nil {
		var n int64
		if n, err = res.RowsAffected(); err == nil && n == 0 {
			detail(w, http.StatusNotFound, "No such house rule")
			return
		}
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// purgeHouseRules removes the rules about a deleted account (their person is gone).
func purgeHouseRules(ctx context.Context, tx *sql.Tx, uid int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM cc_house_rules WHERE person_id = ?`, uid)
	return err
}
