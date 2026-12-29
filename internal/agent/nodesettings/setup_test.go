package nodesettings

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type fakeSetup struct {
	check  CheckResult
	checks int
	uid    int64
}

func (f *fakeSetup) PackageSetup(_ context.Context, pkg string, uid *int64, draft map[string]string, _ bool) (PackageSetup, error) {
	f.uid = *uid
	d := PackageSetup{SignIns: []string{"google"}, Fields: []SetupField{
		{SecretSpec: SecretSpec{Key: "CAL_TYPE", Scope: "user", EnumValues: []string{"icloud", "google"}}}}}
	if draft["CAL_TYPE"] == "icloud" {
		d.Fields = append(d.Fields, SetupField{SecretSpec: SecretSpec{Key: "CAL_PASSWORD", Scope: "user", IsSensitive: true}})
	}
	return d, nil
}

func (f *fakeSetup) PackageCheck(context.Context, string, *int64) (CheckResult, error) {
	f.checks++
	return f.check, nil
}

type pendingAPI struct{ items []map[string]any }

func (a *pendingAPI) Do(_ context.Context, method, path string, _, out any) error {
	if method == http.MethodGet && strings.HasSuffix(path, "/config/pending") {
		b, _ := json.Marshal(a.items)
		return json.Unmarshal(b, out)
	}
	if strings.HasSuffix(path, "/ack") {
		a.items = nil
	}
	return nil
}

func TestSetupDescribesAndChecks(t *testing.T) {
	k, base, seal := sealedFixture(t)
	st, err := OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	src := &fakeSetup{check: CheckResult{State: CheckReady}}
	api := &pendingAPI{}
	h := &Handler{NodeID: "n1", API: api, Store: st, NodeKey: k, Log: slog.New(slog.DiscardHandler)}
	h.PackageFields = func(ctx context.Context, pkg string, uid *int64, draft map[string]string) ([]SecretSpec, error) {
		d, err := src.PackageSetup(ctx, pkg, uid, draft, true)
		var out []SecretSpec
		for _, f := range d.Fields {
			out = append(out, f.SecretSpec)
		}
		return out, err
	}
	s := &Setup{Handler: h, Source: src, Log: h.Log, Manifest: func(pkg string) (string, []SignIn, bool) {
		return "Calendar", []SignIn{{Provider: "google", Setting: &SignInSetting{Key: "CAL_TYPE", Value: "google"}}}, pkg == "cal"
	}}
	ask := func(op string, body map[string]any) map[string]any {
		t.Helper()
		body["correlation_id"], body["user_id"] = "c1", 7
		b, _ := json.Marshal(body)
		topic, resp := s.Handle(context.Background(), "jarvis/nodes/n1/setup/"+op, b)
		if topic != "jarvis/nodes/n1/setup/"+op+"/response/c1" {
			t.Fatalf("topic = %q", topic)
		}
		var m map[string]any
		if err := json.Unmarshal(resp, &m); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(resp), "hunter2") {
			t.Fatalf("a password in an answer: %s", resp)
		}
		return m
	}
	push := func(rid string, vals map[string]string) {
		p := base
		seven := int64(7)
		p.Package, p.RequestID, p.UserID, p.Values = "cal", rid, &seven, map[string]*string{}
		for key, v := range vals {
			p.Values[key] = &v
		}
		env, ct := seal(p)
		api.items = []map[string]any{{"id": "p1", "config_type": SealedConfigType, "ciphertext": ct, "sealed": env}}
	}

	if r := ask("describe", map[string]any{"package": "nope"}); r["code"] != "not_installed" {
		t.Fatal(r)
	}
	if r := ask("check", map[string]any{"package": "cal", "request_id": "r0"}); r["state"] != CheckWaiting || src.checks != 0 {
		t.Fatalf("a write that never came: %v", r)
	}
	// One write picks the type and fills in the password only that type has.
	push("r1", map[string]string{"CAL_TYPE": "icloud", "CAL_PASSWORD": "hunter2"})
	if r := ask("check", map[string]any{"package": "cal", "request_id": "r1"}); r["state"] != CheckReady || src.checks != 1 {
		t.Fatalf("check: %v", r)
	}
	r := ask("describe", map[string]any{"package": "cal", "draft": map[string]string{"CAL_TYPE": "icloud"}})
	fields := r["fields"].([]any)
	typ, pw := fields[0].(map[string]any), fields[1].(map[string]any)
	if r["title"] != "Calendar" || len(r["sign_ins"].([]any)) != 1 || typ["value"] != "icloud" || pw["is_set"] != true || pw["value"] != nil || src.uid != 7 {
		t.Fatalf("describe: %v", r)
	}
	push("r2", map[string]string{"CAL_TYPE": "nonsense"})
	if r := ask("check", map[string]any{"package": "cal", "request_id": "r2"}); r["state"] != CheckRefused ||
		r["message"] != "choose one of the listed values for CAL_TYPE" || src.checks != 1 {
		t.Fatalf("a refused write: %v", r)
	}
}
