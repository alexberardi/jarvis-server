package brainpresets

import "math"

// PricesAsOf is when Prices was last checked against the providers' price lists. It ships
// with each release; refresh it (and Cloud's models) when a provider changes its line-up.
const PricesAsOf = "2026-12-24"

// Price is one model's list price in US dollars per million tokens, and its context size.
type Price struct {
	Input       float64 `json:"input"`
	CachedInput float64 `json:"cached_input"`
	Output      float64 `json:"output"`
	Context     int     `json:"context"`
}

// Prices covers the cloud cards' current models (provider list prices, PricesAsOf). A model
// not in it has no estimate.
var Prices = map[string]Price{
	"claude-haiku-5-5":      {Input: 0.10, CachedInput: 0.01, Output: 0.50, Context: 1_000_000},
	"claude-sonnet-5-5":     {Input: 2, CachedInput: 0.10, Output: 10, Context: 1_000_000},
	"claude-sonnet-5-6":     {Input: 2, CachedInput: 0.10, Output: 10, Context: 1_000_000},
	"claude-opus-5-5":       {Input: 4, CachedInput: 0.20, Output: 20, Context: 1_000_000},
	"claude-opus-5-6":       {Input: 4, CachedInput: 0.20, Output: 20, Context: 1_000_000},
	"gpt-6-luna":            {Input: 0.10, CachedInput: 0.01, Output: 0.50, Context: 922_000},
	"gpt-6.1-terra":         {Input: 1, CachedInput: 0.05, Output: 5, Context: 922_000},
	"gpt-6.2-sol":           {Input: 2, CachedInput: 0.10, Output: 10, Context: 922_000},
	"gpt-6.3-astra":         {Input: 8, CachedInput: 0.40, Output: 40, Context: 922_000},
	"gemini-3.1-flash-lite": {Input: 0.25, CachedInput: 0.025, Output: 1.50, Context: 1_048_576},
	"gemini-3.5-flash-lite": {Input: 0.30, CachedInput: 0.03, Output: 2.50, Context: 1_048_576},
	"gemini-3.8-flash":      {Input: 0.75, CachedInput: 0.075, Output: 3.75, Context: 1_048_576},
	"gemini-4-hydrogen":     {Input: 1.50, CachedInput: 0.075, Output: 7.50, Context: 1_048_576},
	"gemini-4-neon":         {Input: 3, CachedInput: 0.15, Output: 15, Context: 1_048_576},
	"gemini-4-carbon":       {Input: 4, CachedInput: 0.20, Output: 20, Context: 1_048_576},
}

// Day is a stated day of use; the card shows DefaultDay and lets the person change it (Q5).
type Day struct {
	Questions int `json:"questions"`
	Errands   int `json:"errands"`
	Skills    int `json:"skills"` // skills or routines run
}

// DefaultDay is the mockup's day: 10 questions, 1 errand, 3 skills or routines.
var DefaultDay = Day{Questions: 10, Errands: 1, Skills: 3}

// Usage is the tokens one action sends and gets back, across all its model calls. Input is
// split into what the provider's prompt cache serves (the stable prefix: tools and the pinned
// system prompt, and a tool round trip's earlier request) and what it reads fresh. Caching is
// always on, so there is no uncached figure (Q5).
type Usage struct {
	CachedInput, FreshInput, Output float64
}

// Tokens per action. A question was measured on 2026-12-24 (36 node tools): about 1.8 calls
// of 5,800 input and 45 output tokens, so ~10,400 input and ~80 output.
//
// shortcut: the question's cached/fresh split and the errand and skill figures are estimates,
// not measurements (an errand's planner call was once measured at 1,601 output tokens);
// replace them with figures from real usage once the usage history (N6's "what was actually
// spent") records tokens per kind of action.
var (
	PerQuestion = Usage{CachedInput: 9_300, FreshInput: 1_100, Output: 80}
	PerErrand   = Usage{CachedInput: 24_000, FreshInput: 6_000, Output: 2_000}
	PerSkill    = Usage{CachedInput: 9_300, FreshInput: 1_500, Output: 300}
)

// DaysPerMonth turns a day into a month.
const DaysPerMonth = 30

// Cost is what one action costs on a model, in US dollars.
func (u Usage) Cost(p Price) float64 {
	return (u.CachedInput*p.CachedInput + u.FreshInput*p.Input + u.Output*p.Output) / 1e6
}

// Monthly is the estimated monthly bill in US dollars, rounded to cents, for a day of use:
// questions on the chat model, errands and skills (background work) on the background model.
// ok is false when either model has no price.
func Monthly(chat, background string, d Day) (usd float64, ok bool) {
	pc, okc := Prices[chat]
	pb, okb := Prices[background]
	if !okc || !okb {
		return 0, false
	}
	day := float64(d.Questions)*PerQuestion.Cost(pc) + float64(d.Errands)*PerErrand.Cost(pb) +
		float64(d.Skills)*PerSkill.Cost(pb)
	return math.Round(day*DaysPerMonth*100) / 100, true
}
