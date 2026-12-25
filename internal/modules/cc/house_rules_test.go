package cc

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/channels"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
)

const thermostatTools = `[
 {"type": "function", "function": {"name": "control_device", "description": "Control a smart-home device.",
  "parameters": {"type": "object", "properties": {"device_name": {"type": "string"}, "action": {"type": "string"},
  "value": {"type": "string"}}, "required": ["device_name", "action"]}},
  "keywords": ["thermostat", "lights"]}]`

func addHouseRule(t *testing.T, e *env, id string, person any, text, limit string) {
	t.Helper()
	if _, err := e.m.deps.DB.Write.Exec(`INSERT INTO cc_house_rules
		(id, household_id, text, person_id, limit_json, reading, created_by, created_at) VALUES (?, ?, ?, ?, ?, 'x', 7, '2026-12-24T00:00:00Z')`,
		id, voiceHH, text, person, limit); err != nil {
		t.Fatal(err)
	}
}

// toldRule reports whether the model got the rule's refusal as the tool result.
func toldRule(ve *voiceEnv, rule string) bool {
	for _, m := range ve.eng.last()["messages"].([]any) {
		mm := m.(map[string]any)
		if c, _ := mm["content"].(string); mm["role"] == "tool" && strings.Contains(c, "house rule") && strings.Contains(c, rule) {
			return true
		}
	}
	return false
}

// N15: "Sam can't change the thermostat" stops Sam's thermostat call before it reaches the node,
// and the model is told the rule; Alex's same call and an unidentified speaker's run. Sam's
// lights still work (the limit is the thermostat's actions only).
func TestHouseRuleStopsThatPersonsCall(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B, func(m *Module) { m.DevSpeakerHints = true })
	addHouseRule(t, ve.env, "hr_1", 8, "Sam can't change the thermostat.", `{"tools":["control_device"],"actions":["set_temperature","set_mode"]}`)
	ve.start("p1", thermostatTools)
	heat := `{"device_name": "thermostat", "action": "set_temperature", "value": "75"}`

	ve.eng.push(nativeCall("c1", "control_device", heat))
	ve.eng.say("That's against a house rule.")
	r := ve.turn("/api/v0/voice/command", "p1", "set the heat to 75", map[string]any{"speaker_user_id": 8}).want(200).json()
	if r["stop_reason"] == "tool_calls" {
		t.Fatalf("Sam's thermostat call reached the node: %v", r)
	}
	if !toldRule(ve, "Sam can't change the thermostat.") {
		t.Fatal("the model wasn't told the house rule")
	}

	for i, c := range []struct {
		name string
		args string
		hint map[string]any
	}{
		{"alex", heat, map[string]any{"speaker_user_id": 7}},
		{"unidentified", heat, nil},
		{"sam's lights", `{"device_name": "kitchen light", "action": "turn_on"}`, map[string]any{"speaker_user_id": 8}},
	} {
		conv := "q" + string(rune('a'+i)) // a fresh conversation: a speaker stays for the conversation
		ve.start(conv, thermostatTools)
		ve.eng.push(nativeCall("c2", "control_device", c.args))
		r = ve.turn("/api/v0/voice/command", conv, "do it", c.hint).want(200).json()
		if r["stop_reason"] != "tool_calls" {
			t.Fatalf("%s: the call didn't reach the node: %v", c.name, r)
		}
	}
}

// A rule for everyone holds an unidentified speaker too.
func TestHouseRuleForEveryoneHoldsUnknownSpeaker(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B)
	addHouseRule(t, ve.env, "hr_2", nil, "Never unlock the front door.", `{"tools":["control_device"],"actions":["unlock"],"device":"front door"}`)
	ve.start("p1", thermostatTools)
	ve.eng.push(nativeCall("c1", "control_device", `{"device_name": "Front Door", "action": "unlock"}`))
	ve.eng.say("I can't.")
	r := ve.turn("/api/v0/voice/command", "p1", "unlock the front door", nil).want(200).json()
	if r["stop_reason"] == "tool_calls" || !toldRule(ve, "Never unlock the front door.") {
		t.Fatalf("an unknown speaker's unlock wasn't stopped: %v", r)
	}
}

