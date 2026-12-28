package cc

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

func TestHouseholdSettingsAllowlistDeclared(t *testing.T) {
	// Inbound setup, the Pantry stores (several pantries, slice 3) and the door screener's mode are editable by superusers
	// in the admin, but remain outside the mobile household-admin API. No other definition may
	// opt into this scope.
	adminOnly := map[string]bool{
		settingPantryStores:               true,
		phone.SettingInboundEnabled:       true,
		phone.SettingInboundAnswerDelay:   true,
		phone.SettingInboundMaxSeconds:    true,
		phone.SettingInboundCallsPerDay:   true,
		phone.SettingInboundMaxConcurrent: true,
		phone.SettingInboundTransfers:     true,
		settingDoorMode:                   true, // door screener D29, D30: beta, set per household in the admin
		settingAttention:                  true, // simple setup 4d: Your home → Notifications, set per household in the admin
		settingRecordingsDir:              true, // item 234: a path on the server, so superusers only
	}
	defs := map[string]settings.Type{}
	for _, d := range Definitions() {
		defs[d.Key] = d.Type
		if _, mobileAllowed := householdSettingType(d.Key); d.Household != (mobileAllowed || adminOnly[d.Key]) {
			t.Errorf("%s: Household=%v, mobile=%v, admin-only=%v", d.Key, d.Household, mobileAllowed, adminOnly[d.Key])
		}
	}
	for key := range adminOnly {
		if _, ok := defs[key]; !ok {
			t.Errorf("missing admin-only definition %s", key)
		}
		if _, allowed := householdSettingType(key); allowed {
			t.Errorf("admin-only definition %s is mobile-controllable", key)
		}
	}
	if len(householdControllable) != 38 { // + the five accounts.* sign-in app keys (item 190)
		t.Fatal(len(householdControllable))
	}
	for _, s := range householdControllable {
		ty, ok := defs[s.key]
		if !ok || string(ty) != s.typ {
			t.Fatalf("%s: declared %v as %q, allowlisted as %s", s.key, ok, ty, s.typ)
		}
	}
}

func TestInboundSettingsStayOutsideMobileHouseholdAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	ctx := context.Background()
	values := map[string]any{
		phone.SettingInboundEnabled:       true,
		phone.SettingInboundAnswerDelay:   int64(10),
		phone.SettingInboundMaxSeconds:    int64(90),
		phone.SettingInboundCallsPerDay:   int64(5),
		phone.SettingInboundMaxConcurrent: int64(2),
		phone.SettingInboundTransfers:     []any{},
	}
	for key, value := range values {
		e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, map[string]any{"value": value}, bearer(admin)).
			detail(404, "Setting is not household-controllable: "+key)
		if _, found, err := e.m.Settings().GetExact(ctx, key, settings.Scope{HouseholdID: "hh1"}); err != nil || found {
			t.Fatalf("mobile write created %s: found=%v err=%v", key, found, err)
		}
		// Even a value saved by the superuser admin does not enter the mobile response.
		if err := e.m.Settings().Set(ctx, key, value, settings.Scope{HouseholdID: "hh1"}); err != nil {
			t.Fatal(err)
		}
	}
	got := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(admin)).want(200).json()["settings"].(map[string]any)
	if len(got) != 39 { // 38 controllable + the read-only pantry.stores
		t.Fatalf("mobile settings shape changed: %v", got)
	}
	for key := range values {
		if _, exists := got[key]; exists {
			t.Errorf("admin-only setting %s leaked into mobile settings", key)
		}
	}
}

