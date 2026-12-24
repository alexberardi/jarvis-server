package llm

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/engine"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/models"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// The local engine stack (internal/modules/llm/engine + models: GPU detection, llama-server and
// whisper-server supervision, the model manager) is the default Resolver. Tests and the parity
// harness set Module.Resolver to a fake instead and get no stack.

// stackResolver adapts the engine resolver to this package's Resolver.
type stackResolver struct{ r *engine.Resolver }

func (s stackResolver) Resolve(ctx context.Context, label string) (Endpoint, error) {
	ep, err := s.r.Resolve(ctx, label)
	if err != nil {
		return Endpoint{}, notReady(err)
	}
	per := ep.ContextLength
	if ep.Parallel > 1 {
		per = ep.ContextLength / ep.Parallel
	}
	return Endpoint{
		BaseURL: ep.BaseURL, APIKey: ep.APIKey, AppID: ep.AppID, Model: ep.Model,
		Vision: ep.Vision, Embeddings: ep.Embeddings, ContextLength: per, Remote: ep.Remote,
		FoldSystemMessages: ep.FoldSystemMessages, API: ep.API, NoReasoningBudget: ep.NoReasoningBudget,
		ThinkingControls: ep.ThinkingControls, Grammar: enforcesSchema(ep),
		Timeout: time.Duration(ep.TimeoutMS) * time.Millisecond, Fallback: ep.Fallback,
		AdapterNodes: ep.AdapterNodes,
	}, nil
}

// notReady maps engine errors onto the 503 model_not_loaded states clients see.
func notReady(err error) error {
	if errors.Is(err, engine.ErrNotConfigured) {
		return &NotReadyError{State: StateNotConfigured, Reason: err.Error()}
	}
	var nr *engine.NotReadyError
	if errors.As(err, &nr) {
		switch nr.State {
		case engine.StateGPUUnavailable:
			return &NotReadyError{State: StateGPUUnavailable, Reason: nr.Reason}
		case "starting", "restarting", "draining", "fetching_engine":
			return &NotReadyError{State: StateLoading, Reason: nr.Error()}
		default: // failed, stopped, no_engine_build, misconfigured
			return &NotReadyError{State: StateFailed, Reason: nr.Error()}
		}
	}
	return err
}

// useStack reports whether Register builds the local engine stack (no Resolver injected).
func (m *Module) useStack() bool { return m.Resolver == nil || m.stack != nil }

// attachStack builds the engine stack over the module's settings, mounts the model-manager
// API, and makes its resolver the module's Resolver.
func (m *Module) attachStack() {
	st := models.NewStack(m.deps, m.settings)
	if m.ManagerGuard != nil {
		st.Mount(m.mux, m.ManagerGuard)
	}
	m.stack = st
	m.Resolver = stackResolver{st.Resolver}
	if src, ok := st.Resolver.Source.(engine.SettingsSource); ok {
		src.Adapters = func(ctx context.Context, sha string) []engine.Adapter {
			if m.NodeAdapters == nil {
				return nil
			}
			return m.NodeAdapters(ctx, sha)
		}
		st.Resolver.Source = src
	}
	st.Resolver.SpeechFallback = m.SpeechFallback
	st.Resolver.RemoteProblem = func(label string) (string, bool) {
		p, ok := m.Service().BrainProblem()
		return p.Reason, ok && label == LabelLive
	}
	st.Manager.SpeechFallback = m.SpeechFallback
	st.Resolver.OnReady = func(labels []string) {
		chat := func(ctx context.Context, r ChatRequest) error {
			_, err := m.Service().Chat(ctx, r)
			return err
		}
		warmEngine(context.Background(), chat, labels, m.OnEngineReady, m.log())
	}
}

// AdaptersChanged reloads the engines after a node's adapter was set or removed: a changed
// set restarts the engine of the model they were trained on.
func (m *Module) AdaptersChanged() {
	if m.stack != nil && m.stack.Resolver != nil {
		m.stack.Resolver.Notify()
	}
}

// ResolveCPU resolves a remote stt label to its local CPU fallback engine
// (engine.Resolver.ResolveCPU), for the stt module's fallback=cpu.
func (m *Module) ResolveCPU(ctx context.Context, label string) (Endpoint, error) {
	if m.stack == nil || m.stack.Resolver == nil {
		return Endpoint{}, &NotReadyError{State: StateNotConfigured, Reason: "no local engine stack"}
	}
	ep, err := m.stack.Resolver.ResolveCPU(ctx, label)
	if err != nil {
		// Said as is: it ends up in the remote error's "(local CPU fallback unavailable: …)".
		return Endpoint{}, err
	}
	return Endpoint{BaseURL: ep.BaseURL, Model: ep.Model}, nil
}

