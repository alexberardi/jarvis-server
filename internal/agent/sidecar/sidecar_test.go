package sidecar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/builtins"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// The spike runs against a real Python with jarvis-command-sdk importable. CI installs it;
// elsewhere the test skips. JARVIS_SIDECAR_PYTHON picks the interpreter (default python3).
func python(t *testing.T) string {
	py := os.Getenv("JARVIS_SIDECAR_PYTHON")
	if py == "" {
		py = "python3"
	}
	if err := exec.Command(py, "-c", "import jarvis_command_sdk").Run(); err != nil {
		t.Skipf("%s cannot import jarvis_command_sdk: %v", py, err)
	}
	return py
}

func TestSidecarLoadsACommandAndAnswersACall(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	sc, err := Start(ctx, py, "testdata/commands", slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	tools := sc.Available(ctx)
	if len(tools) != 2 || tools[0].Name != "deferred" || tools[1].Name != "shout" || tools[1].Command["command_name"] != "shout" {
		t.Fatalf("tools = %+v", tools)
	}
	uid := int64(7)
	out, ok := sc.Call(ctx, "shout", map[string]any{"text": "hello"}, node.Request{UserID: &uid})
	// The SDK's success_response defaults wait_for_input to true.
	if sig := node.TakeSignals(out); !sig.WaitForInput || sig.ClearHistory || sig.OnResponseComplete != nil {
		t.Fatalf("shout signals = %+v", sig)
	}
	if !ok || out["success"] != true || out["message"] != "HELLO" || out["user_id"] != 7.0 || len(out) != 3 {
		t.Fatalf("call = %v, %v", out, ok)
	}
	// Tap-to-confirm buttons reach the server, which builds the app's confirm card from them.
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "confirm"}, node.Request{})
	node.TakeSignals(out)
	if acts, _ := out["actions"].([]any); len(acts) != 1 || acts[0].(map[string]any)["button_action"] != "shout_click" {
		t.Fatalf("actions = %v", out["actions"])
	}
	// A second call on the same warm process.
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "again"}, node.Request{})
	if out["message"] != "AGAIN" {
		t.Fatalf("second call = %v", out)
	}
	// The command's post_process_tool_call fixes the model's arguments before execute, as N:
	// does: a list where it takes a string.
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": []any{"hello", "there"}}, node.Request{})
	if out["message"] != "HELLO THERE" {
		t.Fatalf("post-processed call = %v", out)
	}
	// A tool call's JSON carries dates as ISO strings; the SDK takes a datetime/date param only
	// as a Python datetime/date, so the sidecar converts them, as the Python node did.
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "dinner", "at": "2027-01-01T15:00:00-05:00", "on": "2027-01-01"}, node.Request{})
	if out["success"] != true || out["at"] != "datetime 2027-01-01T15:00:00-05:00" || out["on"] != "date 2027-01-01" {
		t.Fatalf("dated call = %v", out)
	}
	// A "Z" instant is UTC; a value that isn't ISO is left for the SDK's check to name.
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "x", "at": "2027-01-01T20:00:00Z"}, node.Request{})
	if out["at"] != "datetime 2027-01-01T20:00:00+00:00" {
		t.Fatalf("utc call = %v", out)
	}
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "x", "on": "2027-01-01T15:00:00-05:00"}, node.Request{})
	if out["on"] != "date 2027-01-01" {
		t.Fatalf("date from a datetime = %v", out)
	}
	out, _ = sc.Call(ctx, "shout", map[string]any{"text": "x", "at": "tomorrow"}, node.Request{})
	if out["success"] != false || !strings.Contains(fmt.Sprint(out["error"]), "datetime") {
		t.Fatalf("non-ISO call = %v", out)
	}
	// A bad call is an output, and the process survives it.
	out, _ = sc.Call(ctx, "shout", map[string]any{}, node.Request{})
	if out["success"] != false {
		t.Fatalf("missing arg = %v", out)
	}
	if _, ok := sc.Call(ctx, "nope", nil, node.Request{}); ok {
		t.Fatal("unknown tool claimed")
	}
}

