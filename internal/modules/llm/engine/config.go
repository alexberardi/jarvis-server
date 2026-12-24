package engine

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Labels (LD1). live and background are LLM labels; embeddings runs llama-server --embedding;
// stt runs whisper-server (D7). Track B forces any other requested model name to live. cloud is
// an optional remote-only LLM label that only features choosing it reach
// (decisions/2026-10-22-cloud-model-slot.md).
const (
	LabelLive       = "live"
	LabelBackground = "background"
	LabelEmbeddings = "embeddings"
	LabelSTT        = "stt"
	LabelCloud      = "cloud"
)

// Model kinds, as the model manager records them.
const (
	ModelLLM       = "llm"
	ModelMMProj    = "mmproj"
	ModelEmbedding = "embedding"
	ModelSTT       = "stt"
)

// Engine modes of a label (llm.<label>.engine).
const (
	ModeLocal  = "local"
	ModeRemote = "remote"
	ModeShared = "shared" // background only: use exactly the live label's engine
	ModeOff    = "off"
)

// LabelDef describes one label: its settings prefix, engine kind and what it runs.
type LabelDef struct {
	Name      string
	Prefix    string // settings key prefix, e.g. "llm.live"
	Kind      Kind
	ModelKind string
	// DefaultModel is used when the label names no model and this installed model exists.
	DefaultModel string
	Defaults     map[string]any // per-label setting defaults that differ from the common ones
	// RemoteOnly labels run no local engine: they have only the remote fields, and engine is
	// remote or off.
	RemoteOnly bool
}

// LabelDefs lists every label in display order.
var LabelDefs = []LabelDef{
	// Thinking defaults (llm.<label>.reasoning_budget, LD8) are request-path settings owned by
	// the llm module itself, not engine settings.
	{Name: LabelLive, Prefix: "llm.live", Kind: KindLlama, ModelKind: ModelLLM},
	{Name: LabelBackground, Prefix: "llm.background", Kind: KindLlama, ModelKind: ModelLLM},
	{Name: LabelEmbeddings, Prefix: "llm.embeddings", Kind: KindLlama, ModelKind: ModelEmbedding,
		DefaultModel: "all-minilm-l6-v2",
		Defaults:     map[string]any{"context": int64(512), "parallel": int64(4), "gpu_layers": int64(0)}},
	{Name: LabelSTT, Prefix: "stt", Kind: KindWhisper, ModelKind: ModelSTT},
	// Empty by default: nothing leaves the network until a superuser sets remote_url.
	{Name: LabelCloud, Prefix: "llm.cloud", Kind: KindLlama, ModelKind: ModelLLM, RemoteOnly: true,
		Defaults: map[string]any{"engine": ModeRemote}},
}

// LabelDefFor returns a label's definition.
func LabelDefFor(name string) (LabelDef, bool) {
	for _, d := range LabelDefs {
		if d.Name == name {
			return d, true
		}
	}
	return LabelDef{}, false
}

// field is one per-label setting.
type field struct {
	name string
	typ  settings.Type
	def  any
	desc string
	opts []any
	// only limits the field to labels of these model kinds (nil = all).
	only   []string
	secret bool
	// remote: the field also applies to a RemoteOnly label (which has no others).
	remote bool
}

