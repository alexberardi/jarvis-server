package llm

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/models"
	"github.com/alexberardi/jarvis-server/internal/platform/config"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/module"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// A fresh install has no llm.prompt_provider; CC asks for the live model's (from its
// catalog entry), so the first voice turn works.
func TestLivePromptProvider(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(home, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, queue.MigrationModule, queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "llm", Migrations()); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Module{Auth: fakeAuth{}, Version: "test"}
	m.Register(http.NewServeMux(), module.Deps{Config: config.Config{Home: home}, DB: d, Log: log, Queue: queue.New(d, log)})

	if err := m.settings.Migrate(ctx); err != nil { // Start does this; no engines here
		t.Fatal(err)
	}
	if p := m.LivePromptProvider(ctx); p != "" {
		t.Fatalf("no live model: %q", p)
	}
	if tr := m.LiveModelTraits(ctx); tr != (ModelTraits{}) {
		t.Fatalf("no live model: %+v", tr)
	}
	store := m.stack.Manager.Store
	e, _ := models.CatalogEntry("qwen3-8b")
	if err := store.Upsert(ctx, models.Model{ID: "qwen3-8b", Kind: "llm", Display: "q", CatalogID: e.ID, Path: "/x", State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", "qwen3-8b", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if p := m.LivePromptProvider(ctx); p == "" || p != e.PromptProvider {
		t.Fatalf("catalog provider: %q want %q", p, e.PromptProvider)
	}
	// A node adapter binds to the live file's sha (TM6): none recorded, no base to train on.
	if c, sha := m.LiveModel(ctx); c != "" || sha != "" {
		t.Fatalf("no sha: %q %q", c, sha)
	}
	if err := store.Upsert(ctx, models.Model{ID: "qwen3-8b", Kind: "llm", Display: "q", CatalogID: e.ID, Path: "/x", State: models.StateReady,
		Files: []models.File{{SHA256: "abc"}}}); err != nil {
		t.Fatal(err)
	}
	if c, sha := m.LiveModel(ctx); c != "qwen3-8b" || sha != "abc" {
		t.Fatalf("live model: %q %q", c, sha)
	}
	// Its catalog entry pins the template llama-server renders with (the file at /x is not read).
	want := ModelTraits{PromptProvider: e.PromptProvider, ToolCalling: "native", ToolCallingFrom: "template", Thinking: true, Local: true}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("catalog model traits: %+v want %+v", tr, want)
	}
	// Gemma 4's pinned template has enable_thinking, but its entry says no thinking: no suffix.
	g, _ := models.CatalogEntry("gemma-4-26b-a4b")
	if err := store.Upsert(ctx, models.Model{ID: g.ID, Kind: "llm", Display: "g", CatalogID: g.ID, Path: "/g", State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", g.ID, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if tpl, _ := g.Template(); !models.TemplateHasThinking(tpl) {
		t.Fatal("Gemma 4 template lost enable_thinking: this check no longer proves anything")
	}
	want = ModelTraits{PromptProvider: "Gemma4", ToolCalling: "native", ToolCallingFrom: "template", Local: true}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("gemma traits: %+v want %+v", tr, want)
	}
	// Qwen 4 likewise: enable_thinking in its template, switched through the kwargs only.
	q, _ := models.CatalogEntry("qwen4-35b-a3b")
	if err := store.Upsert(ctx, models.Model{ID: q.ID, Kind: "llm", Display: "q4", CatalogID: q.ID, Path: "/q4", State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", q.ID, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if tpl, _ := q.Template(); !models.TemplateHasThinking(tpl) {
		t.Fatal("Qwen 4 template lost enable_thinking: this check no longer proves anything")
	}
	want = ModelTraits{PromptProvider: "Qwen4", ToolCalling: "native", ToolCallingFrom: "template", Local: true}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("qwen4 traits: %+v want %+v", tr, want)
	}
	// The installed row's own provider wins (set at install, or by hand for a registered file).
	if err := store.Upsert(ctx, models.Model{ID: "mine", Kind: "llm", Display: "m", Path: "/y", PromptProvider: "Qwen3_14B_Compressed", State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", "mine", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if p := m.LivePromptProvider(ctx); p != "Qwen3_14B_Compressed" {
		t.Fatalf("row provider: %q", p)
	}
	// No template found (no file at /y): tool calling unknown.
	want = ModelTraits{PromptProvider: "Qwen3_14B_Compressed", Local: true}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("no template traits: %+v want %+v", tr, want)
	}

	// A hand-registered GGUF whose own template renders no tools.
	gguf := writeTestGGUF(t, "{% for m in messages %}{{ m.content }}{% endfor %} You may use tools.")
	if err := store.Upsert(ctx, models.Model{ID: "plain", Kind: "llm", Display: "p", Path: gguf, State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", "plain", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	want = ModelTraits{ToolCalling: "text", ToolCallingFrom: "template", Local: true}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("gguf traits: %+v want %+v", tr, want)
	}

	// A remote live label calls tools natively, whatever llm.live.model says.
	for k, v := range map[string]string{"llm.live.engine": "remote", "llm.live.remote_url": "https://api.example.com/v1"} {
		if err := m.settings.Set(ctx, k, v, settings.Scope{}); err != nil {
			t.Fatal(err)
		}
	}
	if st := m.LabelStates(ctx)["live"]; st != "remote" {
		t.Fatalf("live label state %q, want remote", st)
	}
	want = ModelTraits{PromptProvider: "Cloud", ToolCalling: "native", ToolCallingFrom: "remote"}
	if tr := m.LiveModelTraits(ctx); tr != want {
		t.Fatalf("remote traits: %+v want %+v", tr, want)
	}
}

// A Hugging Face folder on the live label gets the prompt provider its config.json implies,
// whether set by path or installed before providers were recorded for folders: without one,
// every chat failed with `unknown prompt provider ""` (#351).
func TestLivePromptProviderModelDirectory(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(home, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, queue.MigrationModule, queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "llm", Migrations()); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Module{Auth: fakeAuth{}, Version: "test"}
	m.Register(http.NewServeMux(), module.Deps{Config: config.Config{Home: home}, DB: d, Log: log, Queue: queue.New(d, log)})
	if err := m.settings.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "mlx-community--Qwen3.5-9B-4bit")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"qwen3_5"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("w"), 0o644)

	if err := m.settings.Set(ctx, "llm.live.model", dir, settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if p := m.LivePromptProvider(ctx); p != "Qwen3_5_9B_Compressed" {
		t.Fatalf("by path: %q", p)
	}
	store := m.stack.Manager.Store
	if err := store.Upsert(ctx, models.Model{ID: "q35", Kind: "llm", Display: "q", Path: dir, State: models.StateReady}); err != nil {
		t.Fatal(err)
	}
	if err := m.settings.Set(ctx, "llm.live.model", "q35", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	if p := m.LivePromptProvider(ctx); p != "Qwen3_5_9B_Compressed" {
		t.Fatalf("installed folder without a provider: %q", p)
	}
	// The row's own (picked at install) wins, also when the label names its path.
	store.Upsert(ctx, models.Model{ID: "q35", Kind: "llm", Display: "q", Path: dir, State: models.StateReady, PromptProvider: "Qwen3_14B_Compressed"})
	m.settings.Set(ctx, "llm.live.model", dir, settings.Scope{})
	if p := m.LivePromptProvider(ctx); p != "Qwen3_14B_Compressed" {
		t.Fatalf("installed folder by path: %q", p)
	}
}

// writeTestGGUF writes a minimal v3 GGUF header (no tensors) carrying tpl as its
// tokenizer.chat_template.
func writeTestGGUF(t *testing.T, tpl string) string {
	t.Helper()
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	str := func(s string) { le(uint64(len(s))); b.WriteString(s) }
	b.WriteString("GGUF")
	le(uint32(3))
	le(uint64(0)) // tensors
	le(uint64(2)) // KVs
	str("general.alignment")
	le(uint32(4)) // u32
	le(uint32(32))
	str("tokenizer.chat_template")
	le(uint32(8)) // string
	str(tpl)
	p := filepath.Join(t.TempDir(), "plain.gguf")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// The admin setup state reads label states and the hardware summary in process (A3).
func TestSetupSummary(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(home, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d, queue.MigrationModule, queue.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "llm", Migrations()); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Module{Auth: fakeAuth{}, Version: "test"}
	if m.LabelStates(ctx) != nil {
		t.Fatal("label states before Register")
	}
	m.Register(http.NewServeMux(), module.Deps{Config: config.Config{Home: home}, DB: d, Log: log, Queue: queue.New(d, log)})
	if err := m.settings.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Settings() == nil {
		t.Fatal("no settings accessor")
	}

	states := m.LabelStates(ctx)
	for _, l := range []string{"live", "background", "stt", "tts", "speaker"} {
		if states[l] != StateNotConfigured {
			t.Errorf("%s = %q on a fresh install, want not_configured (all: %v)", l, states[l], states)
		}
	}
	if _, ok := states["embeddings"]; !ok {
		t.Errorf("no embeddings state: %v", states)
	}
	hw, ok := m.HardwareSummary(ctx)
	if !ok || hw.Hardware.Flavour == "" || hw.Proposal == nil {
		t.Fatalf("hardware summary: %+v %v", hw, ok)
	}
	for _, k := range []string{"llama-server", "whisper-server"} {
		if _, ok := hw.Flavours[k]; !ok {
			t.Errorf("no %s flavours: %v", k, hw.Flavours)
		}
	}
}
