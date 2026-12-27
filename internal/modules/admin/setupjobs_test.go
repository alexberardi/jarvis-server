package admin

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	llmmod "github.com/alexberardi/jarvis-server/internal/modules/llm"
	ttsmod "github.com/alexberardi/jarvis-server/internal/modules/tts"
	"github.com/alexberardi/jarvis-server/internal/platform/db"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

func jobByID(t *testing.T, jobs []JobSummary, id string) JobSummary {
	t.Helper()
	for _, j := range jobs {
		if j.Job == id {
			return j
		}
	}
	t.Fatalf("no job %s in %+v", id, jobs)
	return JobSummary{}
}

func TestSummarizeJobs(t *testing.T) {
	labels := map[string]string{
		"live": "starting", "background": "starting", "stt": "not_configured", "tts": "ready",
		"speaker": "not_configured", "embeddings": "no_engine_build", "ffmpeg": "downloading", "detector": "ready",
	}
	installs := []llmmod.SetupInstall{ // newest first
		{ID: 9, ModelID: "eres2net", Assign: []string{"speaker"}, State: "failed", Error: "sha256 mismatch"},
		{ID: 8, ModelID: "whisper-base.en", Assign: []string{"stt"}, State: "queued", BytesTotal: 10},
		{ID: 7, ModelID: "whisper-small.en", Assign: []string{"stt"}, State: "failed"},
		{ID: 6, ModelID: "qwen3-4b", Assign: []string{"live", "background"}, State: "done"},
	}
	jobs := summarizeJobs(labels, installs)
	if len(jobs) != 7 || jobs[0].Job != "llm" || jobs[4].Job != "memory" || jobs[5].Job != "cameras" || jobs[6].Job != "detection" {
		t.Fatalf("order: %+v", jobs)
	}
	for id, want := range map[string]string{
		"llm": JobLoading, "stt": JobDownloading, "voice": JobReady, "speaker": JobFailed, "memory": JobFailed,
		"cameras": JobDownloading, "detection": JobReady, // ffmpeg downloads as an engine, with no install
	} {
		if got := jobByID(t, jobs, id); got.State != want {
			t.Errorf("%s: %s, want %s (%+v)", id, got.State, want, got)
		}
	}
	if j := jobByID(t, jobs, "stt"); j.Install == nil || j.Install.ID != 8 || !j.Required {
		t.Errorf("stt waits on the active install: %+v", j)
	}
	if j := jobByID(t, jobs, "speaker"); j.Install == nil || j.Install.Error != "sha256 mismatch" || j.Required {
		t.Errorf("speaker reports its failed install: %+v", j)
	}
	if j := jobByID(t, jobs, "llm"); len(j.Labels) != 2 || j.Labels[1] != "background" {
		t.Errorf("llm labels: %+v", j)
	}

	// Nothing at all: every job missing, a cancelled install doesn't count.
	jobs = summarizeJobs(nil, []llmmod.SetupInstall{{ID: 1, Assign: []string{"tts"}, State: "cancelled"}})
	for _, j := range jobs {
		if j.State != JobMissing || j.LabelState != llmmod.StateNotConfigured {
			t.Errorf("empty: %+v", j)
		}
	}
	// A model refused for a lost GPU needs the operator (a reboot), not patience.
	if j := summarizeJobs(map[string]string{"live": llmmod.StateGPUUnavailable}, nil)[0]; j.State != JobFailed {
		t.Errorf("gpu_unavailable: %+v", j)
	}
	// Remote and degraded count as ready.
	if j := summarizeJobs(map[string]string{"live": "remote"}, nil)[0]; j.State != JobReady {
		t.Errorf("remote: %+v", j)
	}
	// A local download for a label the cloud still answers ("Switch to this computer for now"):
	// still ready, but the install rides along so the brain-down banner can show its progress.
	j := summarizeJobs(map[string]string{"live": "remote"},
		[]llmmod.SetupInstall{{ID: 3, Assign: []string{"live"}, State: "running", BytesDone: 1, BytesTotal: 10}})[0]
	if j.State != JobReady || j.Install == nil || j.Install.ID != 3 {
		t.Errorf("remote with a download: %+v", j)
	}
}

func TestSetupStepFromJobs(t *testing.T) {
	missing := summarizeJobs(nil, nil)
	if s := setupStep(false, "", missing); s != "brain" {
		t.Errorf("fresh: %q", s)
	}
	if s := setupStep(true, "brain", missing); s != "" {
		t.Errorf("completed: %q", s)
	}
	if s := setupStep(false, "home", missing); s != "home" {
		t.Errorf("saved: %q", s)
	}
	if s := setupStep(false, "can", missing); s != "can" {
		t.Errorf("saved can: %q", s)
	}
	if s := setupStep(false, "hi", missing); s != "hi" {
		t.Errorf("saved hi: %q", s)
	}
	if s := setupStep(false, "agent", missing); s != "agent" {
		t.Errorf("saved agent: %q", s)
	}
	// The twelve-step wizard's ids (S4 replaced them): ignored, derived again.
	for _, old := range []string{"hardware", "llm", "memory", "privacy", "computer", "models"} {
		if s := setupStep(false, old, missing); s != "brain" {
			t.Errorf("stale saved %q: %q", old, s)
		}
	}
	// A brain is chosen (running, loading or downloading): Your home is next.
	jobs := summarizeJobs(map[string]string{"live": "remote"}, nil)
	if s := setupStep(false, "", jobs); s != "home" {
		t.Errorf("brain chosen: %q", s)
	}
	jobs = summarizeJobs(nil, []llmmod.SetupInstall{{Assign: []string{"live"}, State: "running"}})
	if s := setupStep(false, "", jobs); s != "home" {
		t.Errorf("brain downloading: %q", s)
	}
}