// ModelPath reports where the model assigned to a voice label ("tts", "speaker") is
// installed, for the in-binary voice modules. ok is false until the stack is up and a model
// is installed and assigned.
func (m *Module) ModelPath(ctx context.Context, kind string) (string, bool) {
	if m.stack == nil || m.stack.Manager == nil {
		return "", false
	}
	vm, ok := m.stack.Manager.ModelPath(ctx, kind)
	return vm.Path, ok
}

// LivePromptProvider is the prompt provider of the model on the live label: the installed
// model's own (set from its catalog entry at install), else its catalog entry's. "" when the
// live label has no installed model or the model names none (a hand-registered file); CC
// then needs llm.prompt_provider set (D11). This is how a fresh install talks without anyone
// choosing a provider.
func (m *Module) LivePromptProvider(ctx context.Context) string {
	return m.LiveModelTraits(ctx).PromptProvider
}

// LiveModel is the local model on the live label: its catalog id and its file's sha256, which a
// node adapter is trained on and bound to (SPEC-tuned-models.md TM6). Empty when the live label
// is remote or off, or its model is not an installed catalog model with a known sha.
func (m *Module) LiveModel(ctx context.Context) (catalogID, sha256 string) {
	if m.stack == nil || m.stack.Manager == nil || m.stack.Resolver == nil || m.settings == nil {
		return "", ""
	}
	if c, err := m.stack.Resolver.Source.Label(ctx, "live"); err != nil || c.Engine == engine.ModeRemote || c.Engine == engine.ModeOff {
		return "", ""
	}
	mod, err := m.stack.Manager.Store.Get(ctx, strings.TrimSpace(m.settings.String(ctx, "llm.live.model", settings.Scope{})))
	if err != nil || mod.CatalogID == "" || len(mod.Files) == 0 || mod.Files[0].SHA256 == "" {
		return "", ""
	}
	return mod.CatalogID, mod.Files[0].SHA256
}

// ModelTraits is what cc needs to know about the live model to resolve its auto settings.
type ModelTraits struct {
	// PromptProvider: see LivePromptProvider.
	PromptProvider string
	// ToolCalling is "native" (the model calls tools through the API), "text" (its template
	// renders no tools) or "" (unknown: no template found); ToolCallingFrom says how it was
	// decided ("remote", "template").
	ToolCalling, ToolCallingFrom string
	// Thinking: the model's template has the enable_thinking switch.
	Thinking bool
	// Local: the local engine serves the live label.
	Local bool
}

// templateTraits caches the traits read from a local model's chat template, per model ID and
// path: a template never changes for an installed file.
var templateTraits sync.Map // id+"\x00"+path -> ModelTraits

