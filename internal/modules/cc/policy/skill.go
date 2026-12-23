package policy

import (
	"strings"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
)

// skillCovers reports whether a skill's sign-off decides the action (S6): not a risky step, not
// one with a business counterparty, not a purchase or payment, not a phone call, and not sending
// to someone else unless the skill may send to others.
func skillCovers(a Action, maySend bool) bool {
	if a.IsRisky || HasBusiness(a.Args) || a.Tool == "make_phone_call" || a.Target == TargetAction+computeruse.CatPay ||
		buysByName(a.Tool) {
		return false
	}
	return maySend || !SendsToOthers(a.Tool, a.Args, a.Self...)
}

// shortcut: a tool counts as a purchase by the words of its name; upgrade to declared tool
// categories once tools carry them.
var purchaseWords = map[string]bool{"buy": true, "purchase": true, "pay": true, "payment": true,
	"checkout": true, "order": true, "reorder": true, "transfer": true, "donate": true, "subscribe": true,
	"book": true, "booking": true, "reserve": true, "reservation": true, "rent": true, "charge": true, "tip": true}

// buysByName: a purchase word in the tool's name, plural or -s form included (orders, pays), or
// a two-word one (top_up, add_funds).
func buysByName(tool string) bool {
	ws := words(tool)
	for i, w := range ws {
		if purchaseWords[w] || purchaseWords[strings.TrimSuffix(w, "s")] {
			return true
		}
		if i > 0 && (ws[i-1] == "top" && w == "up" || ws[i-1] == "add" && strings.HasPrefix(w, "fund")) {
			return true
		}
	}
	return false
}