func TestParseHouseRuleAnswer(t *testing.T) {
	cat := []houseTool{{Name: "control_device"}, {Name: "quick_search"}}
	lim, reading, err := parseHouseRuleAnswer(`{"tools": ["control_device", "made_up"], "actions": ["set_temperature"], "device": "", "reading": "can't change the thermostat.", "why_not": ""}`, cat)
	if err != nil || lim == nil || len(lim.Tools) != 1 || len(lim.Actions) != 1 || reading != "can't change the thermostat" {
		t.Fatalf("enforceable: %+v %q %v", lim, reading, err)
	}
	// An action Jarvis doesn't know is guidance: dropped, the limit would hold every action.
	for _, actions := range []string{`["open_the_thing"]`, `["set_temperature", "explode"]`} {
		lim, reading, _ := parseHouseRuleAnswer(`{"tools": ["control_device"], "actions": `+actions+`, "device": "", "reading": "can't open the garage", "why_not": ""}`, cat)
		if lim != nil || !strings.Contains(reading, "guidance only") {
			t.Fatalf("unknown action in %s: %+v %q", actions, lim, reading)
		}
	}
	// Narrowed to an action, a limit is about devices only, whatever other tool the model lists.
	lim, _, _ = parseHouseRuleAnswer(`{"tools": ["quick_search", "control_device"], "actions": ["open_cover"], "device": "Garage", "reading": "can't open the garage", "why_not": ""}`, cat)
	if lim == nil || !slices.Equal(lim.Tools, []string{"control_device"}) || !slices.Equal(lim.Actions, []string{"open_cover"}) || lim.Device != "garage" {
		t.Fatalf("narrowed beside another tool: %+v", lim)
	}
	// Only tools Jarvis knows: none left is guidance, never a guess.
	lim, reading, _ = parseHouseRuleAnswer(`{"tools": ["play_music"], "actions": [], "device": "", "reading": "no music", "why_not": ""}`, cat)
	if lim != nil || !strings.Contains(reading, "guidance only") {
		t.Fatalf("unknown tool: %+v %q", lim, reading)
	}
	lim, reading, _ = parseHouseRuleAnswer(`{"tools": [], "actions": [], "device": "", "reading": "", "why_not": "It's about a time of day"}`, cat)
	if lim != nil || reading != "It's about a time of day. "+houseRuleGuidance {
		t.Fatalf("not enforceable: %+v %q", lim, reading)
	}
	// Seen live (qwen3.5-9b): a why_not ending in a period, starting lowercase, or written beside
	// tools (it then contradicts the limit, so it isn't shown).
	_, reading, _ = parseHouseRuleAnswer(`{"tools": [], "actions": [], "device": "", "reading": "", "why_not": "it's about a time of day."}`, cat)
	if reading != "It's about a time of day. "+houseRuleGuidance {
		t.Fatalf("why_not tidied: %q", reading)
	}
	_, reading, _ = parseHouseRuleAnswer(`{"tools": ["play_music"], "actions": [], "device": "", "reading": "can't play music", "why_not": "the rule names a person."}`, cat)
	if reading != "It isn't something Jarvis can check before acting. "+houseRuleGuidance {
		t.Fatalf("unknown tools with a why_not: %q", reading)
	}
	if _, _, err := parseHouseRuleAnswer("not json", cat); err == nil {
		t.Fatal("unreadable answer accepted")
	}
}