// LiveModelTraits reports the live label's model traits. A remote label calls tools natively, uses the Cloud prompt
// and has no thinking switch. A local model's come from the chat template llama-server
// renders with: the catalog entry's pinned one (--chat-template-file), else the one in the
// model's files (GGUF header, chat_template.jinja, tokenizer_config.json). The zero value
// when the live label has no model.
func (m *Module) LiveModelTraits(ctx context.Context) ModelTraits {
	if m.stack == nil || m.stack.Manager == nil || m.stack.Resolver == nil || m.settings == nil {
		return ModelTraits{}
	}
	// As LabelStates reports remote: engine=remote with a URL (without one it is not_configured).
	c, err := m.stack.Resolver.Source.Label(ctx, "live")
	if err != nil {
		return ModelTraits{}
	}
	switch c.Engine {
	case engine.ModeRemote:
		if c.RemoteURL == "" {
			return ModelTraits{}
		}
		// Cloud is cc's vendor-neutral built-in prompt for remote models (prompts.Cloud).
		return ModelTraits{PromptProvider: "Cloud", ToolCalling: "native", ToolCallingFrom: "remote"}
	case engine.ModeOff:
		return ModelTraits{}
	}
	id := strings.TrimSpace(m.settings.String(ctx, "llm.live.model", settings.Scope{}))
	if id == "" {
		return ModelTraits{}
	}
	mod, err := m.stack.Manager.Store.Get(ctx, id)
	if err != nil {
		// A model set by path: the installed model there, else the file or folder itself.
		if !filepath.IsAbs(id) {
			return ModelTraits{}
		}
		if mod, err = m.stack.Manager.Store.ByPath(ctx, id); err != nil {
			mod = models.Model{ID: id, Kind: engine.ModelLLM, Path: id}
		}
	}
	if mod.PromptProvider == "" && mod.Kind == engine.ModelLLM {
		// A model directory names its provider in its config.json (catalog GGUFs in their entry).
		mod.PromptProvider = models.InferDir(mod.Path).PromptProvider
	}
	e, inCatalog := models.CatalogEntry(mod.CatalogID)
	key := mod.ID + "\x00" + mod.Path
	var tr ModelTraits
	if v, ok := templateTraits.Load(key); ok {
		tr = v.(ModelTraits)
	} else if tr, err = readTemplateTraits(e, inCatalog, mod); err != nil {
		m.deps.Log.Debug("llm: no chat template for the live model", "model", mod.ID, "path", mod.Path, "err", err)
	} else {
		templateTraits.Store(key, tr)
	}
	tr.PromptProvider = mod.PromptProvider
	if tr.PromptProvider == "" && inCatalog {
		tr.PromptProvider = e.PromptProvider
	}
	return tr
}

// readTemplateTraits reads a local model's tool calling and thinking from its chat template
// (on an error, the traits of a model without one).
func readTemplateTraits(e models.Entry, inCatalog bool, mod models.Model) (ModelTraits, error) {
	tr := ModelTraits{Local: true}
	var tpl string
	var err error
	if inCatalog && e.ChatTemplate != "" {
		tpl, err = e.Template()
	} else {
		tpl, err = models.ModelChatTemplate(mod.Path)
	}
	if err != nil || tpl == "" {
		return tr, err
	}
	tr.ToolCalling, tr.ToolCallingFrom = "text", "template"
	if models.TemplateSupportsTools(tpl) {
		tr.ToolCalling = "native"
	}
	// A catalog entry without thinking (Gemma 4: enable_thinking through the kwargs only) never
	// gets the /think suffix, whatever its template mentions.
	tr.Thinking = models.TemplateHasThinking(tpl) && (!inCatalog || e.Thinking)
	return tr, nil
}

// LabelStates reports every label's state for the admin's setup state: the engine labels
// (live, background, embeddings, stt) as GET /v1/models/labels reports them (ready, degraded,
// remote, not_configured, a loading state, ...), the in-binary labels (tts, speaker, detector)
// as ready or not_configured, and ffmpeg (LabelFFmpeg). Nil without the local engine stack.
func (m *Module) LabelStates(ctx context.Context) map[string]string {
	if m.stack == nil || m.stack.Resolver == nil || m.stack.Manager == nil {
		return nil
	}
	out := map[string]string{}
	for _, ls := range m.stack.Resolver.Status(ctx) {
		out[ls.Label] = ls.State
	}
	for _, v := range m.stack.Manager.VoiceStatus(ctx) {
		switch v.Problem {
		case "":
			out[v.Label] = "ready"
		case "not configured":
			out[v.Label] = StateNotConfigured
		default:
			out[v.Label] = "error"
		}
	}
	// ffmpeg, which porch feed decodes cameras with (docs/cc/porch-feed.md D5), reports like a
	// label so the setup checklist shows it: ready, downloading, failed or not_configured.
	switch running, err := m.stack.Binaries.FetchState(engine.KindFFmpeg, engine.FlavourCPU); {
	case func() bool { _, ok := m.FFmpegPath(); return ok }():
		out[LabelFFmpeg] = "ready"
	case running:
		out[LabelFFmpeg] = "downloading"
	case err != nil:
		out[LabelFFmpeg] = "failed"
	default:
		out[LabelFFmpeg] = StateNotConfigured
	}
	return out
}

// BrainProblem is why the live label's remote brain refuses requests (N7); false while it
// answers, or when live runs on this computer.
func (m *Module) BrainProblem(context.Context) (BrainProblem, bool) {
	return m.Service().BrainProblem()
}

// BrainSwitchBack is background's engine to restore when live, switched to this computer "for
// now" (N7), goes back to its remote brain; "" when no such switch stands.
func (m *Module) BrainSwitchBack(ctx context.Context) string {
	return m.settings.String(ctx, engine.KeySwitchBack, settings.Scope{})
}

