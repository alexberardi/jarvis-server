package doctor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChromiumSandbox(t *testing.T) {
	files := map[string]string{}
	o := Options{GOOS: "linux", Home: "/var/lib/jarvisd", ReadFile: func(name string) ([]byte, error) {
		if s, ok := files[name]; ok {
			return []byte(s), nil
		}
		return nil, errors.New("no such file")
	}}
	ctx := context.Background()

	if got := chromiumSandbox(ctx, o); got != nil {
		t.Fatalf("no userns sysctl: %+v, want nothing", got)
	}
	files[userns] = "0\n"
	if got := chromiumSandbox(ctx, o); got != nil {
		t.Fatalf("unrestricted kernel: %+v, want nothing", got)
	}

	files[userns] = "1\n"
	got := chromiumSandbox(ctx, o)
	if len(got) != 1 || got[0].Status != Warn || len(got[0].FixCmds) != 1 {
		t.Fatalf("restricted, no profile: %+v", got)
	}
	// The fix writes exactly the profile and loads it: run its script with the path redirected.
	dir := t.TempDir()
	target := filepath.Join(dir, "profile")
	script := strings.ReplaceAll(got[0].FixCmds[0][2], AppArmorProfilePath, target)
	script = strings.Replace(script, "apparmor_parser -r", "test -s", 1)
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("fix script: %v: %s", err, out)
	}
	b, _ := os.ReadFile(target)
	if string(b) != AppArmorProfile(o.Home) {
		t.Fatalf("written profile:\n%s\nwant:\n%s", b, AppArmorProfile(o.Home))
	}
	if !strings.Contains(string(b), "profile jarvisd-chrome-headless-shell /var/lib/jarvisd/engines/chrome-headless-shell/*/chrome-headless-shell flags=(unconfined)") ||
		!strings.Contains(string(b), "  userns,") {
		t.Fatalf("profile doesn't name the binary or allow userns:\n%s", b)
	}

	files[AppArmorProfilePath] = string(b)
	if got := chromiumSandbox(ctx, o); len(got) != 1 || got[0].Status != OK {
		t.Fatalf("profile in place: %+v, want ok", got)
	}
	files[AppArmorProfilePath] = strings.Replace(string(b), "/var/lib/jarvisd", "/srv/old", 1)
	if got := chromiumSandbox(ctx, o); got[0].Status != Warn {
		t.Fatalf("a profile for another home: %+v, want a warning", got)
	}
	o.Home, o.GOOS = "", "linux"
	if got := chromiumSandbox(ctx, o); got != nil {
		t.Fatalf("no home: %+v, want nothing", got)
	}
}