// The routes: an admin adds a rule (read by the model) and removes it; a member reads them but
// can't add; a person outside the household is refused.
func TestHouseRuleRoutes(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B)
	admin := ve.auth.addUser(9, voiceHH, "admin")
	member := ve.auth.addUser(10, voiceHH, "member")
	tool := ve.m.houseRuleCatalog()[0].Name
	path := "/api/v0/mobile/household/" + voiceHH + "/house-rules"

	ve.eng.say(`{"tools": ["` + tool + `"], "actions": [], "device": "", "reading": "can't use it", "why_not": ""}`)
	got := ve.do("POST", path, map[string]any{"text": "Sam can't use it.", "person_id": 8}, bearer(admin)).want(201).json()
	if got["enforced"] != true || got["reading"] != "sam: can't use it." || got["person_name"] != "sam" {
		t.Fatalf("added: %v", got)
	}
	if !strings.Contains(ve.eng.last()["messages"].([]any)[1].(map[string]any)["content"].(string), "Who it's for: sam") {
		t.Fatal("the model wasn't told who the rule is for")
	}
	if msg := ve.m.houseRuleBlock(context.Background(), voiceHH, 8, tool, nil); msg == "" {
		t.Fatal("the saved rule isn't enforced")
	}

	ve.eng.say(`{"tools": [], "actions": [], "device": "", "reading": "", "why_not": "It's about how Jarvis talks"}`)
	g := ve.do("POST", path, map[string]any{"text": "Be polite."}, bearer(admin)).want(201).json()
	if g["enforced"] != false || g["person_id"] != nil || !strings.Contains(g["reading"].(string), "guidance only") {
		t.Fatalf("guidance: %v", g)
	}
	if s := ve.m.houseRuleGuidanceText(context.Background(), voiceHH); !strings.Contains(s, "Be polite.") || !strings.Contains(s, "Sam can't use it. (for sam)") {
		t.Fatalf("auto-review doesn't read the rules: %q", s)
	}

	ve.do("POST", path, map[string]any{"text": "x", "person_id": 999}, bearer(admin)).want(400)
	ve.do("POST", path, map[string]any{"text": "x"}, bearer(member)).want(403)
	list := ve.do("GET", path, nil, bearer(member)).want(200).json()["rules"].([]any)
	if len(list) != 2 {
		t.Fatalf("list: %v", list)
	}
	var id string
	for _, x := range list {
		if x := x.(map[string]any); x["enforced"] == true {
			id = x["id"].(string)
		}
	}
	ve.do("DELETE", path+"/"+id, nil, bearer(member)).want(403)
	ve.do("DELETE", path+"/"+id, nil, bearer(admin)).want(204)
	ve.do("DELETE", path+"/"+id, nil, bearer(admin)).want(404)
	if msg := ve.m.houseRuleBlock(context.Background(), voiceHH, 8, tool, nil); msg != "" {
		t.Fatal("a removed rule still stops calls")
	}
}

// An MCP token acts as its member: a rule for that member stops the call there too.
func TestHouseRuleHoldsMCPCall(t *testing.T) {
	ce := newChatEnv(t, prompts.Gemma4)
	ce.do("POST", "/api/v0/households/"+voiceHH+"/devices/import", map[string]any{"devices": []any{
		map[string]any{"entity_id": "climate.hall", "name": "Thermostat", "domain": "climate"}}}, bearer("tok-7")).want(201)
	addHouseRule(t, ce.env, "hr_m", 7, "Alex can't change the thermostat.", `{"tools":["control_device"],"actions":["set_temperature"]}`)
	s := ce.mcpSession(ce.newMCPToken("tok-7", voiceHH, 0)["token"].(string))
	ce.pub.actionReply = `{"success": true}`
	text, _ := mcpCallText(t, s, "control_device", map[string]any{"device_name": "thermostat", "action": "set_temperature", "value": "75"})
	if !strings.Contains(text, "house rule") || len(ce.pub.commands("action")) != 0 {
		t.Fatalf("the rule didn't stop the MCP call: %s, node got %v", text, ce.pub.commands("action"))
	}
}

// A device word holds the device the tool would act on, however the call names it (review:
// "door" resolved to the one Front Door; an entity id has no spaces).
func TestHouseRuleDeviceWordHoldsTheResolvedDevice(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Qwen3_5_9B)
	addHouseRule(t, ve.env, "hr_3", nil, "Never unlock the front door.", `{"tools":["control_device"],"actions":["unlock","turn_on"],"device":"front door"}`)
	if _, err := ve.m.deps.DB.Write.Exec(`INSERT INTO cc_devices (id, household_id, entity_id, name, domain) VALUES
		('d-door', ?, 'lock.front_door', 'Front Door', 'lock'), ('d-kl', ?, 'light.kitchen', 'Kitchen Light', 'light')`, voiceHH, voiceHH); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args    string
		refused bool
	}{
		{`{"device_name":"door","action":"unlock"}`, true},
		{`{"entity_id":"lock.front_door","device_name":"lock","action":"unlock"}`, true},
		{`{"device_name":"Front Door","action":"unlock"}`, true},
		{`{"device_name":"kitchen light","action":"turn_on"}`, false},
	} {
		v, err := pyjson.Loads(c.args)
		if err != nil {
			t.Fatal(err)
		}
		if got := ve.m.houseRuleBlock(context.Background(), voiceHH, 0, "control_device", v.(*pyjson.Object)) != ""; got != c.refused {
			t.Errorf("%s: refused %v, want %v", c.args, got, c.refused)
		}
	}
}

