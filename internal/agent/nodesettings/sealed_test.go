package nodesettings

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hpkeGolden is testdata/hpke_golden.json: a sealed write the web (web/admin) and the phone
// (jarvis-node-mobile) must open to the same plaintext, and whose plaintext they must produce.
type hpkeGolden struct {
	Suite struct {
		KEM  uint16 `json:"kem_id"`
		KDF  uint16 `json:"kdf_id"`
		AEAD uint16 `json:"aead_id"`
	} `json:"suite"`
	Info       string         `json:"info"`
	AAD        string         `json:"aad"`
	PrivateKey string         `json:"recipient_private_key"`
	PublicKey  string         `json:"recipient_public_key"`
	Enc        string         `json:"enc"`
	Ciphertext string         `json:"ciphertext"`
	Plaintext  string         `json:"plaintext"`
	Envelope   SealedEnvelope `json:"envelope"`
	Now        int64          `json:"now"`
}

const hpkeGoldenFile = "testdata/hpke_golden.json"

func loadHPKEGolden(t *testing.T) (hpkeGolden, *ecdh.PrivateKey) {
	t.Helper()
	b, err := os.ReadFile(hpkeGoldenFile)
	if err != nil {
		t.Fatal(err)
	}
	var g hpkeGolden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(g.PrivateKey)
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return g, k
}

