package sidecar

import (
	"context"
	"errors"
	"io"
	"log/slog"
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
// and a sealed sign-in reaches only that package's store_auth_values, as the person.
func TestPackageOwnSignIn(t *testing.T) {
	py := python(t)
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
	own := func() map[string]any {
		t.Helper()
		d, err := sc.PackageSetup(ctx, "jukebox", &seven, nil, false)
		if err != nil || len(d.OwnSignIns) != 1 || len(d.SignIns) != 0 {
			t.Fatalf("setup: %+v, %v", d, err)
		}
		return d.OwnSignIns[0]
	}
	o := own()
	if o["provider"] != "jukebox" || o["client_id"] != "jb-client" || o["exchange_url"] != "https://jukebox.example/token" ||
		o["browser"] != true || o["signed_in"] != false {
		t.Fatalf("own sign-in = %v", o)
	}
	if d, _ := sc.PackageSetup(ctx, "diary", &seven, nil, false); len(d.OwnSignIns) != 0 {
		t.Fatalf("a shared sign-in is not the package's own: %v", d.OwnSignIns)
	}

	// Another package doesn't take it; this one does, as the person.
	if who, err := sc.StorePackageAuth("diary", "jukebox", map[string]any{"refresh_token": "rt"}, seven); err != nil || who != "" {
		t.Fatalf("diary took jukebox's sign-in: %q, %v", who, err)
	}
	if who, err := sc.StorePackageAuth("jukebox", "jukebox", map[string]any{"access_token": "at", "refresh_token": "rt"}, seven); err != nil || who != "command jukebox" {
		t.Fatalf("stored by %q, %v", who, err)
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
}