func TestSidecarSignalsAndDeferredStep(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	sc, err := Start(ctx, py, "testdata/commands", slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	marker := filepath.Join(t.TempDir(), "played")
	out, ok := sc.Call(ctx, "deferred", map[string]any{"marker": marker}, node.Request{})
	if !ok || out["success"] != true || out["message"] != "Playing now." {
		t.Fatalf("call = %v, %v", out, ok)
	}
	sig := node.TakeSignals(out)
	if sig.WaitForInput || !sig.ClearHistory || sig.OnResponseComplete == nil {
		t.Fatalf("signals = %+v", sig)
	}
	if _, has := out[node.SignalsKey]; has {
		t.Fatal("TakeSignals left the signals in the output")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the deferred step ran before it was asked to")
	}
	if err := sig.OnResponseComplete(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "played" {
		t.Fatalf("deferred step: %q, %v", b, err)
	}
	// One run per call.
	if err := sig.OnResponseComplete(); err == nil {
		t.Fatal("a deferred step ran twice")
	}
}

// Music packages report success after resolving a track and start playback only when the
// host completes their response. A routine must preserve that round trip to Python.
func TestRoutineRunsDeferredPythonCommand(t *testing.T) {
	ctx := context.Background()
	sc, err := Start(ctx, python(t), "testdata/commands", slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	marker := filepath.Join(t.TempDir(), "played")
	routine := &builtins.Routine{Tools: sc, CC: func() *node.CC { return nil }}
	out, _ := routine.Call(ctx, "routine", map[string]any{
		"routine_name": "radio_time",
		"routine_definition": map[string]any{"steps": []any{
			map[string]any{"command": "deferred", "args": map[string]any{"marker": marker}},
		}},
	}, node.Request{})
	if out["success"] != true || out["passed"] != 1 {
		t.Fatalf("routine = %v", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("playback wasn't deferred: %v", err)
	}
	sig := node.TakeSignals(out)
	if sig.OnResponseComplete == nil {
		t.Fatal("routine discarded the Python playback callback")
	}
	if err := sig.OnResponseComplete(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "played" {
		t.Fatalf("deferred Python playback: %q, %v", b, err)
	}
}

// A package reads the settings the household set from the mobile app through JarvisStorage, as
// on a Pi: the integration secret for everyone, a user secret for the requesting user, and its
// command data, all from the agent's store (DESIGN §16).
func TestSidecarStorageReachesTheAgentsSettings(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	seven, eight := int64(7), int64(8)
	_ = st.SetSecret("TEST_API_KEY", "abc123", "integration", "", nil)
	_ = st.SetSecret("NICKNAME", "Ace", "user", "", &seven)
	sc, err := Start(ctx, py, "testdata/storage", slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	cmds := sc.Commands()
	if len(cmds) != 1 || cmds[0].Name != "secretive" || len(cmds[0].Secrets) != 2 {
		t.Fatalf("commands = %+v", cmds)
	}
	if s := cmds[0].Secrets[0]; s.ShowWhen != nil {
		t.Fatalf("show_when on a secret that declares none: %+v", s)
	}
	if s := cmds[0].Secrets[1]; s.Key != "NICKNAME" || s.Scope != "user" || s.IsSensitive || s.FriendlyName != "Nickname" ||
		!slices.Equal(s.ShowWhen["TEST_API_KEY"], []string{"abc123"}) {
		t.Fatalf("secret spec = %+v", s)
	}
	out, ok := sc.Call(ctx, "secretive", map[string]any{"note": "hello"}, node.Request{UserID: &seven})
	node.TakeSignals(out)
	if !ok || out["api_key"] != "abc123" || out["nickname"] != "Ace" || out["last"] != "hello" {
		t.Fatalf("user 7: %v", out)
	}
	if d, _ := st.Data("secretive", "last", time.Now()); d.Value("note") != "hello" {
		t.Fatalf("command data = %v", d)
	}
	// Another user has no nickname; the user is reset after each call.
	out, _ = sc.Call(ctx, "secretive", nil, node.Request{UserID: &eight})
	if out["api_key"] != "abc123" || out["nickname"] != nil {
		t.Fatalf("user 8: %v", out)
	}
	out, _ = sc.Call(ctx, "secretive", nil, node.Request{})
	if out["nickname"] != nil {
		t.Fatalf("no user: %v", out)
	}
}

// A command whose run takes its settings as secrets= (OpenWeather) gets them from the agent's
// store, user-scoped ones as the caller, as the Pi's _build_secrets does; a missing required
// one is execute's error, not a TypeError from run.
func TestSidecarPassesSecretsToRun(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	seven := int64(7)
	_ = st.SetSecret("NICKNAME", "Ace", "user", "", &seven)
	sc, err := Start(ctx, py, "testdata/runsecrets", slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	out, _ := sc.Call(ctx, "keyed", nil, node.Request{UserID: &seven})
	if out["success"] != false || !strings.Contains(fmt.Sprint(out["error"]), "KEYED_API_KEY") {
		t.Fatalf("missing key: %v", out)
	}
	_ = st.SetSecret("KEYED_API_KEY", "abc123", "integration", "", nil)
	out, ok := sc.Call(ctx, "keyed", nil, node.Request{UserID: &seven})
	if !ok || out["success"] != true || out["api_key"] != "abc123" || out["nickname"] != "Ace" {
		t.Fatalf("user 7: %v", out)
	}
	out, _ = sc.Call(ctx, "keyed", nil, node.Request{})
	if out["api_key"] != "abc123" || out["nickname"] != nil {
		t.Fatalf("no user: %v", out)
	}
}

// A command's fields can follow a user-scoped setting (email's IMAP fields once that user's
// provider isn't gmail): describe reads them with no user, so only the defaults; UserSecrets
// reads them as the user asking, and leaves no user set behind.
func TestSidecarUserSecretsFollowTheUsersSettings(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	seven, eight := int64(7), int64(8)
	_ = st.SetSecret("MAIL_PROVIDER", "proton", "user", "", &seven)
	sc, err := Start(ctx, py, "testdata/usersecrets", slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	keys := func(specs []nodesettings.SecretSpec) []string {
		var out []string
		for _, s := range specs {
			out = append(out, s.Key)
		}
		return out
	}
	if cmds := sc.Commands(); len(cmds) != 1 || !slices.Equal(keys(cmds[0].Secrets), []string{"MAIL_PROVIDER"}) {
		t.Fatalf("describe (no user) = %+v", cmds)
	}
	per, err := sc.UserSecrets(ctx, seven)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(per["mailbox"]); !slices.Equal(got, []string{"MAIL_PROVIDER", "MAIL_IMAP_HOST"}) {
		t.Fatalf("user 7 (proton) = %v", got)
	}
	if s := per["mailbox"][0]; s.Scope != "user" || !slices.Equal(s.EnumValues, []string{"gmail", "proton"}) {
		t.Errorf("spec = %+v", s)
	}
	per, _ = sc.UserSecrets(ctx, eight)
	if got := keys(per["mailbox"]); !slices.Equal(got, []string{"MAIL_PROVIDER"}) {
		t.Fatalf("user 8 (unset) = %v", got)
	}
}

// UserAuth is each command's own OAuth sign-in for the phone's "Authenticate with" button: declared
// once its client ID is set, never with the client secret, and never a shared sign-in (Google),
// which the phone signs in to under Accounts.
func TestSidecarUserAuthLeavesOutSecretsAndSharedSignIns(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := Start(ctx, py, "testdata/userauth", slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	seven := int64(7)
	auth, err := sc.UserAuth(ctx, seven)
	if err != nil {
		t.Fatal(err)
	}
	if len(auth) != 0 {
		t.Fatalf("no client ID yet, and no shared sign-in either: %s", auth)
	}
	_ = st.SetSecret("JUKEBOX_CLIENT_ID", "jb-client", "integration", "", nil)
	if auth, err = sc.UserAuth(ctx, seven); err != nil {
		t.Fatal(err)
	}
	if _, ok := auth["gcal"]; ok || len(auth) != 1 {
		t.Fatalf("auth = %s", auth)
	}
	var jb map[string]any
	if err := json.Unmarshal(auth["jukebox"], &jb); err != nil {
		t.Fatal(err)
	}
	if jb["provider"] != "jukebox" || jb["client_id"] != "jb-client" || strings.Contains(string(auth["jukebox"]), "s3cret") {
		t.Fatalf("jukebox = %s", auth["jukebox"])
	}
	if _, ok := jb["client_secret"]; ok {
		t.Fatalf("the client secret left the node: %s", auth["jukebox"])
	}
}

// describe carries each command's data-browser settings (a command whose settings fail stays
// out), and get_all hands a command each record's key and expiry, as the Pi's repository does.
func TestSidecarDataBrowserSettingsAndGetAll(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	var rec nodesettings.Object
	_ = json.Unmarshal([]byte(`{"zeta":"z","alpha":"a"}`), &rec)
	_ = st.SaveData("journal", "j1", rec, &exp)
	_ = st.SaveData("journal", "j0", rec, nil)
	sc, err := Start(ctx, py, "testdata/browser", slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	got := map[string]nodesettings.DataCommand{}
	for _, c := range sc.DataCommands() {
		got[c.Name] = c
	}
	if a := got["alarm"]; len(got) != 5 || a.Mode != "readonly" || a.StorageName != "alarm_store" || a.SupportsCreate ||
		string(a.Fields) != `[{"name": "at", "type": "datetime"}]` || got["vault"].Mode != "disabled" || !got["notes"].SupportsCreate {
		t.Fatalf("data commands = %+v", got)
	}
	out, _ := sc.Call(ctx, "journal", nil, node.Request{})
	b, _ := json.Marshal(out["rows"])
	if string(b) != `[["j1","2099-01-02T03:04:05+00:00",["zeta","alpha","_data_key","_expires_at"]],["j0",null,["zeta","alpha","_data_key","_expires_at"]]]` {
		t.Fatalf("get_all = %s", b)
	}
	// The store's copy is untouched by what get_all added.
	if d, _ := st.Data("journal", "j1", time.Now()); d.Len() != 2 {
		t.Fatalf("stored record = %v", d.Keys())
	}
}

// takeoverHost records the takeover hook's calls.
type takeoverHost struct{ calls []string }

func (h *takeoverHost) Answer(context.Context, string, json.RawMessage) (any, error) { return nil, nil }
func (h *takeoverHost) BeforeCall(_ context.Context, command, declared string, args map[string]any) {
	h.calls = append(h.calls, command+"|"+declared+"|"+fmt.Sprint(args["action"]))
}

// N:utils/command_execution_service.py _maybe_take_over_music: the hook sees each call before
// it runs, with the command's declared player.
func TestSidecarTakeoverHook(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	h := &takeoverHost{}
	sc, err := StartWith(ctx, py, "testdata/commands", slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Host: h})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	marker := filepath.Join(t.TempDir(), "played")
	if out, _ := sc.Call(ctx, "deferred", map[string]any{"marker": marker, "action": "play"}, node.Request{}); out["success"] != true {
		t.Fatalf("call = %v", out)
	}
	sc.Call(ctx, "shout", map[string]any{"text": "hi"}, node.Request{})
	sc.Call(ctx, "nope", nil, node.Request{})
	if want := []string{"deferred|mpv|play", "shout||<nil>"}; !slices.Equal(h.calls, want) {
		t.Fatalf("hook calls %q, want %q", h.calls, want)
	}
}

// What a command shares with call plans, for the user: its own call_context_description,
// else its first operation's description.
func TestContextDescription(t *testing.T) {
	ops := []json.RawMessage{json.RawMessage(`{"name":"availability","description":"Free/busy windows"}`)}
	if got := contextDescription("  Your free and busy times  ", ops); got != "Your free and busy times" {
		t.Fatalf("own: %q", got)
	}
	if got := contextDescription("", ops); got != "Free/busy windows" {
		t.Fatalf("fallback: %q", got)
	}
	if got := contextDescription("", nil); got != "" {
		t.Fatalf("none: %q", got)
	}
}