// TestWriteHPKEGolden writes the vector (JARVIS_WRITE_HPKE_GOLDEN=1); a new one is a wire change.
func TestWriteHPKEGolden(t *testing.T) {
	if os.Getenv("JARVIS_WRITE_HPKE_GOLDEN") == "" {
		t.Skip("set JARVIS_WRITE_HPKE_GOLDEN=1 to write " + hpkeGoldenFile)
	}
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	k, _ := ecdh.X25519().NewPrivateKey(raw)
	key, units := "s3cr3t-ключ", "metric"
	seven := int64(7)
	p := SealedPlain{NodeID: "node-golden", Package: "weather", UserID: &seven, RequestID: "4a5b7c1e-0d6f-4e43-9b1a-2f6c1d9e8a70",
		SealedAt: 1798416000, Values: map[string]*string{"WEATHER_API_KEY": &key, "UNITS": &units, "OLD_TOKEN": nil}}
	enc, ct, err := SealSecrets(k.PublicKey(), p)
	if err != nil {
		t.Fatal(err)
	}
	pt, _ := json.Marshal(p)
	var g hpkeGolden
	g.Suite.KEM, g.Suite.KDF, g.Suite.AEAD = 0x0020, 0x0001, 0x0001
	g.Info, g.AAD = SealedInfo, p.NodeID
	g.PrivateKey = base64.StdEncoding.EncodeToString(raw)
	g.PublicKey = base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
	g.Enc, g.Ciphertext, g.Plaintext = enc, ct, string(pt)
	g.Envelope = SealedEnvelope{Package: p.Package, RequestID: p.RequestID, Keys: []string{"OLD_TOKEN", "UNITS", "WEATHER_API_KEY"}, Enc: enc, UserID: &seven}
	g.Now = p.SealedAt + 60
	b, _ := json.MarshalIndent(g, "", "  ")
	if err := os.WriteFile(hpkeGoldenFile, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHPKEGoldenOpens(t *testing.T) {
	g, k := loadHPKEGolden(t)
	if g.Info != SealedInfo || g.Suite.KEM != 0x20 || g.Suite.KDF != 1 || g.Suite.AEAD != 1 {
		t.Fatalf("vector suite/info changed: %+v %q", g.Suite, g.Info)
	}
	if base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()) != g.PublicKey {
		t.Fatal("recipient_public_key isn't the private key's")
	}
	pt, err := OpenSealed(k, g.AAD, g.Enc, g.Ciphertext)
	if err != nil || string(pt) != g.Plaintext {
		t.Fatalf("open: %v %q", err, pt)
	}
	p, err := CheckSealed(k, g.AAD, g.Envelope, g.Ciphertext, time.Unix(g.Now, 0))
	if err != nil || p.Package != "weather" || *p.Values["WEATHER_API_KEY"] != "s3cr3t-ключ" || p.Values["OLD_TOKEN"] != nil {
		t.Fatalf("check: %v %+v", err, p)
	}
	if _, err := OpenSealed(k, "another-node", g.Enc, g.Ciphertext); err == nil {
		t.Error("opened with another node id as AAD")
	}
}

func sealedFixture(t *testing.T) (*ecdh.PrivateKey, SealedPlain, func(SealedPlain) (SealedEnvelope, string)) {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	v := "v"
	p := SealedPlain{NodeID: "n1", Package: "weather", RequestID: "r1", SealedAt: time.Now().Unix(),
		Values: map[string]*string{"WEATHER_API_KEY": &v}}
	seal := func(p SealedPlain) (SealedEnvelope, string) {
		enc, ct, err := SealSecrets(k.PublicKey(), p)
		if err != nil {
			t.Fatal(err)
		}
		uid := int64(7)
		keys := []string{}
		for key := range p.Values {
			keys = append(keys, key)
		}
		return SealedEnvelope{Package: p.Package, RequestID: p.RequestID, Keys: keys, Enc: enc, UserID: &uid, Admin: true}, ct
	}
	return k, p, seal
}

func TestCheckSealedRefuses(t *testing.T) {
	k, base, seal := sealedFixture(t)
	now := time.Now()
	eight := int64(8)
	// What the sender sealed (the plaintext) ...
	sealed := map[string]func(p *SealedPlain){
		"another node":    func(p *SealedPlain) { p.NodeID = "n2" },
		"another person":  func(p *SealedPlain) { p.UserID = &eight },
		"too old":         func(p *SealedPlain) { p.SealedAt = now.Add(-SealedMaxAge - time.Minute).Unix() },
		"from the future": func(p *SealedPlain) { p.SealedAt = now.Add(time.Hour).Unix() },
	}
	for name, mutate := range sealed {
		p := base
		mutate(&p)
		e, ct := seal(p)
		if _, err := CheckSealed(k, "n1", e, ct, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// ... and jarvisd's envelope saying something else.
	relayed := map[string]func(e *SealedEnvelope){
		"other package":       func(e *SealedEnvelope) { e.Package = "email" },
		"other request":       func(e *SealedEnvelope) { e.RequestID = "r2" },
		"other keys":          func(e *SealedEnvelope) { e.Keys = []string{"UNITS"} },
		"personal, no sender": func(e *SealedEnvelope) { e.UserID = nil },
	}
	seven := int64(7)
	personal := base
	personal.UserID = &seven
	for name, mutate := range relayed {
		e, ct := seal(personal)
		mutate(&e)
		if _, err := CheckSealed(k, "n1", e, ct, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	e, ct := seal(personal)
	if _, err := CheckSealed(k, "n1", e, ct, now); err != nil {
		t.Errorf("the untouched write was refused: %v", err)
	}
}

var sealedCmds = []Command{{Name: "get_weather", AssociatedService: "weather", Secrets: []SecretSpec{
	{Key: "WEATHER_API_KEY", Scope: "integration", IsSensitive: true},
	{Key: "UNITS", Scope: "integration", EnumValues: []string{"metric", "imperial"}},
	{Key: "CALENDAR_PASSWORD", Scope: "user", IsSensitive: true},
}}}

func TestConfigPushAppliesASealedWriteOnceAndReportsStatus(t *testing.T) {
	h, f, dir := newHandler(t, "n1")
	k, p, seal := sealedFixture(t)
	h.NodeKey, h.Commands = k, func(context.Context) []Command { return sealedCmds }
	seven := int64(7)
	key, units, pw := "abc", "metric", "hunter2"
	p.UserID = &seven
	p.Values = map[string]*string{"WEATHER_API_KEY": &key, "UNITS": &units, "CALENDAR_PASSWORD": &pw}
	e, ct := seal(p)
	push := map[string]any{"id": "s1", "config_type": SealedConfigType, "ciphertext": ct, "nonce": "", "tag": "", "sealed": e}
	f.pending = []map[string]any{push}
	h.Handle(context.Background(), TopicConfigPush, nil)
	if !f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Fatal("sealed write not acked")
	}
	st := h.Store
	if st.Secret("WEATHER_API_KEY", "integration", nil) != "abc" || st.Secret("UNITS", "integration", nil) != "metric" ||
		st.Secret("CALENDAR_PASSWORD", "user", &seven) != "hunter2" {
		t.Fatal("values not stored under their declared scope")
	}
	status := f.body("PUT /api/v0/nodes/n1/secrets/status")
	b, _ := json.Marshal(status)
	if strings.Contains(string(b), "abc") || strings.Contains(string(b), "hunter2") || !strings.Contains(string(b), `"value":"metric"`) ||
		!strings.Contains(string(b), `"users_set":[7]`) {
		t.Fatalf("status: %s", b)
	}
	// The same write again (a replay through the API) is refused, and so not acked.
	f.calls = nil
	h.Handle(context.Background(), TopicConfigPush, nil)
	if f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Error("a replayed write was applied")
	}
	// The replay guard survives a restart.
	st2, err := OpenStore(dir, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.ApplySealed(sealedCmds, p, time.Now()); err == nil {
		t.Error("replay accepted after a reopen")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, SettingsFile)); strings.Contains(string(b), ct) {
		t.Error("the ciphertext was kept")
	}
}

func TestApplySealedRefuses(t *testing.T) {
	st, err := OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	v, bad := "x", "kelvin"
	cases := map[string]SealedPlain{
		"undeclared key":        {Package: "weather", RequestID: "a", Values: map[string]*string{"OTHER": &v}},
		"another package's key": {Package: "email", RequestID: "b", Values: map[string]*string{"WEATHER_API_KEY": &v}},
		"per person, no person": {Package: "weather", RequestID: "c", Values: map[string]*string{"CALENDAR_PASSWORD": &v}},
		"not a listed choice":   {Package: "weather", RequestID: "d", Values: map[string]*string{"UNITS": &bad}},
	}
	for name, p := range cases {
		if err := st.ApplySealed(sealedCmds, p, time.Now()); err == nil {
			t.Errorf("%s: applied", name)
		}
	}
	// null clears.
	_ = st.SetSecret("WEATHER_API_KEY", "old", "integration", "", nil)
	if err := st.ApplySealed(sealedCmds, SealedPlain{Package: "weather", RequestID: "e", SealedAt: time.Now().Unix(),
		Values: map[string]*string{"WEATHER_API_KEY": nil}, Admin: true}, time.Now()); err != nil || st.Secret("WEATHER_API_KEY", "integration", nil) != "" {
		t.Errorf("null didn't clear: %v", err)
	}
}

func TestSealedWriteWaitsWithoutANodeKey(t *testing.T) {
	h, f, _ := newHandler(t, "n1")
	_, p, seal := sealedFixture(t)
	e, ct := seal(p)
	f.pending = []map[string]any{{"id": "s1", "config_type": SealedConfigType, "ciphertext": ct, "sealed": e}}
	h.Handle(context.Background(), TopicConfigPush, nil)
	if f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Error("acked without a key to open it")
	}
}

// A package's own sign-in (SETUP-PARITY A15, build item 4): the browser seals the code and its PKCE
// verifier to the node, which finishes the sign-in for the package as the person, once.
func TestConfigPushHandsASealedSignInToItsPackage(t *testing.T) {
	h, f, _ := newHandler(t, "n1")
	k, p, seal := sealedFixture(t)
	h.NodeKey = k
	type call struct {
		pkg, provider string
		values        map[string]string
		uid           int64
	}
	var got []call
	h.SignIn = func(_ context.Context, pkg, provider string, values map[string]string, uid int64) error {
		got = append(got, call{pkg, provider, values, uid})
		return nil
	}
	seven := int64(7)
	code, verifier := "at", "rt"
	p.Package, p.Provider, p.UserID = "spotify", "spotify", &seven
	p.Values = map[string]*string{"code": &code, "code_verifier": &verifier}
	e, ct := seal(p)
	f.pending = []map[string]any{{"id": "s1", "config_type": SealedConfigType, "ciphertext": ct, "nonce": "", "tag": "", "sealed": e}}
	h.Handle(context.Background(), TopicConfigPush, nil)
	if !f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Fatal("sign-in not acked")
	}
	if len(got) != 1 || got[0].pkg != "spotify" || got[0].provider != "spotify" || got[0].uid != 7 ||
		got[0].values["code"] != "at" || got[0].values["code_verifier"] != "rt" {
		t.Fatalf("sign-in calls = %+v", got)
	}
	if applied, _ := h.sealedOutcome("r1"); !applied {
		t.Error("the page's check doesn't see the sign-in applied")
	}
	if h.Store.Secret("code", "user", &seven) != "" {
		t.Error("the code was kept as a plain setting too")
	}
	// A replay never reaches the package again; it is acked, so it isn't pushed again.
	f.calls = nil
	h.Handle(context.Background(), TopicConfigPush, nil)
	if len(got) != 1 || !f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Error("a replayed sign-in was tried again, or left pending")
	}

	// No person, a cleared value, or a package that doesn't take it: refused, not acked.
	for name, mutate := range map[string]func(p *SealedPlain){
		"no person":     func(p *SealedPlain) { p.UserID = nil },
		"cleared value": func(p *SealedPlain) { p.Values = map[string]*string{"code": nil} },
	} {
		q := p
		q.RequestID = "r-" + name
		mutate(&q)
		e, ct := seal(q)
		f.pending = []map[string]any{{"id": "s2", "config_type": SealedConfigType, "ciphertext": ct, "sealed": e}}
		f.calls = nil
		h.Handle(context.Background(), TopicConfigPush, nil)
		if f.called("POST /api/v0/nodes/n1/config/s2/ack") {
			t.Errorf("%s: applied", name)
		}
	}
	h.SignIn = func(context.Context, string, string, map[string]string, int64) error {
		return errors.New("nothing in spotify signs in with spotify")
	}
	q := p
	q.RequestID = "r3"
	e, ct = seal(q)
	f.pending = []map[string]any{{"id": "s3", "config_type": SealedConfigType, "ciphertext": ct, "sealed": e}}
	h.Handle(context.Background(), TopicConfigPush, nil)
	if _, refused := h.sealedOutcome("r3"); !strings.Contains(refused, "signs in") {
		t.Errorf("refusal = %q", refused)
	}
}