func TestHouseholdSettingsGet(t *testing.T) {
	e := newEnv(t)
	member := e.auth.addUser(5, "hh1", authn.RoleMember)
	outsider := e.auth.addUser(6, "hh2", authn.RoleOwner)
	r := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200)
	want := `{"household_id":"hh1","settings":{"web_search.enabled":false,"web_scraping.allow_external":false,` +
		`"proposals.enabled":false,"phone_calls.enabled":false,"phone_calls.plan_ttl_minutes":20,` +
		`"phone_calls.audio_retention_days":30,"phone_calls.max_call_seconds":600,"phone_calls.calls_per_day":10,` +
		`"phone_calls.monthly_minutes_cap":60,"phone_calls.max_concurrent_calls":1,"household.location":"",` +
		`"persona.household_prompt":` + jsonStr(prompts.DefaultPersona) + `,"memory.enabled":true,"memory.extraction_enabled":true,` +
		`"household.timezone":"","phone.twilio_account_sid":null,"phone.twilio_auth_token":null,"phone.twilio_from_number":null,"pantry.enabled":false,"pantry.default_bundle":"","watches.enabled":false,"goals.enabled":false,"browser.enabled":false,"errands.autonomous_enabled":false,"errands.standing_tasks":true,"autonomy.instructions":"","computer.recording_retention_days":30,` +
		`"cameras.retention_days":30,"cameras.turn_url":null,"cameras.turn_username":null,"cameras.turn_credential":null,"cameras.turn_secret":null,"finetune.runpod_token":null,` +
		`"accounts.google.client_id":null,"accounts.google.client_secret":null,"accounts.microsoft.client_id":null,"accounts.microsoft.client_secret":null,"accounts.spotify.client_id":null,` +
		`"pantry.stores":[{"id":"` + defaultPantryStoreID + `","url":"` + defaultPantryBaseURL + `","name":"` + defaultPantryStoreName + `"}]}}`
	if got := string(bytes.TrimSpace(r.body)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(outsider)).detail(403, "User is not a member of this household")
	e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, nil).want(401)

	// An uncoercible stored value reads as null; another household's value doesn't leak.
	ctx := context.Background()
	_, _ = e.d.Write.Exec(`INSERT INTO cc_settings (key, value, value_type, household_id) VALUES ('phone_calls.calls_per_day', 'lots', 'string', 'hh1')`)
	_ = e.m.Settings().Set(ctx, settingWebSearch, true, settings.Scope{HouseholdID: "hh2"})
	s := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200).json()["settings"].(map[string]any)
	if s["phone_calls.calls_per_day"] != nil || s["web_search.enabled"] != false {
		t.Fatal(s)
	}
}

// The user's report (2026-10-09): pantry.enabled turned on in the app is a household-scope
// row, which the settings service lists as that household's own value (what the admin shows).
func TestHouseholdSettingWriteIsAHouseholdValue(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	e.do("PUT", "/api/v0/mobile/household/hh1/settings/pantry.enabled", map[string]any{"value": true}, bearer(admin)).want(200)
	ctx := context.Background()
	got, err := e.m.Settings().HouseholdValues(ctx, settingPantryEnabled)
	if err != nil || len(got) != 1 || got[0].HouseholdID != "hh1" || got[0].Value != true {
		t.Fatalf("household values: %+v %v", got, err)
	}
	if v, _ := e.m.Settings().Get(ctx, settingPantryEnabled, settings.Scope{}); v.Value != false {
		t.Fatalf("the install-wide default changed: %v", v.Value)
	}
}

func TestHouseholdSettingsPut(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(6, "hh1", authn.RoleMember)
	put := func(tok, key string, body any) *resp {
		return e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, body, bearer(tok))
	}
	// Allowlist before role: a non-admin probing an unlisted key gets 404, not 403.
	put(member, "llm.prompt_provider", map[string]any{"value": "x"}).detail(404, "Setting is not household-controllable: llm.prompt_provider")
	put(member, "web_search.enabled", map[string]any{"value": true}).detail(403, "User has member role, requires admin or higher")
	put(member, "errands.autonomous_enabled", map[string]any{"value": true}).detail(403, "User has member role, requires admin or higher")
	put(member, "computer.recording_retention_days", map[string]any{"value": 1}).detail(403, "User has member role, requires admin or higher")
	put(admin, "web_search.enabled", map[string]any{}).want(400)

	cases := []struct {
		key, body, want string
		status          int
	}{
		{"web_search.enabled", `{"value": "YES"}`, `{"success":true,"key":"web_search.enabled","value":true}`, 200},
		{"web_search.enabled", `{"value": "nope"}`, `{"success":true,"key":"web_search.enabled","value":false}`, 200},
		{"memory.extraction_enabled", `{"value": 0}`, `{"success":true,"key":"memory.extraction_enabled","value":false}`, 200},
		{"phone_calls.calls_per_day", `{"value": " 7 "}`, `{"success":true,"key":"phone_calls.calls_per_day","value":7}`, 200},
		{"phone_calls.calls_per_day", `{"value": 5.0}`, `{"success":true,"key":"phone_calls.calls_per_day","value":5}`, 200},
		{"phone_calls.calls_per_day", `{"value": true}`, `{"detail":"Invalid value for phone_calls.calls_per_day: expected an integer, got boolean True"}`, 400},
		{"phone_calls.calls_per_day", `{"value": 2.5}`, `{"detail":"Invalid value for phone_calls.calls_per_day: expected an integer, got 2.5"}`, 400},
		{"phone_calls.calls_per_day", `{"value": "abc"}`, `{"detail":"Invalid value for phone_calls.calls_per_day: invalid literal for int() with base 10: 'abc'"}`, 400},
		{"phone_calls.calls_per_day", `{"value": [1]}`, `{"detail":"Invalid value for phone_calls.calls_per_day: expected an integer, got list"}`, 400},
		{"household.location", `{"value": "Springfield, IL"}`, `{"success":true,"key":"household.location","value":"Springfield, IL"}`, 200},
		{"persona.household_prompt", `{"value": "` + strings.Repeat("é", 2001) + `"}`, `{"detail":"Persona is too long (2001 chars); max is 2000."}`, 400},
		{"errands.autonomous_enabled", `{"value": true}`, `{"success":true,"key":"errands.autonomous_enabled","value":true}`, 200},
		// The Recordings page's retention (plan P3 piece 27), bounded by its declared validator.
		{"computer.recording_retention_days", `{"value": 0}`, `{"detail":"Invalid value for computer.recording_retention_days: must be 1 to 3650 days"}`, 400},
		{"computer.recording_retention_days", `{"value": 14}`, `{"success":true,"key":"computer.recording_retention_days","value":14}`, 200},
	}
	for _, c := range cases {
		r := put(admin, c.key, c.body)
		if r.status != c.status || string(bytes.TrimSpace(r.body)) != c.want {
			t.Fatalf("%s %s: %d %s", c.key, c.body, r.status, r.body)
		}
	}
	ctx := context.Background()
	sc := settings.Scope{HouseholdID: "hh1"}
	if v := e.m.Settings().Int(ctx, "phone_calls.calls_per_day", sc); v != 5 {
		t.Fatal(v)
	}
	if v := e.m.recordingRetention(ctx, "hh1"); v != 14 {
		t.Fatal("retention", v)
	}
	if v := e.m.Settings().String(ctx, settingHouseholdLocation, sc); v != "Springfield, IL" {
		t.Fatal(v)
	}
	if e.m.Settings().Bool(ctx, settingExtractionEnabled, sc) {
		t.Fatal("extraction should be off")
	}
	// Writes are household-scoped: another household and the system row are untouched.
	if e.m.Settings().Bool(ctx, settingExtractionEnabled, settings.Scope{HouseholdID: "hh2"}) != true {
		t.Fatal("leaked to hh2")
	}
	// The GET reflects the writes.
	s := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200).json()["settings"].(map[string]any)
	if s["phone_calls.calls_per_day"] != float64(5) || s["memory.extraction_enabled"] != false || s["web_search.enabled"] != false ||
		s["errands.autonomous_enabled"] != true {
		t.Fatal(s)
	}
	// An owner of another household can't write here.
	other := e.auth.addUser(7, "hh2", authn.RoleOwner)
	put(other, "web_search.enabled", map[string]any{"value": true}).detail(403, "User is not a member of this household")
}