type fakeSpeech struct {
	err        error
	voice, txt string
}

func (f *fakeSpeech) Sample(_ context.Context, voice, text string) ([]byte, error) {
	f.voice, f.txt = voice, text
	if f.err != nil {
		return nil, f.err
	}
	return []byte("RIFF....WAVE"), nil
}

func TestVoiceBFF(t *testing.T) {
	e := newBFF(t)
	// No tts settings source: the default voice is current.
	out := decode(t, send(e.mux, "GET", "/api/tts/voices", "", root...))
	if out["current"] != ttsmod.DefaultVoice || out["default"] != ttsmod.DefaultVoice ||
		len(out["voices"].([]any)) != len(ttsmod.Voices()) {
		t.Fatalf("voices: %v", out)
	}
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "tts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ttsSet := newSettings(t, d, "tts", []settings.Definition{
		{Key: "tts.kokoro_voice", Category: "tts", Type: settings.String, Default: ttsmod.DefaultVoice},
	})
	if err := ttsSet.Set(context.Background(), "tts.kokoro_voice", "af_heart", settings.Scope{}); err != nil {
		t.Fatal(err)
	}
	e.m.SettingsSources = append(e.m.SettingsSources, fakeSettings{"tts", ttsSet})
	if out := decode(t, send(e.mux, "GET", "/api/tts/voices", "", root...)); out["current"] != "af_heart" {
		t.Fatalf("current: %v", out)
	}
	if w := send(e.mux, "GET", "/api/tts/voices", ""); w.Code != 401 {
		t.Fatalf("anonymous voices: %d", w.Code)
	}

	hdr := append([]string{"Content-Type", "application/json"}, root...)
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"bm_george"}`, hdr...); w.Code != 503 {
		t.Fatalf("no tts: %d", w.Code)
	}
	sp := &fakeSpeech{}
	e.m.TTS = sp
	w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"BM_George"}`, hdr...)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || sp.voice != "bm_george" || sp.txt != SampleText {
		t.Fatalf("sample: %d %q %+v", w.Code, w.Header().Get("Content-Type"), sp)
	}
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"af_heart","text":"Testing"}`, hdr...); w.Code != 200 || sp.txt != "Testing" {
		t.Fatalf("text: %d %+v", w.Code, sp)
	}
	for _, body := range []string{`{"voice":"nobody"}`, `{}`, `{"voice":"af_heart","text":"` + string(make([]byte, 201)) + `"}`} {
		if w := send(e.mux, "POST", "/api/tts/sample", body, hdr...); w.Code != 422 && w.Code != 400 {
			t.Errorf("%.40s: %d", body, w.Code)
		}
	}
	sp.err = ttsmod.ErrNotInstalled
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"af_heart"}`, hdr...); w.Code != 409 {
		t.Fatalf("not installed: %d", w.Code)
	}
	sp.err = errors.New("boom")
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"af_heart"}`, hdr...); w.Code != 500 {
		t.Fatalf("failed: %d", w.Code)
	}
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"af_heart"}`, "Content-Type", "application/json"); w.Code != 401 {
		t.Fatalf("anonymous sample: %d", w.Code)
	}
}

// listingSpeech is a tts module with a remote provider's voices.
type listingSpeech struct {
	fakeSpeech
	choices ttsmod.VoiceChoices
}

func (l *listingSpeech) VoiceChoices(context.Context) ttsmod.VoiceChoices { return l.choices }

func TestVoiceBFFRemoteProvider(t *testing.T) {
	e := newBFF(t)
	sp := &listingSpeech{choices: ttsmod.VoiceChoices{Provider: "remote", Voices: []string{"marin", "Coral"},
		Current: "marin", Default: "marin", Setting: "tts/tts.remote_voice"}}
	e.m.TTS = sp
	out := decode(t, send(e.mux, "GET", "/api/tts/voices", "", root...))
	if out["provider"] != "remote" || out["setting"] != "tts/tts.remote_voice" || len(out["voices"].([]any)) != 2 || out["free_text"] != false {
		t.Fatalf("voices: %v", out)
	}
	hdr := append([]string{"Content-Type", "application/json"}, root...)
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"coral"}`, hdr...); w.Code != 200 || sp.voice != "Coral" {
		t.Fatalf("listed voice: %d %q", w.Code, sp.voice)
	}
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"bm_george"}`, hdr...); w.Code != 422 {
		t.Fatalf("a Kokoro voice on a remote provider: %d", w.Code)
	}
	sp.choices.Voices, sp.choices.FreeText = []string{}, true
	if w := send(e.mux, "POST", "/api/tts/sample", `{"voice":"EXAVITQu4vr4xnSDxMaL"}`, hdr...); w.Code != 200 || sp.voice != "EXAVITQu4vr4xnSDxMaL" {
		t.Fatalf("free text: %d %q", w.Code, sp.voice)
	}
	for _, body := range []string{`{"voice":"  "}`, `{"voice":"` + strings.Repeat("v", 101) + `"}`} {
		if w := send(e.mux, "POST", "/api/tts/sample", body, hdr...); w.Code != 422 {
			t.Errorf("%.30s: %d", body, w.Code)
		}
	}
}
