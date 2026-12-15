package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// AppArmorProfilePath is the profile that lets Jarvis's own browser use Chromium's sandbox on
// a kernel that restricts unprivileged user namespaces (Ubuntu 23.10 and later), as Google
// Chrome's own package does (docs/decisions/2026-12-14-server-browser.md Q7).
const AppArmorProfilePath = "/etc/apparmor.d/jarvisd-chrome-headless-shell"

// userns is the sysctl that, at 1, blocks the user namespaces Chromium's sandbox needs unless an
// AppArmor profile allows them.
const userns = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"

// chromiumBinGlob is where the engine store installs chrome-headless-shell under home
// (internal/modules/llm/engine: <home>/engines/<kind>/<build>-<flavour>/<binary>). Only that
// directory gets the permission: home is owner-only, so no other account can put a binary there.
func chromiumBinGlob(home string) string {
	return filepath.Join(home, "engines", "chrome-headless-shell", "*", "chrome-headless-shell")
}

// AppArmorProfile is the profile's text for a jarvisd home: Chrome's own, unconfined apart from a
// name, plus the user namespaces.
func AppArmorProfile(home string) string {
	return `# Written by jarvisd doctor --fix: lets Jarvis's own browser (chrome-headless-shell,
# downloaded under jarvisd's data directory) use Chromium's sandbox, like Google Chrome's profile.
abi <abi/4.0>,
include <tunables/global>

profile jarvisd-chrome-headless-shell ` + chromiumBinGlob(home) + ` flags=(unconfined) {
  userns,

  include if exists <local/jarvisd-chrome-headless-shell>
}
`
}

// chromiumSandbox checks, on Linux, that Chromium's sandbox can run for Jarvis's own browser:
// nothing to do unless the kernel restricts user namespaces; then the profile must be in place.
// Skipped without a home (the admin's in-process doctor can't write /etc anyway).
func chromiumSandbox(_ context.Context, o Options) []Check {
	if o.GOOS != "linux" || o.Home == "" {
		return nil
	}
	read := o.ReadFile
	if read == nil {
		read = os.ReadFile
	}
	b, err := read(userns)
	if err != nil || strings.TrimSpace(string(b)) != "1" {
		return nil
	}
	const name = "browser sandbox"
	want := AppArmorProfile(o.Home)
	if have, err := read(AppArmorProfilePath); err == nil && string(have) == want {
		return []Check{{Name: name, Status: OK, Detail: "an AppArmor profile lets Jarvis's own browser use Chromium's sandbox"}}
	}
	script := "cat > " + AppArmorProfilePath + " <<'JARVISD_EOF'\n" + want + "JARVISD_EOF\n" +
		"apparmor_parser -r " + AppArmorProfilePath
	return []Check{{
		Name:    name,
		Status:  Warn,
		Detail:  "this kernel restricts the user namespaces Chromium's sandbox needs, and no AppArmor profile allows them for Jarvis's own browser, so it won't start",
		Fix:     "sudo jarvisd doctor --fix",
		FixCmds: [][]string{{"sh", "-c", script}},
	}}
}
