package policy

// skillCovers reports whether a skill's sign-off decides the action (S6): not a risky step, not
// one with a business counterparty, not a purchase or payment, not a phone call, and not sending
// to someone else unless the skill may send to others.
func skillCovers(a Action, maySend bool) bool {
	if a.IsRisky || HasBusiness(a.Args) || a.Tool == "make_phone_call" || a.Target == TargetAction+"purchase" {
		return false
	}
	for _, w := range words(a.Tool) {
		if purchaseWords[w] {
			return false
		}
	}
	return maySend || !SendsToOthers(a.Tool, a.Args, a.Self...)
}

// shortcut: a tool counts as a purchase by the words of its name; upgrade to declared tool
// categories once tools carry them.
var purchaseWords = map[string]bool{"buy": true, "purchase": true, "pay": true, "payment": true,
	"checkout": true, "order": true, "transfer": true, "donate": true, "subscribe": true}
