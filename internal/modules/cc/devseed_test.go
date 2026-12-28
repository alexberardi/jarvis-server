package cc

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// The journey lane's seeded Google sign-in (item 250): sealed with the install's own key, it
// refreshes with the test's app at Google's token endpoint and is the household's home sign-in.
func TestSeedAccountSignIn(t *testing.T) {
	e := newEnv(t, envOpts{noMQTT: true})
	e.auth.addUser(7, "hh-1", authn.RoleMember)
	home := t.TempDir()
	e.m.smart.cipher = newTokenCipher(home) // jarvisd's cipher over the same home
	newFakeGoogle(t)
	ctx := context.Background()
	s := SeededSignIn{Household: "hh-1", UserID: 7, Provider: "google", Email: "journey@example.com",
		Scopes: "openid email https://www.googleapis.com/auth/calendar", ClientID: "own-id", ClientSecret: "own-secret", RefreshToken: "rt-1"}
	for range 2 { // a rerun replaces it
		if err := SeedAccountSignIn(ctx, e.d, home, s); err != nil {
			t.Fatal(err)
		}
	}
	tok, scopes, err := e.m.accountToken(ctx, "hh-1", 7, "google")
	if err != nil || tok.AccessToken != "at-2" || scopes != s.Scopes {
		t.Fatalf("token %v scopes %q err %v, want the seeded app's refresh", tok, scopes, err)
	}
	row, err := e.m.accountRow(ctx, "hh-1", 7, "google")
	if err != nil || !row.home || row.email != s.Email {
		t.Fatalf("row %+v err %v, want the home sign-in", row, err)
	}
	if strings.Contains(row.secretEnc, "rt-1") || strings.Contains(row.secretEnc, "own-secret") {
		t.Fatal("the seeded tokens are stored in the clear")
	}

	for _, bad := range []SeededSignIn{
		{Household: "hh-1", UserID: 7, Provider: "google", ClientID: signInProviders["google"].ClientID, ClientSecret: "x", RefreshToken: "rt"},
		{Household: "hh-1", UserID: 7, Provider: "google", ClientID: "test-app", ClientSecret: "x"},
		{Household: "hh-1", UserID: 7, Provider: "nope", ClientID: "test-app", ClientSecret: "x", RefreshToken: "rt"},
	} {
		if SeedAccountSignIn(ctx, e.d, home, bad) == nil {
			t.Errorf("seeded %+v", bad)
		}
	}
}

// Seeding a sign-in is the test lane's, never jarvisd's: no code outside the seed and its tool
// calls it, so no route or command of a real install reaches it.
func TestNothingInJarvisdSeedsASignIn(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") && p != root {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") ||
			rel == filepath.Join("internal", "modules", "cc", "devseed.go") || strings.HasPrefix(rel, filepath.Join("tools", "journeyseed")+string(filepath.Separator)) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "SeedAccountSignIn") {
			t.Errorf("%s calls SeedAccountSignIn: only tools/journeyseed may", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
