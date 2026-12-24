// Package brainpresets is the catalog behind the brain cards of docs/SIMPLE-SETUP.md (S3, N6):
// the three cloud providers' defaults, the "Key works" check that lists a provider's models,
// and the monthly cost estimate for a stated day of use. A card fills a label's remote fields
// (llm.<label>.remote_url, remote_api, remote_model, remote_api_key, context), which stay
// editable in Advanced; only those fields are stored, never the preset (like speechpresets).
package brainpresets

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/engine"
)

// Preset is one cloud provider's card.
type Preset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// URL is what remote_url gets: the base the dialect's paths are appended to.
	URL string `json:"url"`
	API string `json:"api"`
	// Model is the provider's mid-tier model, chosen on the card for chat (Q5);
	// BackgroundModel its cheaper one for background work. Both are only preferred: the
	// check picks from what the key actually lists.
	Model           string `json:"model"`
	BackgroundModel string `json:"background_model"`
	// Context is the context size used when the provider doesn't report one.
	Context int `json:"context"`
	// KeyURL is where a person makes an API key; BillingURL where they add credit, at
	// Company (the brain-down banner's "Add credit at <Company>", N7).
	KeyURL     string `json:"key_url"`
	BillingURL string `json:"billing_url"`
	Company    string `json:"company"`
	// midTier matches the provider's mid-tier family, for when Model isn't listed (renamed or
	// retired): the check chooses the highest listed id it matches.
	midTier *regexp.Regexp
}

// Card ids. "other" is the "Another computer" card: an address instead of a preset (Q4).
const (
	Claude  = "claude"
	ChatGPT = "chatgpt"
	Gemini  = "gemini"
	Other   = "other"
)

// Cloud lists the cloud cards in display order. The models were picked on 2026-12-24 from
// each provider's current line-up (PricesAsOf); a release that refreshes Prices revisits them.
var Cloud = []Preset{
	{ID: Claude, Name: "Claude", URL: "https://api.anthropic.com", API: engine.APIAnthropic,
		Model: "claude-sonnet-5-5", BackgroundModel: "claude-haiku-5-5", Context: 1_000_000,
		KeyURL: "https://platform.claude.com/settings/keys", Company: "Anthropic",
		BillingURL: "https://platform.claude.com/settings/billing", midTier: regexp.MustCompile(`^claude-sonnet-\d`)},
	{ID: ChatGPT, Name: "ChatGPT", URL: "https://api.openai.com/v1", API: engine.APIOpenAI,
		Model: "gpt-6.2-sol", BackgroundModel: "gpt-6-luna", Context: 922_000,
		KeyURL: "https://platform.openai.com/api-keys", Company: "OpenAI",
		BillingURL: "https://platform.openai.com/settings/organization/billing/overview", midTier: regexp.MustCompile(`^gpt-[\d.]+-sol$`)},
	{ID: Gemini, Name: "Gemini", URL: "https://generativelanguage.googleapis.com/v1beta/openai", API: engine.APIOpenAI,
		Model: "gemini-3.8-flash", BackgroundModel: "gemini-3.1-flash-lite", Context: 1_048_576,
		KeyURL: "https://aistudio.google.com/apikey", Company: "Google",
		BillingURL: "https://aistudio.google.com/usage", midTier: regexp.MustCompile(`^gemini-[\d.]+-flash$`)},
}

// Find returns the cloud preset with this id.
func Find(id string) (Preset, bool) {
	for _, p := range Cloud {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// ForURL returns the cloud preset whose host a label's remote address (in any form
// NormalizeBaseURL leaves it) is on; false for another computer's.
func ForURL(u string) (Preset, bool) {
	h, err := url.Parse(strings.TrimSpace(u))
	if err != nil || h.Hostname() == "" {
		return Preset{}, false
	}
	for _, p := range Cloud {
		if c, _ := url.Parse(p.URL); strings.EqualFold(h.Hostname(), c.Hostname()) {
			return p, true
		}
	}
	return Preset{}, false
}
