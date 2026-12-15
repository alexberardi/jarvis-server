package computeruse

import (
	"net/url"
	"slices"
	"strings"
)

// The browser-task rules every executor applies, whatever cc decided: the desktop agent's (over
// the extension) and jarvisd's own browser (docs/autonomy/ALWAYS-ON.md G5). One copy, so the two
// can't disagree on what a step may do.

// SnapshotNameMax is how much of an element's name or value a snapshot carries.
const SnapshotNameMax = 120

// HostOf is rawURL's host name, lower case ("" when it has none).
func HostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// HostPort is rawURL's host[:port], as cc's target names the site.
func HostPort(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return u.Host
}

// BlockedSite is the entry of blocked that host is (or is a subdomain of), or "".
func BlockedSite(host string, blocked []string) string {
	if host == "" {
		return ""
	}
	for _, s := range blocked {
		b := strings.ToLower(strings.TrimSpace(s))
		if strings.Contains(b, "://") {
			b = HostOf(b)
		} else if h := HostOf("//" + b); h != "" {
			b = h
		}
		b = strings.TrimPrefix(b, "*.")
		if b != "" && (host == b || strings.HasSuffix(host, "."+b)) {
			return s
		}
	}
	return ""
}

// Check is a browser step's verdict before it runs: Code "" lets it run, provided that, when
// Verify, the action's approval token is valid for exactly it (Action.Digest).
type Check struct {
	Code   string // denied, blocked_site, password_field, needs_approval; "" to go on
	Error  string
	Risk   *Risk
	Verify bool
}

// CheckBrowserStep applies the rules to action on el (nil when it names no element) in tgt, a
// browser target whose Site is the page's, at pageURL, with the batch's blocked sites: the
// action's own deny list, the built-in one, blocked sites, no typing into a password field, and
// its risk (deny refuses; confirm needs the user's approval token).
func CheckBrowserStep(action Action, el *Element, tgt Target, pageURL string, blocked []string) Check {
	if deny, why := DenyAction(action, tgt); deny {
		return Check{Code: "denied", Error: why}
	}
	if deny, why := BuiltinDeny(tgt, el); deny {
		return Check{Code: "denied", Error: why}
	}
	if s := BlockedSite(HostOf(pageURL), blocked); s != "" {
		return Check{Code: "blocked_site", Error: tgt.Site + " is blocked for this task (" + s + ")"}
	}
	if (action.Kind == "set_value" || action.Kind == "type") && el != nil && el.Secure {
		return Check{Code: "password_field", Error: action.Ref + " is a password field: Jarvis doesn't type passwords; the user enters it"}
	}
	risk := ClassifyOn(action, el, tgt, pageURL)
	switch risk.Level {
	case LevelDeny:
		return Check{Code: "denied", Error: risk.Reason, Risk: &risk}
	case LevelConfirm:
		if action.Approval == "" {
			return Check{Code: "needs_approval", Error: risk.Reason + ": the user has to approve it", Risk: &risk}
		}
		return Check{Risk: &risk, Verify: true}
	}
	return Check{}
}

// CheckOpen applies the rules to opening rawURL in a browser task (observe's url or a navigate
// action): a web address, not on the built-in deny list or the batch's blocked sites. Code ""
// lets it open.
func CheckOpen(rawURL string, blocked []string) (code, why string) {
	host := HostOf(rawURL)
	if host == "" {
		return "invalid_argument", "\"" + rawURL + "\" isn't a web address"
	}
	if deny, why := BuiltinDeny(Target{Kind: "browser", Site: HostPort(rawURL)}, nil); deny {
		return "denied", why
	}
	if s := BlockedSite(host, blocked); s != "" {
		return "blocked_site", host + " is blocked for this task (" + s + ")"
	}
	return "", ""
}

// CleanSnapshot keeps at most max elements and makes each safe to show the model: names, values
// and context clipped, an invalid position or a cut target dropped, and a secret field's value
// never carried, even from a page script that sent it.
func CleanSnapshot(s *Snapshot, max int) {
	if len(s.Elements) > max {
		s.Elements = s.Elements[:max]
	}
	for i := range s.Elements {
		e := &s.Elements[i]
		e.Name = clipRunes(e.Name, SnapshotNameMax)
		e.Value = clipRunes(e.Value, SnapshotNameMax)
		e.Context = clipRunes(e.Context, ContextMax)
		if !ValidPosition(e.Position) {
			e.Position = ""
		}
		if len(e.Target) > TargetMax {
			e.Target = "" // a cut URL would point somewhere else
		}
		if SecretField(*e) {
			e.Value = ""
		}
	}
}

// SecretField is the page script's secret(): a password, hidden, card or one-time-code field,
// whose value a snapshot never carries.
func SecretField(e SnapElement) bool {
	if e.Element().Secure || strings.EqualFold(e.Type, "hidden") {
		return true
	}
	for _, a := range strings.Fields(strings.ToLower(e.Autocomplete)) {
		if strings.HasPrefix(a, "cc-") || a == "one-time-code" {
			return true
		}
	}
	return false
}

// SameSnapshot reports whether two snapshots show the same page: its address and its elements.
// An executor snapshots a page an action just ran on until two in a row are the same.
func SameSnapshot(a, b Snapshot) bool {
	if a.URL != b.URL || a.Title != b.Title || len(a.Elements) != len(b.Elements) {
		return false
	}
	for i := range a.Elements {
		x, y := a.Elements[i], b.Elements[i]
		if x.Role != y.Role || x.Name != y.Name || x.Value != y.Value || x.Context != y.Context || !slices.Equal(x.State, y.State) {
			return false
		}
	}
	return true
}

// BrowserKeys are the keypress keys a browser task presses on an element, by the model's names.
var BrowserKeys = map[string]string{
	"enter": "Enter", "return": "Enter", "escape": "Escape", "esc": "Escape", "tab": "Tab",
	"up": "ArrowUp", "down": "ArrowDown", "left": "ArrowLeft", "right": "ArrowRight",
}

// Defang keeps page text from closing or opening the untrusted-text markers it is wrapped in.
func Defang(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "<<<", "‹‹‹"), ">>>", "›››")
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
