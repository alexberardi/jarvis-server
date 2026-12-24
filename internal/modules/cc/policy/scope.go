package policy

import "slices"

// N10 guest scopes: every tool a turn can call carries a capability tag, and a guest's turn runs
// only tools whose tag is in their membership's scopes. A tool without a tag is refused.
//
// shortcut: the tags are a server table by tool name; upgrade to tags the command packages
// declare when a third-party package needs one.

// toolTags tags tools by name: server tools and the node command tools the house packages ship.
var toolTags = map[string]string{
	"set_timer": "timers", "cancel_timer": "timers", "check_timers": "timers", "alarm": "timers",
	"get_weather":      "weather",
	"get_current_time": "time",
	"playback_control": "music", "spotify": "music", "play_music": "music",
	"tell_joke":           "fun",
	"calculate":           "calculator",
	"convert_measurement": "calculator",
	"get_sports":          "sports",
}

// DeviceTools are tagged by the device they act on (its domain), not by name: one tool drives
// lights and locks alike.
var DeviceTools = map[string]bool{"control_device": true, "get_device_status": true}

// domainTags tags a smart-home device by its domain. Domains not listed (switch, sensor, ...)
// have no tag: a switch can be anything.
var domainTags = map[string]string{
	"light":        "lights",
	"media_player": "music",
	"climate":      "climate", "fan": "climate",
	"lock":  "locks",
	"cover": "covers",
}

// ToolTag is the capability tag of a tool that isn't a device tool ("" = none).
func ToolTag(name string) string { return toolTags[name] }

// DomainTag is the capability tag of a device domain ("" = none).
func DomainTag(domain string) string { return domainTags[domain] }

// ScopeAllows reports a tag the scopes cover; no tag is never covered.
func ScopeAllows(scopes []string, tag string) bool { return tag != "" && slices.Contains(scopes, tag) }

// AnyDeviceScope reports scopes naming at least one device tag: the device tools are worth
// offering a guest only then.
func AnyDeviceScope(scopes []string) bool {
	for _, t := range domainTags {
		if slices.Contains(scopes, t) {
			return true
		}
	}
	return false
}