// N15: the app's device controls hold a member to their house rules (another member's still
// run), a speaker's screen (uid 0) is held to the rules for everyone, and a speaker asks
// /node/house-rules/check before it runs control_device on its own.
func TestHouseRuleHoldsAppAndSpeakerControls(t *testing.T) {
	controlWait = 50 * time.Millisecond
	defer func() { controlWait = 10 * time.Second }()
	e := newEnv(t)
	n := e.createNode("n1", "hh1")
	alex := e.auth.addUser(7, "hh1", authn.RoleMember)
	sam := e.auth.addUser(8, "hh1", authn.RoleMember)
	e.importDevices(alex,
		map[string]any{"entity_id": "climate.hall", "name": "Thermostat", "domain": "climate"},
		map[string]any{"entity_id": "lock.front_door", "name": "Front Door", "domain": "lock"},
	)
	for _, r := range [][]any{
		{"hr_a", 8, "Sam can't change the thermostat.", `{"tools":["control_device"],"actions":["set_temperature","set_mode"]}`},
		{"hr_b", nil, "Never unlock the front door.", `{"tools":["control_device"],"actions":["unlock"],"device":"front door"}`},
	} {
		if _, err := e.m.deps.DB.Write.Exec(`INSERT INTO cc_house_rules
			(id, household_id, text, person_id, limit_json, reading, created_by, created_at) VALUES (?, 'hh1', ?, ?, ?, 'x', 7, '2026-12-24T00:00:00Z')`,
			r[0], r[2], r[1], r[3]); err != nil {
			t.Fatal(err)
		}
	}
	thermo := hhPath + "/devices/" + e.deviceByEntity(alex, "climate.hall")["id"].(string) + "/control"
	heat := map[string]any{"action": "set_temperature", "data": map[string]any{"temperature": 75}}
	e.do("POST", thermo, heat, bearer(sam)).detail(403, `Not done: it's against a house rule, "Sam can't change the thermostat."`)
	if r := e.do("POST", thermo, heat, bearer(alex)).want(200).json(); r["error"] != errNodeTimeout {
		t.Fatalf("Alex's thermostat control didn't go to a node: %v", r)
	}
	lock := "/api/v0/node/devices/" + e.deviceByEntity(alex, "lock.front_door")["id"].(string) + "/control"
	e.do("POST", lock, map[string]any{"action": "unlock", "confirmed": true}, n.h()).detail(403, `Not done: it's against a house rule, "Never unlock the front door."`)
	if r := e.do("POST", lock, map[string]any{"action": "lock", "confirmed": true}, n.h()).want(200).json(); r["error"] != errNodeTimeout {
		t.Fatalf("locking didn't go to a node: %v", r)
	}

	check := func(args map[string]any, uid any) string {
		return e.do("POST", "/api/v0/node/house-rules/check", map[string]any{"tool": "control_device", "args": args, "user_id": uid}, n.h()).want(200).json()["refused"].(string)
	}
	if got := check(map[string]any{"device_name": "door", "action": "unlock"}, nil); !strings.Contains(got, "Never unlock the front door.") {
		t.Fatalf("speaker's unlock: %q", got)
	}
	if got := check(map[string]any{"device_name": "thermostat", "action": "set_temperature"}, 8); !strings.Contains(got, "Sam can't change the thermostat.") {
		t.Fatalf("Sam's thermostat on a speaker: %q", got)
	}
	for _, c := range []struct {
		args map[string]any
		uid  any
	}{{map[string]any{"device_name": "thermostat", "action": "set_temperature"}, 7}, {map[string]any{"device_name": "thermostat", "action": "set_temperature"}, nil},
		{map[string]any{"device_name": "front door", "action": "lock"}, 8}} {
		if got := check(c.args, c.uid); got != "" {
			t.Fatalf("%v for %v refused: %q", c.args, c.uid, got)
		}
	}
	e.do("POST", "/api/v0/node/house-rules/check", map[string]any{"args": map[string]any{}}, n.h()).want(400)
}

// ruleHome is a home (hh1) with node n1, members Alex (7) and Sam (8), and one device of each kind.
type ruleHome struct {
	*env
	n         testNode
	alex, sam string
}