func TestPersonaPresets(t *testing.T) {
	e := newEnv(t)
	member := e.auth.addUser(5, "hh1", authn.RoleMember)
	r := e.do("GET", "/api/v0/mobile/household/hh1/persona/presets", nil, bearer(member)).want(200).json()
	ps := r["presets"].([]any)
	first := ps[0].(map[string]any)
	if len(ps) != len(prompts.PersonaPresets) || first["id"] != "warm_folksy" || first["label"] != "Warm & folksy" ||
		first["text"] != prompts.DefaultPersona || r["default_preset_id"] != "warm_folksy" ||
		r["default_text"] != prompts.DefaultPersona || r["max_chars"] != float64(2000) {
		t.Fatal(r)
	}
	e.do("GET", "/api/v0/mobile/household/hh1/persona/presets", nil, bearer(e.auth.addUser(6, "hh2", authn.RoleMember))).want(403)
}

func jsonStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Item 190: a household admin sets up the home's own Google app from Accounts → Set up; a member
// can't; the secret never reads back; the sign-in is then ready.
func TestHouseholdAdminSetsUpAccountSignIn(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(6, "hh1", authn.RoleMember)
	put := func(tok, key, v string) *resp {
		return e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, map[string]any{"value": v}, bearer(tok))
	}
	ready := func() any {
		return e.do("GET", "/api/v0/mobile/household/hh1/accounts", nil, bearer(member)).want(200).json()["accounts"].([]any)[0].(map[string]any)["ready"]
	}
	if ready() != false {
		t.Fatal("google ready before setup")
	}
	put(member, "accounts.google.client_id", "x").detail(403, "User has member role, requires admin or higher")
	put(admin, "accounts.spotify.client_secret", "x").want(404) // Spotify is public: no secret
	put(admin, "accounts.google.client_id", " fake-id ").want(200)
	put(admin, "accounts.google.client_secret", "fake-secret").want(200)
	s := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200).json()["settings"].(map[string]any)
	if s["accounts.google.client_id"] != "fake-id" || s["accounts.google.client_secret"] != "********" || s["accounts.microsoft.client_id"] != nil {
		t.Fatal(s)
	}
	if ready() != true {
		t.Fatal("google not ready after setup")
	}
	if id, secret := e.m.accountClient(context.Background(), "hh2", "google"); id != "" || secret != "" {
		t.Fatal("leaked to hh2", id)
	}
}
