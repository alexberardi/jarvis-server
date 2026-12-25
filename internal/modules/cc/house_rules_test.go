package cc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"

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
	lim, reading, err := parseHouseRuleAnswer(`{"tools": ["control_device", "made_up"], "actions": ["set_temperature", "explode"], "device": "", "reading": "can't change the thermostat.", "why_not": ""}`, cat)
	if err != nil || lim == nil || len(lim.Tools) != 1 || len(lim.Actions) != 1 || reading != "can't change the thermostat" {
		t.Fatalf("enforceable: %+v %q %v", lim, reading, err)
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