func newRuleHome(t *testing.T) *ruleHome {
	oldControl, oldAction := controlWait, actionWait
	controlWait, actionWait = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { controlWait, actionWait = oldControl, oldAction })
	e := newEnv(t)
	h := &ruleHome{env: e, n: e.createNode("n1", "hh1"), alex: e.auth.addUser(7, "hh1", authn.RoleMember), sam: e.auth.addUser(8, "hh1", authn.RoleMember)}
	e.importDevices(h.alex,
		map[string]any{"entity_id": "climate.hall", "name": "Thermostat", "domain": "climate"},
		map[string]any{"entity_id": "light.porch", "name": "Porch Light", "domain": "light", "protocol": "lifx"},
		map[string]any{"entity_id": "light.kitchen", "name": "Kitchen Light", "domain": "light", "protocol": "lifx"},
		map[string]any{"entity_id": "cover.garage", "name": "Garage Door", "domain": "cover"},
	)
	return h
}

func (h *ruleHome) rule(id string, person any, text, limit string) {
	h.t.Helper()
	if _, err := h.m.deps.DB.Write.Exec(`INSERT INTO cc_house_rules
		(id, household_id, text, person_id, limit_json, reading, created_by, created_at) VALUES (?, 'hh1', ?, ?, ?, 'x', 7, '2026-12-24T00:00:00Z')`,
		id, text, person, limit); err != nil {
		h.t.Fatal(err)
	}
}

// N15: the app's generic action route holds a member to their rules on the registered device: a
// made-up name doesn't get past them, and the node gets the registry's identity, not the client's.
func TestHouseRuleHoldsNodeActions(t *testing.T) {
	h := newRuleHome(t)
	h.rule("hr_a", 8, "Sam can't change the thermostat.", `{"tools":["control_device"],"actions":["set_temperature"],"device":"thermostat"}`)
	c := h.dialNode(h.n)
	c.subscribe("jarvis/nodes/n1/commands")
	const path = "/api/v0/nodes/n1/actions"
	heat := func(name, entity string) map[string]any {
		return map[string]any{"command_name": "control_device", "action_name": "set_temperature",
			"context": map[string]any{"entity_id": entity, "name": name, "local_ip": "10.9.9.9", "temperature": 75}}
	}
	const held = `Not done: it's against a house rule, "Sam can't change the thermostat."`
	h.do("POST", path, heat("Thermostat", "climate.hall"), bearer(h.sam)).detail(403, held)
	h.do("POST", path, heat("Kitchen Light", "climate.hall"), bearer(h.sam)).detail(403, held)
	h.do("POST", path, heat("Thermostat", "climate.made_up"), bearer(h.sam)).detail(404, "Device not found")

	details := func() map[string]any {
		var cmds []map[string]any
		if err := json.Unmarshal(c.next().Payload, &cmds); err != nil || len(cmds) != 1 {
			t.Fatalf("commands %v %v", cmds, err)
		}
		return cmds[0]["details"].(map[string]any)
	}
	// The first command the node gets is Alex's: nothing of Sam's was sent.
	h.do("POST", path, heat("Anything", "climate.hall"), bearer(h.alex)).want(200)
	d := details()
	ctx := d["context"].(map[string]any)
	if d["user_id"] != 7.0 || ctx["name"] != "Thermostat" || ctx["local_ip"] != nil || ctx["temperature"] != 75.0 {
		t.Fatalf("Alex's action: %v", d)
	}
	h.do("POST", path, map[string]any{"command_name": "movies", "action_name": "send", "context": map[string]any{"k": "v"}}, bearer(h.sam)).want(200)
	if d = details(); d["command_name"] != "movies" || d["context"].(map[string]any)["k"] != "v" {
		t.Fatalf("another command's button: %v", d)
	}
}

// N15: the app's Toggle, Open and Close buttons are held as what they do to the device.
func TestHouseRuleHoldsAppButtons(t *testing.T) {
	h := newRuleHome(t)
	h.rule("hr_a", nil, "Never turn off the porch light.", `{"tools":["control_device"],"actions":["turn_off"],"device":"porch light"}`)
	h.rule("hr_b", 8, "Sam can't open the garage.", `{"tools":["control_device"],"actions":["open_cover"],"device":"garage"}`)
	h.rule("hr_c", 8, "Sam can't change the thermostat.", `{"tools":["control_device"],"actions":["set_temperature","set_mode"]}`)
	for _, c := range []struct {
		entity, action, who string
		held                bool
	}{
		{"light.porch", "toggle", h.sam, true},
		{"light.porch", "toggle", h.alex, true},
		{"light.porch", "turn_on", h.sam, false},
		{"light.kitchen", "toggle", h.sam, false},
		{"light.kitchen", "turn_off", h.sam, false},
		{"cover.garage", "open_cover", h.sam, true},
		{"cover.garage", "toggle", h.sam, true},
		{"cover.garage", "set_position", h.sam, true},
		{"cover.garage", "turn_on", h.sam, true},
		{"cover.garage", "close_cover", h.sam, false},
		{"cover.garage", "open_cover", h.alex, false},
		{"climate.hall", "turn_off", h.sam, true},
		{"climate.hall", "turn_off", h.alex, false},
	} {
		path := hhPath + "/devices/" + h.deviceByEntity(h.alex, c.entity)["id"].(string) + "/control"
		want := 200
		if c.held {
			want = 403
		}
		if r := h.do("POST", path, map[string]any{"action": c.action}, bearer(c.who)); r.status != want {
			t.Errorf("%s %s (sam %v): %d %s, want %d", c.action, c.entity, c.who == h.sam, r.status, r.body, want)
		}
	}
}