// LabelFFmpeg is ffmpeg's entry in LabelStates.
const LabelFFmpeg = "ffmpeg"

// SetupHardware is the summary the admin setup wizard's Hardware step starts from (AD3). The
// full view, with installed engine builds and running engines, is GET /v1/hardware.
type SetupHardware struct {
	Hardware engine.Hardware             `json:"hardware"`
	Proposal map[string]engine.Placement `json:"proposal"`
	// Flavours lists, per engine kind ("llama-server", "whisper-server"), the flavours this
	// platform has builds for: the only choices the step offers.
	Flavours map[string][]string `json:"flavours"`
}

// HardwareSummary returns the (cached) hardware detection with its proposal; ok is false
// without the local engine stack.
func (m *Module) HardwareSummary(ctx context.Context) (SetupHardware, bool) {
	if m.stack == nil || m.stack.Manager == nil {
		return SetupHardware{}, false
	}
	hw := engine.Hardware{Flavour: engine.FlavourCPU}
	if m.stack.Detector != nil {
		hw = m.stack.Detector.Hardware(ctx, false)
	}
	fl := map[string][]string{}
	for _, k := range engine.Kinds {
		f := []string{}
		if m.stack.Binaries != nil {
			f = append(f, engine.FlavoursFor(k, m.stack.Binaries.Platform)...)
		}
		fl[string(k)] = f
	}
	return SetupHardware{Hardware: hw, Proposal: engine.Propose(hw), Flavours: fl}, true
}

// SetupInstall is one model install as the admin setup summary reads it (AD3b).
type SetupInstall = models.Install

// RecentInstalls lists the latest model installs, newest first, for the admin's per-job setup
// summary: a label whose model is still downloading has no model yet, so its install is
// what says the job is under way. Nil without the local engine stack or on a read error.
func (m *Module) RecentInstalls(ctx context.Context) []SetupInstall {
	if m.stack == nil || m.stack.Manager == nil || m.stack.Manager.Store == nil {
		return nil
	}
	out, err := m.stack.Manager.Store.ListInstalls(ctx, 50)
	if err != nil {
		return nil
	}
	return out
}

// enforcesSchema reports whether ep holds an answer to a JSON schema (ResponseSchema): a local
// llama-server, or a remote that takes llama-server's controls (remote_thinking: another
// Jarvis server, which hands the schema to its own engine, or a llama-server). A Jarvis server
// from before the schema ignores the field. OpenAI, Anthropic and Gemini are left out: their
// own schema modes refuse this schema's optional fields.
func enforcesSchema(ep engine.Endpoint) bool {
	return ep.Grammar || (ep.Remote && ep.ThinkingControls && ep.API != engine.APIAnthropic)
}

// ChromiumPath is the Chromium Jarvis's own browser runs (docs/decisions/2026-12-14-server-browser.md):
// browser.chromium_path, else the installed chrome-headless-shell; false when there is neither.
func (m *Module) ChromiumPath() (string, bool) {
	if m.stack == nil || m.stack.Binaries == nil {
		return "", false
	}
	return m.stack.Binaries.Path(engine.KindChromium, engine.FlavourCPU)
}

// FetchChromium queues the chrome-headless-shell download (deduplicated; a no-op once it is
// installed or browser.chromium_path names one). A household switching the browser on calls it.
func (m *Module) FetchChromium(ctx context.Context) error {
	if _, ok := m.ChromiumPath(); ok {
		return nil
	}
	if m.stack == nil || m.stack.Binaries == nil || m.deps.Queue == nil {
		return errors.New("this server can't download engines")
	}
	if _, err := engine.AssetsFor(engine.KindChromium, m.stack.Binaries.Platform, engine.FlavourCPU); err != nil {
		return err
	}
	_, err := engine.EnqueueFetch(ctx, m.deps.Queue, engine.KindChromium, engine.FlavourCPU)
	return err
}

// FFmpegPath is the ffmpeg porch-feed decodes camera video with: cameras.ffmpeg_path, else the
// installed build; false when there is neither.
func (m *Module) FFmpegPath() (string, bool) {
	if m.stack == nil || m.stack.Binaries == nil {
		return "", false
	}
	return m.stack.Binaries.Path(engine.KindFFmpeg, engine.FlavourCPU)
}