var fields = []field{
	{name: "engine", typ: settings.String, def: ModeLocal, desc: "local (supervised engine), remote (OpenAI-compatible URL), shared (background: use live's engine) or off",
		opts: []any{ModeLocal, ModeRemote, ModeShared, ModeOff}, remote: true},
	{name: "model", typ: settings.String, def: "", desc: "Installed model id, or an absolute path to a model file"},
	{name: "mmproj", typ: settings.String, def: "", desc: "Vision projector: empty = the model's own if installed, \"none\" = no vision, or an installed id / absolute path",
		only: []string{ModelLLM}},
	{name: "context", typ: settings.Int, def: int64(0), desc: "Context size (-c, shared by the parallel slots); 0 = the model's catalog default",
		only: []string{ModelLLM, ModelEmbedding}, remote: true},
	{name: "parallel", typ: settings.Int, def: int64(1), desc: "Parallel request slots (-np)", only: []string{ModelLLM, ModelEmbedding}},
	{name: "gpu_backend", typ: settings.String, def: "auto", desc: "auto, cpu, cuda, rocm, vulkan or metal",
		opts: []any{"auto", "cpu", "cuda", "rocm", "vulkan", "metal"}},
	{name: "gpu_devices", typ: settings.String, def: "", desc: "Device indexes, e.g. \"1\" or \"0,1\"; empty = auto"},
	{name: "split_mode", typ: settings.String, def: "", desc: "Multi-GPU split: none, layer or row; empty = engine default",
		only: []string{ModelLLM, ModelEmbedding}},
	{name: "tensor_split", typ: settings.String, def: "", desc: "Per-device proportions, e.g. \"1,1\"", only: []string{ModelLLM, ModelEmbedding}},
	{name: "gpu_layers", typ: settings.Int, def: int64(999), desc: "Layers to offload (-ngl); 0 = CPU only. For stt, 0 disables the GPU"},
	{name: "kv_cache_type", typ: settings.String, def: "f16", desc: "KV cache type (f16, q8_0, q4_0)", only: []string{ModelLLM},
		opts: []any{"f16", "q8_0", "q4_0"}},
	{name: "gpu_memory_utilization", typ: settings.Float, def: float64(0),
		desc: "vLLM only: share of each GPU it preallocates (0.05-0.95); 0 = sized to the model at its context, leaving the rest to llama-server",
		only: []string{ModelLLM}},
	{name: "dir_engine", typ: settings.String, def: DirEngineAuto,
		desc: "Engine for a Hugging Face directory model: auto (MLX on Apple Silicon, vLLM on linux/amd64, else Transformers), mlx-lm, transformers or vllm",
		opts: []any{DirEngineAuto, string(KindMLX), string(KindTransformers), string(KindVLLM)}, only: []string{ModelLLM}},
	{name: "dtype", typ: settings.String, def: "auto",
		desc: "Transformers only: weights' precision (auto = as the model is stored, bfloat16, float16 or float32)",
		opts: []any{"auto", "bfloat16", "float16", "float32"}, only: []string{ModelLLM}},
	{name: "quantization", typ: settings.String, def: "none",
		desc: "Transformers on CUDA only: load the weights quantized by bitsandbytes (none, bnb-4bit or bnb-8bit)",
		opts: []any{"none", "bnb-4bit", "bnb-8bit"}, only: []string{ModelLLM}},
	{name: "flash_attn", typ: settings.String, def: "auto", desc: "Flash attention: auto, on or off", opts: []any{"auto", "on", "off"}},
	{name: "fold_system_messages", typ: settings.String, def: FoldAuto,
		desc: "Fold later system messages into the user turn, for chat templates that reject them (Qwen 3.5, 3.8): auto = as the model's catalog entry says (never for remote), on or off",
		opts: []any{FoldAuto, FoldOn, FoldOff}, only: []string{ModelLLM}, remote: true},
	{name: "extra_args", typ: settings.String, def: "", desc: "Extra engine flags (shell-quoted); a --chat-template-file here overrides the model's pinned template"},
	{name: "remote_url", typ: settings.String, def: "", desc: "Remote base URL, e.g. https://api.openai.com/v1 (OpenAI-compatible), https://api.anthropic.com or https://generativelanguage.googleapis.com (Gemini)",
		only: []string{ModelLLM, ModelEmbedding, ModelSTT}, remote: true},
	{name: "remote_api", typ: settings.String, def: APIAuto,
		desc: "API the remote endpoint speaks: auto (anthropic for api.anthropic.com, else openai), openai (/chat/completions) or anthropic (the Messages API; chat only, no embeddings)",
		opts: []any{APIAuto, APIOpenAI, APIAnthropic}, only: []string{ModelLLM, ModelEmbedding, ModelSTT}, remote: true},
	{name: "remote_model", typ: settings.String, def: "", desc: "Model name sent to the remote endpoint", only: []string{ModelLLM, ModelEmbedding, ModelSTT}, remote: true},
	{name: "remote_api_key", typ: settings.String, def: "", desc: "API key for the remote endpoint", secret: true,
		only: []string{ModelLLM, ModelEmbedding, ModelSTT}, remote: true},
	{name: "remote_app_id", typ: settings.String, def: "",
		desc: "For a remote that is another jarvisd: the app id its key belongs to (sent as X-Jarvis-App-Id/Key instead of a bearer token)",
		only: []string{ModelLLM, ModelEmbedding}, remote: true},
	{name: "remote_timeout_ms", typ: settings.Int, def: int64(8000),
		desc: "How long one remote transcription may take, in milliseconds (a voice turn can't wait long)", only: []string{ModelSTT}},
	{name: "fallback", typ: settings.String, def: FallbackOff,
		desc: "When the remote speech-to-text fails (down, timeout, rate limit, refused key): off (the turn fails) or cpu (the same clip goes to a local whisper-server on CPU, " +
			"with the model set here: install one from the Models page; nothing is downloaded for you)",
		opts: []any{FallbackOff, FallbackCPU}, only: []string{ModelSTT}},
	{name: "remote_vision", typ: settings.Bool, def: false, desc: "Whether the remote model accepts images", only: []string{ModelLLM}, remote: true},
	{name: "remote_thinking", typ: settings.Bool, def: false,
		desc: "Whether the remote endpoint takes llama-server's thinking controls (another Jarvis server or a llama-server): " +
			"a feature can then turn the model's thinking on or off. Leave off for OpenAI, Anthropic and Gemini, which refuse them",
		only: []string{ModelLLM}, remote: true},
}

