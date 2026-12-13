package cc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/policy"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
)

type reviewLLM struct {
	mu     sync.Mutex
	answer string
	err    error
	reqs   []llm.ChatRequest
}

func (f *reviewLLM) Chat(_ context.Context, req llm.ChatRequest) (*llm.ChatResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return nil, f.err
	}
	return &llm.ChatResponse{Content: f.answer}, nil
}

func (f *reviewLLM) Stream(context.Context, llm.ChatRequest) (<-chan llm.Frame, error) {
	return nil, errors.New("no stream")
}

func (f *reviewLLM) Embed(context.Context, []string) (llm.Embeddings, error) {
	return llm.Embeddings{}, errors.New("no embeddings")
}

// The reviewer asks the review slot with the schema held, shows the household's instructions and
// what was asked, answers the same question from its cache, and fails on an answer it can't read.
func TestAutoReviewer(t *testing.T) {
	model := &reviewLLM{answer: `{"ok":false,"why":"Spends money"}`}
	se := newSigEnv(t, func(m *Module) { m.LLM = model })
	se.set(settingAutonomyInstructions, "Never spend money.", sigHH)
	r := &autoReviewer{m: se.m}
	a := policy.Action{Tool: "order_food", Asked: "order my usual pizza", Args: map[string]any{"item": "pizza"}}
	ctx := context.Background()

	ok, why, err := r.Review(ctx, sigHH, a)
	if err != nil || ok || why != "Spends money" {
		t.Fatalf("review: %v %q %v", ok, why, err)
	}
	req := model.reqs[0]
	if req.Label != llm.LabelBackground || req.ResponseFormat == nil || req.ResponseFormat.Type != llm.ResponseSchema {
		t.Fatalf("request: label %q, format %+v", req.Label, req.ResponseFormat)
	}
	user := *req.Messages[1].Content.Text
	if !strings.Contains(user, `"Never spend money."`) || !strings.Contains(user, `"order my usual pizza"`) {
		t.Fatalf("prompt: %s", user)
	}
	if ok, _, _ := r.Review(ctx, sigHH, a); ok || len(model.reqs) != 1 {
		t.Fatalf("not cached: %d calls", len(model.reqs))
	}

	model.answer = "sure"
	if _, _, err := r.Review(ctx, sigHH, policy.Action{Tool: "lights_off"}); err == nil {
		t.Fatal("an unreadable answer passed")
	}
	model.err = errors.New("model down")
	if _, _, err := r.Review(ctx, sigHH, policy.Action{Tool: "lights_on"}); err == nil {
		t.Fatal("a failed call passed")
	}
}

// The instructions are a household setting a member may read and an admin may write, at most
// 2000 characters.
func TestAutonomyInstructionsSetting(t *testing.T) {
	if err := autonomyInstructionsDefinition().Validate(strings.Repeat("x", 2001)); err == nil {
		t.Fatal("2001 characters accepted")
	}
	if err := autonomyInstructionsDefinition().Validate("Never contact my boss."); err != nil {
		t.Fatal(err)
	}
}