// A one-time code is exchanged at most once: a refused sign-in pushed again (the ack lost, a restart)
// never reaches the provider again, and the page still learns why it was refused.
func TestASealedSignInIsTriedOnce(t *testing.T) {
	h, f, dir := newHandler(t, "n1")
	k, p, seal := sealedFixture(t)
	h.NodeKey = k
	tries := 0
	signIn := func(context.Context, string, string, map[string]string, int64) error {
		tries++
		return errors.New("invalid_grant: Invalid authorization code")
	}
	h.SignIn = signIn
	seven := int64(7)
	code, verifier := "c", "v"
	p.Package, p.Provider, p.UserID = "spotify", "spotify", &seven
	p.Values = map[string]*string{"code": &code, "code_verifier": &verifier}
	e, ct := seal(p)
	f.pending = []map[string]any{{"id": "s1", "config_type": SealedConfigType, "ciphertext": ct, "sealed": e}}
	h.Handle(context.Background(), TopicConfigPush, nil)
	if !f.called("POST /api/v0/nodes/n1/config/s1/ack") {
		t.Error("a refused sign-in was left pending, to be pushed again")
	}
	h.Handle(context.Background(), TopicConfigPush, nil) // jarvisd pushes it again (the ack was lost)
	st2, err := OpenStore(dir, "n1")                     // and after a restart
	if err != nil {
		t.Fatal(err)
	}
	f2 := &fakeCC{pending: f.pending}
	h2 := &Handler{NodeID: "n1", API: f2, Store: st2, Log: quiet(), NodeKey: k, SignIn: signIn}
	h2.Handle(context.Background(), TopicConfigPush, nil)
	if tries != 1 {
		t.Fatalf("the code was exchanged %d times", tries)
	}
	for _, x := range []*Handler{h, h2} {
		if applied, why := x.sealedOutcome("r1"); applied || !strings.Contains(why, "Invalid authorization code") {
			t.Errorf("outcome = %v %q", applied, why)
		}
	}
}