// sttFields overrides a field's description, options and default on the stt label, whose
// remote endpoint transcribes audio rather than chatting (docs/llm/07-remote-speech.md §2).
var sttFields = map[string]field{
	"engine": {desc: "local (supervised whisper-server), remote (a speech-to-text API, OpenAI-compatible or ElevenLabs: every voice turn's audio leaves the house, " +
		"twice for a wake turn; speaker recognition stays local) or off",
		opts: []any{ModeLocal, ModeRemote, ModeOff}},
	"remote_url": {desc: "Remote speech-to-text base URL: https://api.openai.com/v1 (OpenAI), https://api.groq.com/openai/v1 (Groq), " +
		"https://api.elevenlabs.io (ElevenLabs, with remote_api elevenlabs), or any server with /audio/transcriptions (speaches, LocalAI)"},
	// No auto-detect for stt: the Anthropic API has no speech-to-text.
	"remote_api": {desc: "API the remote speech-to-text endpoint speaks: openai (multipart /audio/transcriptions) or " +
		"elevenlabs (multipart /v1/speech-to-text, key in xi-api-key)",
		opts: []any{APIOpenAI, APIElevenLabs}, def: APIOpenAI},
	"remote_model": {desc: "Transcription model sent to the remote endpoint, e.g. gpt-transcribe (OpenAI), whisper-large-v3-turbo (Groq) or scribe_v2 (ElevenLabs)"},
}

func (f field) appliesTo(d LabelDef) bool {
	if d.RemoteOnly {
		return f.remote
	}
	if f.name == "engine" && d.ModelKind == ModelSTT {
		return true
	}
	if len(f.only) == 0 {
		return true
	}
	for _, k := range f.only {
		if k == d.ModelKind {
			return true
		}
	}
	return false
}

// Values of llm.<label>.fold_system_messages (ID12).
const (
	FoldAuto = "auto"
	FoldOn   = "on"
	FoldOff  = "off"
)

// Values of llm.<label>.remote_api: the dialect a remote endpoint speaks.
const (
	APIAuto      = "auto"
	APIOpenAI    = "openai"
	APIAnthropic = "anthropic"
	// APIElevenLabs is the stt label's only: ElevenLabs' own speech-to-text API.
	APIElevenLabs = "elevenlabs"
)

// Values of llm.stt.fallback (the same as fallback.ModeOff, fallback.ModeCPU).
const (
	FallbackOff = "off"
	FallbackCPU = "cpu"
)

// anthropicHost is the Anthropic API's host; remote_api=auto picks the Messages API for it.
const anthropicHost = "api.anthropic.com"