// N15: a tapped card or notification button that runs a package's control_device callback is held
// for whoever taps it.
func TestHouseRuleHoldsDeviceCallbacks(t *testing.T) {
	ce := newCBEnv(t)
	ce.onlineNode("n1", cbHH)
	alex := ce.auth.addUser(7, cbHH, authn.RoleMember)
	if _, err := ce.d.Write.Exec(`INSERT INTO cc_house_rules (id, household_id, text, person_id, limit_json, reading, created_by, created_at)
		VALUES ('hr_a', ?, 'No unlocking.', 5, '{"tools":["control_device"],"actions":["unlock"],"device":"front door"}', 'x', 7, '2026-12-24T00:00:00Z')`, cbHH); err != nil {
		t.Fatal(err)
	}
	tap := func(callback, name, tok string) *resp {
		return ce.do("POST", "/api/v0/callbacks", map[string]any{"command_name": "control_device", "callback_name": callback,
			"data": map[string]any{"device_name": name}, "target_node_id": "n1"}, bearer(tok))
	}
	tap("unlock", "Front Door", ce.member).detail(403, `Not done: it's against a house rule, "No unlocking."`)
	tap("confirm", "Front Door", ce.member).want(403) // which action it runs can't be told
	tap("lock", "Front Door", ce.member).want(201)
	tap("unlock", "Back Gate", ce.member).want(201)
	tap("unlock", "Front Door", alex).want(201)
	// The node runs the callback named, so the card's own data.action can't hide it.
	ce.do("POST", "/api/v0/callbacks", map[string]any{"command_name": "control_device", "callback_name": "unlock",
		"data": map[string]any{"device_name": "Front Door", "action": "lock"}, "target_node_id": "n1"}, bearer(ce.member)).want(403)
}

// N15: a numbered reply from a linked chat account is the member's tap: held the same, with the
// rule's text as the answer and no job sent to the node.
func TestHouseRuleHoldsNumberedReplies(t *testing.T) {
	ce := newCBEnv(t)
	ce.onlineNode("n1", cbHH)
	ce.auth.addUser(7, cbHH, authn.RoleMember)
	if _, err := ce.d.Write.Exec(`INSERT INTO cc_house_rules (id, household_id, text, person_id, limit_json, reading, created_by, created_at)
		VALUES ('hr_a', ?, 'No unlocking.', 5, '{"tools":["control_device"],"actions":["unlock"],"device":"front door"}', 'x', 7, '2026-12-24T00:00:00Z')`, cbHH); err != nil {
		t.Fatal(err)
	}
	jobs := func() (n int) {
		if err := ce.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_callback_jobs WHERE command_name = 'control_device'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	reply := func(uid int64) (string, int) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan string, 1)
		go func() {
			done <- ce.m.runChannelChoice(ctx, channels.Link{HouseholdID: cbHH, UserID: uid},
				channelChoice{Label: "Unlock", Command: "control_device", Callback: "unlock", NodeID: "n1", Data: map[string]any{"device_name": "Front Door"}})
		}()
		for i := 0; i < 100 && jobs() == 0 && len(done) == 0; i++ {
			time.Sleep(20 * time.Millisecond)
		}
		n := jobs()
		cancel()
		return <-done, n
	}
	if msg, n := reply(5); n != 0 || msg != `Not done: it's against a house rule, "No unlocking."` {
		t.Fatalf("held member's reply: %q, %d jobs", msg, n)
	}
	if _, n := reply(7); n != 1 {
		t.Fatalf("another member's reply: %d jobs, want 1", n)
	}
}