// Only a household admin (jarvisd says so in the envelope) changes a household-wide key; a member
// still sets their own. An envelope without the flag (an older jarvisd) counts as a member's.
func TestASealedHouseholdKeyNeedsAnAdmin(t *testing.T) {
	h, f, _ := newHandler(t, "n1")
	k, p, seal := sealedFixture(t)
	h.NodeKey, h.Commands = k, func(context.Context) []Command { return sealedCmds }
	seven := int64(7)
	key, pw := "member-key", "hunter2"
	p.UserID = &seven
	push := func(id, rid string, admin bool, vals map[string]*string) bool {
		q := p
		q.RequestID, q.Values = rid, vals
		e, ct := seal(q)
		e.Admin = admin
		f.pending = []map[string]any{{"id": id, "config_type": SealedConfigType, "ciphertext": ct, "sealed": e}}
		f.calls = nil
		h.Handle(context.Background(), TopicConfigPush, nil)
		return f.called("POST /api/v0/nodes/n1/config/" + id + "/ack")
	}
	if push("s1", "r1", false, map[string]*string{"WEATHER_API_KEY": &key}) || h.Store.Secret("WEATHER_API_KEY", "integration", nil) != "" {
		t.Error("a member changed a household key")
	}
	if _, why := h.sealedOutcome("r1"); !strings.Contains(why, "admin") {
		t.Errorf("the page isn't told why: %q", why)
	}
	if !push("s2", "r2", false, map[string]*string{"CALENDAR_PASSWORD": &pw}) || h.Store.Secret("CALENDAR_PASSWORD", "user", &seven) != "hunter2" {
		t.Error("a member's own key wasn't stored")
	}
	if !push("s3", "r3", true, map[string]*string{"WEATHER_API_KEY": &key}) || h.Store.Secret("WEATHER_API_KEY", "integration", nil) != "member-key" {
		t.Error("an admin's household key wasn't stored")
	}
}