// googleHost is the Gemini API's host. It is spoken to through its OpenAI-compatible
// layer at googleOpenAIPath, which NormalizeBaseURL fills in for a bare host.
const (
	googleHost       = "generativelanguage.googleapis.com"
	googleOpenAIPath = "/v1beta/openai"
)

// RemoteAPI resolves a remote_api setting against the remote URL: auto (or anything
// unrecognised) is anthropic when the URL's host is api.anthropic.com, otherwise openai.
func RemoteAPI(mode, remoteURL string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case APIOpenAI:
		return APIOpenAI
	case APIAnthropic:
		return APIAnthropic
	}
	u := strings.TrimSpace(remoteURL)
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	if pu, err := url.Parse(u); err == nil && strings.EqualFold(pu.Hostname(), anthropicHost) {
		return APIAnthropic
	}
	return APIOpenAI
}

// Global setting keys owned by this package.
const (
	KeySwitchBack      = "llm.live.switch_back"
	KeyHFToken         = "llm.hf_token"
	KeyHFEndpoint      = "llm.hf_endpoint"
	KeyLlamaBaseURL    = "llm.engine_base_url"
	KeyWhisperBaseURL  = "stt.engine_base_url"
	KeyLlamaEnginePath = "llm.engine_path"
	KeyWhisperPath     = "stt.engine_path"
)

// BaseURLKey and PathKey name a kind's release-URL and binary-override settings; "" for a
// kind that has none (uv and the Python engines download from their pinned defaults).
func BaseURLKey(k Kind) string {
	switch k {
	case KindLlama:
		return KeyLlamaBaseURL
	case KindWhisper:
		return KeyWhisperBaseURL
	case KindFFmpeg:
		return KeyFFmpegBaseURL
	case KindChromium:
		return KeyChromiumBaseURL
	}
	return ""
}

func PathKey(k Kind) string {
	switch k {
	case KindLlama:
		return KeyLlamaEnginePath
	case KindWhisper:
		return KeyWhisperPath
	case KindFFmpeg:
		return KeyFFmpegPath
	case KindChromium:
		return KeyChromiumPath
	}
	return ""
}

// SettingDefinitions returns every setting this package and the model manager read. The llm
// module passes them to settings.New together with its own; all are requires_reload, and a
// change takes effect on the resolver's next pass (no process restart).
func SettingDefinitions() []settings.Definition {
	var out []settings.Definition
	for _, d := range LabelDefs {
		cat := "engine." + d.Name
		for _, f := range fields {
			if !f.appliesTo(d) {
				continue
			}
			def := f.def
			if v, ok := d.Defaults[f.name]; ok {
				def = v
			}
			opts := f.opts
			if f.name == "engine" && d.Name != LabelBackground {
				opts = []any{ModeLocal, ModeRemote, ModeOff}
				if d.RemoteOnly {
					opts = []any{ModeRemote, ModeOff}
				}
			}
			desc := f.desc
			if o, ok := sttFields[f.name]; ok && d.Kind == KindWhisper {
				if o.desc != "" {
					desc = o.desc
				}
				if o.opts != nil {
					opts = o.opts
				}
				if o.def != nil {
					def = o.def
				}
			}
			out = append(out, settings.Definition{
				Key: d.Prefix + "." + f.name, Category: cat, Screen: settings.ScreenBrain, Type: f.typ, Default: def,
				Description: desc, RequiresReload: true, IsSecret: f.secret, Options: opts,
			})
		}
	}
	out = append(out,
		// "Switch to this computer for now" (SIMPLE-SETUP N7): live's remote_* settings stay, so
		// switching back is live engine=remote and background's engine as it was.
		settings.Definition{Key: KeySwitchBack, Category: "engine." + LabelLive, Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "While live runs here for now: the background engine to restore when it switches back to its remote brain; empty: not a temporary switch",
			Options:     []any{"", ModeLocal, ModeRemote, ModeShared, ModeOff}},
		settings.Definition{Key: KeyHFToken, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "Hugging Face token for gated repos", IsSecret: true, EnvFallback: "HF_TOKEN"},
		settings.Definition{Key: KeyHFEndpoint, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "https://huggingface.co",
			Description: "Hugging Face endpoint (mirror)", EnvFallback: "HF_ENDPOINT"},
		settings.Definition{Key: KeyLlamaBaseURL, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: Releases[KindLlama].DefaultBaseURL,
			Description: "llama.cpp release download base URL"},
		settings.Definition{Key: KeyWhisperBaseURL, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: Releases[KindWhisper].DefaultBaseURL,
			Description: "whisper.cpp release download base URL"},
		settings.Definition{Key: KeyLlamaEnginePath, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "Use this llama-server binary instead of a downloaded build", RequiresReload: true},
		settings.Definition{Key: KeyWhisperPath, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "Use this whisper-server binary instead of a downloaded build (e.g. Homebrew's on macOS)", RequiresReload: true},
		settings.Definition{Key: KeyFFmpegBaseURL, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: Releases[KindFFmpeg].DefaultBaseURL,
			Description: "Camera video decoder (ffmpeg) release download base URL"},
		settings.Definition{Key: KeyFFmpegPath, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "Use this ffmpeg binary to decode camera video instead of the downloaded build"},
		settings.Definition{Key: KeyChromiumBaseURL, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: Releases[KindChromium].DefaultBaseURL,
			Description: "Jarvis's own browser (chrome-headless-shell) download base URL"},
		settings.Definition{Key: KeyChromiumPath, Category: "engine.downloads", Screen: settings.ScreenBrain, Type: settings.String, Default: "",
			Description: "Use this Chromium or chrome-headless-shell for Jarvis's own browser instead of the downloaded build"},
	)
	return out
}