// N15: a rule follows its device: renaming it or taking it out of the list doesn't lift the rule,
// the rule shows the current name, and only a household admin removes a device a rule names.
func TestHouseRuleFollowsTheDevice(t *testing.T) {
	h := newRuleHome(t)
	admin := h.auth.addUser(9, "hh1", authn.RoleAdmin)
	h.rule("hr_b", 8, "Sam can't open the garage.", `{"tools":["control_device"],"actions":["open_cover"],"device":"garage"}`)
	if _, err := h.d.Write.Exec(`UPDATE cc_devices SET entity_id = 'cover.a1b2c3' WHERE entity_id = 'cover.garage'`); err != nil {
		t.Fatal(err)
	}
	garage := hhPath + "/devices/" + h.deviceByEntity(h.alex, "cover.a1b2c3")["id"].(string)
	open := map[string]any{"action": "open_cover"}
	h.do("POST", garage+"/control", open, bearer(h.sam)).want(403) // saved by its word: moved onto the id
	h.do("PATCH", garage, map[string]any{"name": "Big Door"}, bearer(h.sam)).want(200)
	h.do("POST", garage+"/control", open, bearer(h.sam)).want(403)
	h.do("POST", garage+"/control", open, bearer(h.alex)).want(200)
	r := h.do("GET", "/api/v0/mobile/household/hh1/house-rules", nil, bearer(h.alex)).want(200)
	if !strings.Contains(string(r.body), `(Big Door).`) {
		t.Fatalf("the rule doesn't show the device's current name: %s", r.body)
	}

	// Out of the list, the device still takes the app's controls, so the rule still holds them.
	h.do("PATCH", garage, map[string]any{"is_active": false}, bearer(h.sam)).want(200)
	h.do("POST", garage+"/control", map[string]any{"action": "toggle"}, bearer(h.sam)).want(403)
	h.do("POST", "/api/v0/nodes/n1/actions", map[string]any{"command_name": "control_device", "action_name": "toggle",
		"context": map[string]any{"entity_id": "cover.a1b2c3"}}, bearer(h.sam)).want(403)

	h.do("DELETE", garage, nil, bearer(h.sam)).detail(403, `Only a household admin can remove this device: the house rule "Sam can't open the garage." names it.`)
	h.do("DELETE", hhPath+"/devices/"+h.deviceByEntity(h.alex, "light.kitchen")["id"].(string), nil, bearer(h.sam)).want(204)
	h.do("DELETE", garage, nil, bearer(admin)).want(204)
}

// N15: an automation's "Do it" card is held for whoever taps it, and stays for someone who may.
func TestHouseRuleHoldsAutomationCard(t *testing.T) {
	se := newSigEnv(t)
	n := se.createNode("n1", sigHH)
	agent := &fakeNodeAgent{report: nodeReport(), tool: func(string, map[string]any) map[string]any { return map[string]any{"success": true} }}
	se.runNode(n, agent)
	if _, err := se.d.Write.Exec(`INSERT INTO cc_house_rules (id, household_id, text, person_id, limit_json, reading, created_by, created_at)
		VALUES ('hr_a', ?, 'No unlocking.', 8, '{"tools":["control_device"],"actions":["unlock"]}', 'x', 7, '2026-12-24T00:00:00Z')`, sigHH); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if !se.m.emitAutomationCard(ctx, sigHH, nil, "n1", "control_device", map[string]any{"device_name": "front door", "action": "unlock"}, "Someone's home", "Unlock the door") {
		t.Fatal("no card")
	}
	data := se.items()[0].Metadata["interactive_elements"].([]any)[0].(map[string]any)["data"].(map[string]any)
	h, _ := se.m.SignalCallback(automationCommand, "execute")
	sam, alex := int64(8), int64(7)
	if res := h(ctx, SignalCallbackContext{HouseholdID: sigHH, UserID: &sam, Data: data}); res.Success || !strings.Contains(res.Error, "No unlocking.") || agent.called("tool:control_device") {
		t.Fatalf("Sam's tap: %+v, ran %v", res, agent.called("tool:control_device"))
	}
	if res := h(ctx, SignalCallbackContext{HouseholdID: sigHH, UserID: &alex, Data: data}); !res.Success || !agent.called("tool:control_device") {
		t.Fatalf("Alex's tap: %+v", res)
	}
}

