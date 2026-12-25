package cc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Auto-review (docs/autonomy/PLAN.md §1, P6; docs/decisions/2026-12-13-auto-review.md): before
// an errand step or a "Just do it" trigger runs on its own, one background yes/no call checks it
// against what was asked and the household's instructions. A "no" asks instead.

const (
	// SettingReviewModel is the slot the review runs on (auto: background).
	SettingReviewModel = "review.model"
	// settingAutonomyInstructions is the household's free text for the reviewer ("never spend
	// money, never contact my boss"); only auto-review reads it.
	settingAutonomyInstructions = "autonomy.instructions"
	reviewCacheFor              = 10 * time.Minute // a plan's steps are decided at planning and again as they run
	reviewTimeout               = 60 * time.Second
	reviewMaxTokens             = 200
	maxInstructionsLength       = 2000
)

type autoReviewer struct {
	m     *Module
	mu    sync.Mutex
	cache map[string]reviewAnswer
}

type reviewAnswer struct {
	ok  bool
	why string
	at  time.Time
}

func (r *autoReviewer) Review(ctx context.Context, hh string, a policy.Action) (bool, string, error) {
	m := r.m
	if m.LLM == nil {
		return false, "", errors.New("no model")
	}
	instructions := strings.TrimSpace(m.settings.String(ctx, settingAutonomyInstructions, settings.Scope{HouseholdID: hh}) +
		"\n" + m.houseRuleGuidanceText(ctx, hh))
	prompt := policy.ReviewPrompt(instructions, a)
	sum := sha256.Sum256([]byte(hh + "\x00" + prompt))
	key := hex.EncodeToString(sum[:])
	now := m.now()
	r.mu.Lock()
	if c, ok := r.cache[key]; ok && now.Sub(c.at) < reviewCacheFor {
		r.mu.Unlock()
		return c.ok, c.why, nil
	}
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	temp, maxTokens, budget := 0.0, reviewMaxTokens, 0
	resp, err := m.LLM.Chat(ctx, llm.ChatRequest{Label: m.featureSlot(ctx, SettingReviewModel, llm.LabelBackground),
		Temperature: &temp, MaxTokens: &maxTokens, ReasoningBudget: &budget,
		ResponseFormat: &llm.ResponseFormat{Type: llm.ResponseSchema, JSONSchema: policy.ReviewSchema},
		Messages: []llm.Message{
			{Role: "system", Content: llm.TextContent(policy.ReviewSystem)},
			{Role: "user", Content: llm.TextContent(prompt)},
		}})
	if err != nil {
		m.deps.Log.Warn("cc: auto-review failed; the action asks", "household", hh, "tool", a.Tool, "err", err)
		return false, "", err
	}
	ok, why, err := policy.ParseReview(resp.Content)
	if err != nil {
		m.deps.Log.Warn("cc: auto-review answer unreadable; the action asks", "household", hh, "tool", a.Tool, "err", err)
		return false, "", err
	}
	m.deps.Log.Info("cc: auto-review", "household", hh, "tool", a.Tool, "source", a.Source, "ok", ok, "why", why)
	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]reviewAnswer{}
	}
	for k, c := range r.cache { // keep it small: drop what has expired
		if now.Sub(c.at) >= reviewCacheFor {
			delete(r.cache, k)
		}
	}
	r.cache[key] = reviewAnswer{ok: ok, why: why, at: now}
	r.mu.Unlock()
	return ok, why, nil
}

func autonomyInstructionsDefinition() settings.Definition {
	return settings.Definition{Key: settingAutonomyInstructions, Category: "autonomy", Screen: settings.ScreenHouseRules, Type: settings.String, Default: "",
		Description: "The household's instructions for what Jarvis does on its own (\"never spend money, never " +
			"contact my boss\"). Auto-review checks every errand step and \"Just do it\" trigger against them, and " +
			"against what was asked, before it runs; a step that goes against them asks first. At most " +
			"2000 characters.",
		Validate: func(v any) error {
			if s, _ := v.(string); len([]rune(s)) > maxInstructionsLength {
				return errors.New("at most 2000 characters")
			}
			return nil
		}}
}