// LabelConfig is one label's effective configuration.
type LabelConfig struct {
	Label     string `json:"label"`
	Kind      Kind   `json:"kind"`
	ModelKind string `json:"model_kind"`
	Engine    string `json:"engine"`
	// SharedWith names the label whose engine this one uses (engine=shared).
	SharedWith string `json:"shared_with,omitempty"`

	Model      string `json:"model"`
	ModelPath  string `json:"model_path"`
	MMProj     string `json:"mmproj"`
	MMProjPath string `json:"mmproj_path"`

	Context     int    `json:"context"`
	Parallel    int    `json:"parallel"`
	GPUBackend  string `json:"gpu_backend"`
	GPUDevices  string `json:"gpu_devices"`
	SplitMode   string `json:"split_mode"`
	TensorSplit string `json:"tensor_split"`
	GPULayers   int    `json:"gpu_layers"`
	KVCacheType string `json:"kv_cache_type"`
	FlashAttn   string `json:"flash_attn"`
	// GPUMemory is gpu_memory_utilization (vLLM; 0 = sized to the model, VLLMGPUMemory).
	GPUMemory float64 `json:"gpu_memory_utilization"`
	// DirEngine is dir_engine: the engine for a directory model (DirEngine; "auto" = the platform's).
	DirEngine string `json:"dir_engine"`
	// DType and Quantization are dtype and quantization (Transformers).
	DType        string `json:"dtype"`
	Quantization string `json:"quantization"`
	ExtraArgs    string `json:"extra_args"`
	Embedding    bool   `json:"embedding"`
	// ChatTemplate is the model's pinned chat template (from its catalog entry), which the
	// engine is launched with instead of the GGUF's own; "" = the GGUF's (ID12).
	ChatTemplate string `json:"-"`
	// TemplateKwargs is the JSON object of chat template defaults the engine is launched with
	// (--chat-template-kwargs), from the model's catalog entry; "" = none.
	TemplateKwargs string `json:"-"`
	// FoldMode is the fold_system_messages setting (auto, on, off; ID12) and
	// FoldSystemMessages its effect: requests are folded for a strict chat template (auto = the
	// model's catalog flag, never for remote).
	FoldMode           string `json:"fold_system_messages"`
	FoldSystemMessages bool   `json:"fold_system_messages_effective"`
	// Adapters are the nodes' LoRA adapters trained on this model's file (SettingsSource.Adapters):
	// a llama-server engine loads them all, applied per request by node (tuned-models §5 B.6).
	Adapters []Adapter `json:"adapters,omitempty"`

	RemoteURL    string `json:"remote_url"`
	RemoteModel  string `json:"remote_model"`
	RemoteAPIKey string `json:"-"`
	RemoteAppID  string `json:"remote_app_id,omitempty"`
	RemoteVision bool   `json:"remote_vision"`
	// RemoteThinking: the remote takes llama-server's thinking controls (remote_thinking).
	RemoteThinking bool `json:"remote_thinking"`
	// RemoteAPIMode is the remote_api setting (auto, openai, anthropic) and RemoteAPI its
	// effect for RemoteURL (openai or anthropic).
	RemoteAPIMode string `json:"remote_api"`
	RemoteAPI     string `json:"remote_api_effective"`
	// RemoteTimeoutMS bounds one remote request (remote_timeout_ms, stt only; 0 = none).
	RemoteTimeoutMS int `json:"remote_timeout_ms"`
	// Fallback is what a remote stt label does when the provider fails (fallback, stt only):
	// FallbackOff or FallbackCPU (ResolveCPU).
	Fallback string `json:"fallback,omitempty"`

	// Problem says why the label can't run as configured (missing model file, …).
	Problem string `json:"problem,omitempty"`
	// Note is something to know that isn't a problem (a Python engine runs text-only).
	Note string `json:"note,omitempty"`
}