// N15: Run now holds the routine's device steps to whoever tapped it. The node gets the other
// steps, and who tapped as house_rules_user_id only (D41: a run has no user).
func TestHouseRuleHoldsRunNow(t *testing.T) {
	e := newRoutineEnv(t)
	sam := e.auth.addUser(8, rhh, authn.RoleMember)
	if _, err := e.d.Write.Exec(`INSERT INTO cc_house_rules (id, household_id, text, person_id, limit_json, reading, created_by, created_at)
		VALUES ('hr_a', ?, 'No heating.', 8, '{"tools":["control_device"],"actions":["set_temperature"]}', 'x', 1, '2026-12-24T00:00:00Z')`, rhh); err != nil {
		t.Fatal(err)
	}
	n := e.createNode("n1", rhh)
	c := e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/commands")
	heat := map[string]any{"command": "control_device", "label": "heat", "args": []any{
		map[string]any{"key": "device_name", "value": "thermostat"}, map[string]any{"key": "action", "value": "set_temperature"}, map[string]any{"key": "value", "value": "75"}}}
	weather := map[string]any{"command": "get_weather", "label": "weather", "args": []any{}}
	both := e.create("Heat to 75", map[string]any{"steps": []any{heat, weather}})
	only := e.create("Just heat", map[string]any{"steps": []any{heat}})
	run := func(rt map[string]any, tok string) chan *resp {
		ch := make(chan *resp, 1)
		go func() {
			ch <- e.do("POST", e.path("/"+rt["id"].(string)+"/run-now"), map[string]any{"node_id": "n1"}, bearer(tok))
		}()
		return ch
	}
	const held = `Not done: it's against a house rule, "No heating."`

	if got := (<-run(only, sam)).want(200).json(); got["status"] != "failed" || got["message"] != held {
		t.Fatalf("Sam's heat-only run: %v", got)
	}
	ch := run(both, sam)
	d := e.answerRoutine(c, n, map[string]any{"success": true, "passed": 1, "failed": 0, "message": "Sunny."})
	if steps, _ := json.Marshal(d["routine"]); strings.Contains(string(steps), "control_device") || !strings.Contains(string(steps), "get_weather") ||
		d["house_rules_user_id"] != 8.0 || d["user_id"] != nil {
		t.Fatalf("Sam's run sent %v", d)
	}
	if got := (<-ch).want(200).json(); got["status"] != "partial" || got["failed"] != 1.0 || got["message"] != held+" Sunny." {
		t.Fatalf("Sam's run: %v", got)
	}
	ch = run(both, e.owner)
	d = e.answerRoutine(c, n, map[string]any{"success": true, "passed": 2, "failed": 0, "message": "Done."})
	if steps, _ := json.Marshal(d["routine"]); !strings.Contains(string(steps), "control_device") || d["house_rules_user_id"] != 1.0 {
		t.Fatalf("the owner's run sent %v", d)
	}
	(<-ch).want(200)
}

// N15: a Simple routine's Run now is held to whoever tapped it, still with no user on the run.
func TestHouseRuleHoldsSimpleRunNow(t *testing.T) {
	for _, c := range []struct {
		who  int64
		held bool
	}{{8, true}, {7, false}} {
		ce := newChatEnv(t, prompts.Qwen3_5_9B)
		tok := ce.auth.addUser(c.who, voiceHH, authn.RoleOwner)
		addHouseRule(t, ce.env, "hr_s", 8, "Sam can't get the weather.", `{"tools":["get_weather"]}`)
		if _, err := ce.d.Write.Exec(`UPDATE cc_nodes SET capabilities = '{"simple_routines":true}' WHERE node_id = ?`, ce.node.id); err != nil {
			t.Fatal(err)
		}
		base := "/api/v0/households/" + voiceHH + "/routines"
		r := ce.do("POST", base, routineBody("Weather", map[string]any{"mode": "simple", "utterance": "Tell me the weather", "steps": []any{}}), bearer(tok)).want(201).json()
		ce.pub.toolReply = `{"output":{"success":true}}`
		ce.eng.push(engineReply{toolCalls: []map[string]any{{"id": "c1", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"city":"Boston"}`}}}})
		ce.eng.say("Finished. <exchange_complete/>")
		ce.do("POST", base+"/"+r["id"].(string)+"/run-now", map[string]any{"node_id": ce.node.id}, bearer(tok)).want(200)
		calls := ce.pub.commands("tool_call")
		if (len(calls) == 0) != c.held || (len(calls) > 0 && calls[0]["user_id"] != nil) {
			t.Fatalf("user %d: the node got %v", c.who, calls)
		}
	}
}
