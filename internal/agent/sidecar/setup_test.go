package sidecar

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// An add-on's Secrets page: its fields follow the person's settings and the page's draft, and
// the check reads something real as that person.
func TestPackageSetupAndCheck(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := Start(ctx, py, packagesFile(t, "diary", "alpha"), slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	seven := int64(7)
	keys := func(d nodesettings.PackageSetup) (out []string) {
		for _, f := range d.Fields {
			out = append(out, f.Key)
		}
		return
	}

	d, err := sc.PackageSetup(ctx, "diary", &seven, nil, false)
	if err != nil || !slices.Equal(keys(d), []string{"DIARY_TYPE"}) || !slices.Equal(d.SignIns, []string{"google"}) ||
		d.Example != "what's in my diary" || !strings.Contains(string(d.SetupGuide), "app password") {
		t.Fatalf("saved settings: %+v, %v", d, err)
	}
	d, err = sc.PackageSetup(ctx, "diary", &seven, map[string]string{"DIARY_TYPE": "own"}, false)
	if err != nil || !slices.Equal(keys(d), []string{"DIARY_TYPE", "DIARY_PASSWORD", "DIARY_BOOK"}) || len(d.SignIns) != 0 {
		t.Fatalf("draft: %+v, %v", d, err)
	}
	if o := d.Fields[2].Options; len(o) != 2 || o[0] != (nodesettings.Option{Value: "Home", Label: "Home"}) || o[1].Label != "Work" {
		t.Fatalf("options = %v", o)
	}
	if d, _ = sc.PackageSetup(ctx, "diary", &seven, nil, false); len(d.Fields) != 1 {
		t.Fatal("the draft outlived its request")
	}
	if _, err := sc.PackageSetup(ctx, "nope", &seven, nil, false); !errors.Is(err, nodesettings.ErrNoPackage) {
		t.Fatalf("unknown package: %v", err)
	}

	check := func(pkg string) nodesettings.CheckResult {
		t.Helper()
		r, err := sc.PackageCheck(ctx, pkg, &seven)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	set := func(k, v string) {
		t.Helper()
		if err := st.SetSecret(k, v, "user", "string", &seven); err != nil {
			t.Fatal(err)
		}
	}
	set("DIARY_TYPE", "own")
	set("DIARY_PASSWORD", "wrong-password")
	if r := check("diary"); r.State != nodesettings.CheckFailed || r.Message != "The diary refused [secret]" {
		t.Fatalf("wrong password: %+v", r)
	}
	set("DIARY_OLD", "legacy-token")
	if r := check("diary"); r.Message != "The diary refused [secret] ([secret])" {
		t.Fatalf("a kept token quoted in the message: %+v", r)
	}
	set("DIARY_PASSWORD", "right-password")
	if r := check("diary"); r.State != nodesettings.CheckReady {
		t.Fatalf("right password: %+v", r)
	}
	if r := check("alpha"); r.State != nodesettings.CheckUnchecked {
		t.Fatalf("nothing to check: %+v", r)
	}

	// Uninstall forgets every key the package can have, not only the ones showing now.
	all, err := sc.SecretKeys()
	if err != nil || !slices.Contains(all["diary"], SecretKey{Key: "DIARY_OLD", Scope: "user"}) {
		t.Fatalf("secret keys = %v, %v", all["diary"], err)
	}
}

// A package's own OAuth (A15): the page learns how its browser signs in (never a client secret),
// and the code the browser sealed here is exchanged at the package's own token URL with its PKCE
// verifier; only that package keeps the tokens, as the person.
func TestPackageOwnSignIn(t *testing.T) {
	py := python(t)
	var forms []url.Values
	tokenURL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		forms = append(forms, r.PostForm)
		if r.PostForm.Get("code") != "good-code" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Invalid authorization code"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer tokenURL.Close()
	t.Setenv("JUKEBOX_TOKEN_URL", tokenURL.URL)
	ctx := context.Background()
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := Start(ctx, py, packagesFile(t, "diary", "jukebox"), slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	seven := int64(7)
	// No client ID yet: the package declares no sign-in, and the page shows the setting an admin fills in.
	if d, err := sc.PackageSetup(ctx, "jukebox", &seven, nil, false); err != nil || len(d.OwnSignIns) != 0 ||
		!slices.ContainsFunc(d.Fields, func(f nodesettings.SetupField) bool { return f.Key == "JUKEBOX_CLIENT_ID" }) {
		t.Fatalf("before the client ID: %+v, %v", d, err)
	}
	if err := st.SetSecret("JUKEBOX_CLIENT_ID", "jb-client", "integration", "string", nil); err != nil {
		t.Fatal(err)
	}
	own := func() map[string]any {
		t.Helper()
		d, err := sc.PackageSetup(ctx, "jukebox", &seven, nil, false)
		if err != nil || len(d.OwnSignIns) != 1 || len(d.SignIns) != 0 {
			t.Fatalf("setup: %+v, %v", d, err)
		}
		return d.OwnSignIns[0]
	}
	o := own()
	if o["provider"] != "jukebox" || o["client_id"] != "jb-client" || o["exchange_url"] != tokenURL.URL ||
		o["browser"] != true || o["signed_in"] != false {
		t.Fatalf("own sign-in = %v", o)
	}
	if d, _ := sc.PackageSetup(ctx, "diary", &seven, nil, false); len(d.OwnSignIns) != 0 {
		t.Fatalf("a shared sign-in is not the package's own: %v", d.OwnSignIns)
	}

	// Another package doesn't take it; a code the provider refuses says why; this one is kept, as the person.
	signIn := map[string]string{"code": "good-code", "code_verifier": "v-123", "redirect_uri": "https://jarvis.example/addon-sign-in"}
	if err := sc.PackageSignIn("diary", "jukebox", signIn, seven); err == nil || len(forms) != 0 {
		t.Fatalf("diary took jukebox's sign-in: %v", err)
	}
	bad := map[string]string{"code": "old-code", "code_verifier": "v", "redirect_uri": "x"}
	if err := sc.PackageSignIn("jukebox", "jukebox", bad, seven); err == nil || !strings.Contains(err.Error(), "Invalid authorization code") {
		t.Fatalf("a refused code: %v", err)
	}
	if err := sc.PackageSignIn("jukebox", "jukebox", signIn, seven); err != nil {
		t.Fatal(err)
	}
	f := forms[len(forms)-1]
	if f.Get("grant_type") != "authorization_code" || f.Get("client_id") != "jb-client" || f.Get("code_verifier") != "v-123" ||
		f.Get("redirect_uri") != "https://jarvis.example/addon-sign-in" || f.Has("client_secret") {
		t.Fatalf("exchange form = %v", f)
	}
	if st.Secret("JUKEBOX_REFRESH_TOKEN", "user", &seven) != "rt" {
		t.Fatal("the token isn't the person's")
	}
	if o := own(); o["signed_in"] != true {
		t.Fatalf("after sign-in: %v", o)
	}

	// A provider that needs a client secret: only the phone can sign in, and the secret stays here.
	if err := st.SetSecret("JUKEBOX_MODE", "secret", "user", "string", &seven); err != nil {
		t.Fatal(err)
	}
	if o := own(); o["browser"] != false || o["client_secret"] != nil {
		t.Fatalf("with a client secret: %v", o)
	}
	if err := sc.PackageSignIn("jukebox", "jukebox", signIn, seven); err == nil || !strings.Contains(err.Error(), "phone app") {
		t.Fatalf("a sign-in only the phone can do: %v", err)
	}
}

// Tokens kept are a sign-in done: the devices refresh after it failing doesn't refuse it (its code is spent).
func TestPackageSignInKeptDespiteAFailedRefresh(t *testing.T) {
	py := python(t)
	tokenURL := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"break-refresh","refresh_token":"rt"}`))
	}))
	defer tokenURL.Close()
	t.Setenv("JUKEBOX_TOKEN_URL", tokenURL.URL)
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecret("JUKEBOX_CLIENT_ID", "jb-client", "integration", "string", nil); err != nil {
		t.Fatal(err)
	}
	sc, err := Start(context.Background(), py, packagesFile(t, "jukebox"), slog.New(slog.NewTextHandler(io.Discard, nil)), st)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	seven := int64(7)
	if err := sc.PackageSignIn("jukebox", "jukebox", map[string]string{"code": "c", "code_verifier": "v", "redirect_uri": "x"}, seven); err != nil {
		t.Fatalf("a kept sign-in was refused: %v", err)
	}
	if sc.RefreshDevices() == nil {
		t.Fatal("the refresh didn't fail; this test checks nothing")
	}
	if st.Secret("JUKEBOX_REFRESH_TOKEN", "user", &seven) != "rt" {
		t.Fatal("the token wasn't kept")
	}
}