// ModelInfo is what the model manager knows about an installed model.
type ModelInfo struct {
	ID   string
	Kind string
	// Path is the model's file, or its directory for a Hugging Face layout model.
	Path string
	// Engine is the engine kind that runs the model; "" = by its format (a GGUF file runs on
	// llama-server, a directory on the host's Python engine, DirEngine).
	Engine         Kind
	MMProjID       string // the model's own projector, when installed with one
	ContextDefault int
	// ChatTemplate and FoldSystemMessages come from the model's catalog entry (ID12).
	ChatTemplate       string
	FoldSystemMessages bool
	// TemplateKwargs is the entry's chat_template_kwargs launch default ("" = none).
	TemplateKwargs string
	// SHA256 is the model file's digest ("" when unknown): node adapters are bound to it.
	SHA256 string
}

// ErrModelNotFound is returned by a ModelLookup for an unknown or not-ready id.
var ErrModelNotFound = errors.New("model not installed")

// ModelLookup resolves installed model ids (the model manager's store).
type ModelLookup interface {
	LookupModel(ctx context.Context, id string) (ModelInfo, error)
}

// PathLookup is an optional ModelLookup extension: the traits of a model given by absolute
// path (an installed model's, or a model directory's own); false = none known.
type PathLookup interface {
	LookupPath(ctx context.Context, path string) (ModelInfo, bool)
}

// ConfigSource yields label configurations.
type ConfigSource interface {
	Label(ctx context.Context, label string) (LabelConfig, error)
}

// SettingsSource reads label configuration from the llm module's settings.
type SettingsSource struct {
	Settings *settings.Service
	Models   ModelLookup
	// Platform is the host's, for picking a model directory's engine; zero = Host().
	Platform Platform
	// Adapters lists the node adapters trained on the model file with this sha256, ordered by
	// node; nil = none.
	Adapters func(ctx context.Context, baseSHA256 string) []Adapter
}

// Adapter is one node's LoRA adapter (a GGUF LoRA file) for the model it was trained on.
type Adapter struct {
	NodeID string `json:"node_id"`
	Path   string `json:"path"`
}

// ErrUnknownLabel is returned for a label that isn't in LabelDefs.
var ErrUnknownLabel = errors.New("unknown label")

func (s SettingsSource) str(ctx context.Context, k string) string {
	return strings.TrimSpace(s.Settings.String(ctx, k, settings.Scope{}))
}

func (s SettingsSource) num(ctx context.Context, k string) int {
	return int(s.Settings.Int(ctx, k, settings.Scope{}))
}

// LocalSource is an optional ConfigSource extension: a label's configuration as if its engine
// were local (its model resolved), whatever the engine setting says. ResolveCPU reads it for a
// remote stt label's CPU fallback; without it, Label's config is used with engine=local.
type LocalSource interface {
	LocalLabel(ctx context.Context, label string) (LabelConfig, error)
}

// Label resolves one label.
func (s SettingsSource) Label(ctx context.Context, label string) (LabelConfig, error) {
	return s.label(ctx, label, false)
}

// LocalLabel resolves one label as if engine=local (LocalSource).
func (s SettingsSource) LocalLabel(ctx context.Context, label string) (LabelConfig, error) {
	return s.label(ctx, label, true)
}

func (s SettingsSource) label(ctx context.Context, label string, forceLocal bool) (LabelConfig, error) {
	d, ok := LabelDefFor(label)
	if !ok {
		return LabelConfig{}, fmt.Errorf("%w %q", ErrUnknownLabel, label)
	}
	p := d.Prefix + "."
	has := func(name string) bool { _, ok := s.Settings.Definition(p + name); return ok }
	str := func(name string) string {
		if !has(name) {
			return ""
		}
		return s.str(ctx, p+name)
	}
	num := func(name string) int {
		if !has(name) {
			return 0
		}
		return s.num(ctx, p+name)
	}
	c := LabelConfig{
		Label: label, Kind: d.Kind, ModelKind: d.ModelKind, Engine: strings.ToLower(str("engine")),
		Model: str("model"), MMProj: str("mmproj"),
		Context: num("context"), Parallel: num("parallel"),
		GPUBackend: strings.ToLower(str("gpu_backend")), GPUDevices: str("gpu_devices"),
		SplitMode: str("split_mode"), TensorSplit: str("tensor_split"), GPULayers: num("gpu_layers"),
		KVCacheType: str("kv_cache_type"), FlashAttn: str("flash_attn"),
		ExtraArgs: str("extra_args"), Embedding: d.ModelKind == ModelEmbedding,
		DirEngine: strings.ToLower(str("dir_engine")), DType: strings.ToLower(str("dtype")),
		Quantization: strings.ToLower(str("quantization")),
		RemoteURL:    str("remote_url"), RemoteModel: str("remote_model"), RemoteAPIKey: str("remote_api_key"),
		RemoteAppID: str("remote_app_id"),
	}
	if has("gpu_memory_utilization") {
		c.GPUMemory = s.Settings.Float(ctx, p+"gpu_memory_utilization", settings.Scope{})
	}
	c.RemoteAPIMode = strings.ToLower(str("remote_api"))
	c.RemoteAPI = RemoteAPI(c.RemoteAPIMode, c.RemoteURL)
	if d.Kind == KindWhisper {
		// stt speaks openai or elevenlabs (no auto-detect: the Anthropic API has no speech-to-text).
		c.RemoteAPI = APIOpenAI
		if c.RemoteAPIMode == APIElevenLabs {
			c.RemoteAPI = APIElevenLabs
		}
	}
	c.RemoteTimeoutMS = num("remote_timeout_ms")
	c.Fallback = strings.ToLower(str("fallback"))
	if has("remote_thinking") {
		c.RemoteThinking = s.Settings.Bool(ctx, p+"remote_thinking", settings.Scope{})
	}
	if has("remote_vision") {
		c.RemoteVision = s.Settings.Bool(ctx, p+"remote_vision", settings.Scope{})
	}
	c.FoldMode = strings.ToLower(str("fold_system_messages"))
	c.FoldSystemMessages = c.FoldMode == FoldOn
	if c.Engine == "" {
		c.Engine = ModeLocal
	}
	if d.RemoteOnly && c.Engine != ModeOff {
		c.Engine = ModeRemote
	}
	if forceLocal {
		c.Engine = ModeLocal
	}
	if c.Engine == ModeShared {
		if label != LabelBackground {
			c.Problem = "engine=shared is only valid for the background label"
			return c, nil
		}
		live, err := s.Label(ctx, LabelLive)
		if err != nil {
			return c, err
		}
		live.Label = label
		live.SharedWith = LabelLive
		return live, nil
	}
	if c.Engine != ModeLocal {
		return c, nil
	}
	s.resolveModels(ctx, d, &c, c.FoldMode != FoldOn && c.FoldMode != FoldOff)
	return c, nil
}

// engineFor is the engine kind of an LLM label's model: the model's own, else by its format
// ("" = the label's default, llama-server).
func (s SettingsSource) engineFor(info ModelInfo, dirEngine string) (Kind, error) {
	if info.Engine != "" {
		return info.Engine, nil
	}
	st, err := os.Stat(info.Path)
	if err != nil || !st.IsDir() {
		return "", nil
	}
	p := s.Platform
	if p == (Platform{}) {
		p = Host()
	}
	return DirEngine(p, dirEngine)
}

// resolveModels fills in the model and projector paths; autoFold takes the fold flag from
// the model's catalog entry.
func (s SettingsSource) resolveModels(ctx context.Context, d LabelDef, c *LabelConfig, autoFold bool) {
	ref := c.Model
	if ref == "" && d.DefaultModel != "" && s.Models != nil {
		if _, err := s.Models.LookupModel(ctx, d.DefaultModel); err == nil {
			ref = d.DefaultModel
			c.Model = ref
		}
	}
	if ref == "" {
		return
	}
	var info ModelInfo
	if filepath.IsAbs(ref) {
		if _, err := os.Stat(ref); err != nil {
			c.Problem = fmt.Sprintf("model file %s: %v", ref, err)
			return
		}
		info = ModelInfo{ID: ref, Path: ref}
		if pl, ok := s.Models.(PathLookup); ok {
			if i, ok := pl.LookupPath(ctx, ref); ok {
				info.Engine, info.ContextDefault, info.FoldSystemMessages = i.Engine, i.ContextDefault, i.FoldSystemMessages
				info.MMProjID, info.ChatTemplate, info.TemplateKwargs = i.MMProjID, i.ChatTemplate, i.TemplateKwargs
			}
		}
	} else {
		if s.Models == nil {
			c.Problem = "model " + ref + " is not installed"
			return
		}
		var err error
		info, err = s.Models.LookupModel(ctx, ref)
		if err != nil {
			c.Problem = fmt.Sprintf("model %s: %v", ref, err)
			return
		}
	}
	c.ModelPath = info.Path
	if d.ModelKind == ModelLLM {
		k, err := s.engineFor(info, c.DirEngine)
		if err != nil {
			c.Problem = fmt.Sprintf("model %s: %v", ref, err)
			return
		}
		if k != "" {
			c.Kind = k
		}
	}
	_, py := c.Kind.Python()
	if d.ModelKind == ModelLLM {
		if !py {
			// A Python engine reads the template from the model directory.
			c.ChatTemplate, c.TemplateKwargs = info.ChatTemplate, info.TemplateKwargs
			if s.Adapters != nil && info.SHA256 != "" {
				// An adapter trained on another file is never loaded: it would apply its
				// deltas to weights it wasn't trained on (TM6).
				c.Adapters = s.Adapters(ctx, info.SHA256)
			}
		}
		if autoFold {
			c.FoldSystemMessages = info.FoldSystemMessages
		}
	}
	if c.Context == 0 && d.ModelKind != ModelSTT {
		c.Context = info.ContextDefault
		if c.Context == 0 {
			c.Context = 8192
		}
	}
	if d.ModelKind != ModelLLM || py {
		// No projector: a Python engine takes none.
		if py && d.ModelKind == ModelLLM {
			c.Note = fmt.Sprintf("%s runs this model text-only: vision is off for this label", c.Kind)
		}
		c.MMProj = ""
		return
	}
	switch strings.ToLower(c.MMProj) {
	case "none", "off":
		c.MMProj = ""
		return
	case "":
		c.MMProj = info.MMProjID
	}
	if c.MMProj == "" {
		return
	}
	if filepath.IsAbs(c.MMProj) {
		if _, err := os.Stat(c.MMProj); err != nil {
			c.Problem = fmt.Sprintf("mmproj file %s: %v", c.MMProj, err)
			return
		}
		c.MMProjPath = c.MMProj
		return
	}
	mi, err := s.Models.LookupModel(ctx, c.MMProj)
	if err != nil {
		if info.MMProjID == c.MMProj {
			// The model's own projector isn't installed (yet): run text-only.
			c.MMProj = ""
			return
		}
		c.Problem = fmt.Sprintf("mmproj %s: %v", c.MMProj, err)
		return
	}
	c.MMProjPath = mi.Path
}
