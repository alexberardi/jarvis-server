package cc

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/big"
	"strconv"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/faces"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/phone/live"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// A member or guest recognised at a porch camera (docs/decisions/2026-12-07-door-face-signal.md):
// a doorbell.face signal once per visit, for routines, and a greeting on the camera's speaker
// with a per-person backoff. Unknown faces get neither.

const (
	doorFaceKind = "doorbell.face"
	greetBackoff = 15 * time.Minute
	doorFaceTTL  = 15 * time.Minute
)

// doorGreets remembers when each person was last greeted; the zero value is ready.
type doorGreets struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// due reports whether key may be greeted at now, and if so records it.
func (g *doorGreets) due(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t, ok := g.last[key]; ok && now.Sub(t) < greetBackoff {
		return false
	}
	if g.last == nil {
		g.last = map[string]time.Time{}
	}
	g.last[key] = now
	return true
}

// matchFaces is the best known face among a visit's samples.
func matchFaces(known []faces.Enrolled, samples []faceSample) (faces.Enrolled, float32, bool) {
	var best faces.Enrolled
	var bestSim float32
	found := false
	for _, s := range samples {
		if k, sim, ok := faces.Match(s.emb, known, faces.SameFace); ok && (!found || faces.Better(k, sim, best, bestSim)) {
			best, bestSim, found = k, sim, true
		}
	}
	return best, bestSim, found
}

// doorWatch recognises people while a session runs, so the greeting comes as they arrive, not
// when the visit is logged after they've gone.
type doorWatch struct {
	m       *Module
	hh, dev string
	model   string
	live    *camera.Live
	known   []faces.Enrolled
	loaded  bool
	greeted map[int]bool
}

func (w *doorWatch) check(ctx context.Context, faceOf map[int][]faceSample) {
	for id, samples := range faceOf {
		if len(samples) == 0 || w.greeted[id] {
			continue
		}
		if !w.loaded {
			w.loaded = true
			known, err := w.m.knownFaces(ctx, w.hh, w.model, false)
			if err != nil {
				w.m.deps.Log.Warn("porch: known faces unavailable; no greeting", "device", w.dev, "err", err)
			}
			w.known = known
		}
		who, sim, ok := matchFaces(w.known, samples)
		if !ok || who.Kind == "unknown" {
			continue
		}
		if w.greeted == nil {
			w.greeted = map[int]bool{}
		}
		w.greeted[id] = true
		m, hh, dev, lv := w.m, w.hh, w.dev, w.live
		m.background("door face", func() { m.doorFace(context.Background(), hh, dev, lv, who, sim) })
	}
}

// doorFace raises doorbell.face for one visit and greets the person unless they were greeted
// within greetBackoff.
func (m *Module) doorFace(ctx context.Context, hh, dev string, lv *camera.Live, who faces.Enrolled, sim float32) {
	name := m.doorFaceName(ctx, hh, who)
	var camName, entity string
	_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name, entity_id FROM cc_devices WHERE id = ? AND household_id = ?`,
		dev, hh).Scan(&camName, &entity)
	if camName == "" {
		camName = "the door"
	}
	facts := pyjson.NewObject()
	facts.Set("person_kind", who.Kind)
	facts.Set("name", name)
	var userID *int64
	subject := who.Kind + ":" + who.PersonID
	if who.Kind == "member" {
		if uid, err := strconv.ParseInt(who.PersonID, 10, 64); err == nil {
			userID = &uid
			facts.Set("user_id", big.NewInt(uid))
			subject = "user:" + who.PersonID
		}
	} else {
		facts.Set("guest_id", who.PersonID)
	}
	facts.Set("camera", camName)
	facts.Set("device_id", dev)
	facts.Set("entity_id", entity)
	facts.Set("similarity", fmt.Sprintf("%.2f", sim))
	facts.Set("event_id", uuid4()) // once per visit: the automation dedup keys on it
	summary := name + " is at " + camName
	if _, err := m.saveSignal(ctx, newSignal{HouseholdID: hh, SourceKey: doorFaceKind + ":" + dev + ":" + subject, Kind: doorFaceKind,
		Subject: &subject, Summary: &summary, Facts: facts, UserID: userID, TTL: doorFaceTTL, SourceAgent: "porch"}); err != nil {
		m.deps.Log.Warn("porch: doorbell.face not saved", "device", dev, "err", err)
	} else {
		m.dispatchSignal(reactionCtx{HouseholdID: hh, UserID: userID, Kind: doorFaceKind, Facts: factsText(facts)})
	}
	m.deps.Log.Info("porch: recognised", "device", dev, "kind", who.Kind, "similarity", fmt.Sprintf("%.2f", sim))

	if !m.greets.due(hh+":"+subject, m.now()) {
		m.deps.Log.Info("porch: greeted recently; not again", "device", dev, "kind", who.Kind)
		return
	}
	if lv == nil || !lv.HasSpeaker() || m.TTS == nil {
		return
	}
	text := m.doorGreeting(ctx, hh, name, who.Kind == "member")
	if sent := m.speakAtDoor(ctx, lv, text); !sent {
		m.deps.Log.Warn("porch: greeting not played (speaker busy or no audio)", "device", dev)
		return
	}
	m.deps.Log.Info("porch: greeted", "device", dev, "kind", who.Kind)
}

func (m *Module) doorFaceName(ctx context.Context, hh string, who faces.Enrolled) string {
	var name string
	if who.Kind == "member" {
		if uid, err := strconv.ParseInt(who.PersonID, 10, 64); err == nil {
			name = m.userName(ctx, uid)
		}
	} else {
		_ = m.deps.DB.Read.QueryRowContext(ctx, `SELECT name FROM cc_faces_people WHERE household_id = ? AND id = ?`,
			hh, who.PersonID).Scan(&name)
	}
	if name == "" {
		name = "there"
	}
	return name
}

// doorGreeting is a short, varied greeting by name (like the wake response); "Hello, <name>."
// when the model is unavailable.
func (m *Module) doorGreeting(ctx context.Context, hh, name string, member bool) string {
	fallback := "Hello, " + name + "."
	if m.LLM == nil {
		return fallback
	}
	part := "evening"
	switch h := m.now().Local().Hour(); {
	case h >= 5 && h < 12:
		part = "morning"
	case h >= 12 && h < 17:
		part = "afternoon"
	case h < 5:
		part = "night"
	}
	who := "a guest of the household, arriving"
	if member {
		who = "someone who lives here, arriving home"
	}
	user := fmt.Sprintf("Name: %s. They are %s. It is %s.", name, who, part)
	mode, _, _ := m.llmMode(ctx, m.defaultPrefs(ctx))
	if s := mode.UserMessageSuffix(m.householdBool(ctx, settingIncludeThinking, hh)); s != "" {
		user += "\n" + s
	}
	maxTok, temp, off := 20, 1.1, 0
	gctx, cancel := context.WithTimeout(ctx, 8*time.Second) // they're at the door now
	defer cancel()
	resp, err := m.LLM.Chat(gctx, llm.ChatRequest{Label: m.conversationSlot(gctx), MaxTokens: &maxTok, Temperature: &temp, ReasoningBudget: &off,
		Messages: []llm.Message{{Role: "system", Content: llm.TextContent(doorGreetPrompt)}, {Role: "user", Content: llm.TextContent(user)}}})
	if err != nil || resp.Content == "" {
		return fallback
	}
	if text := parse.PyStrip(cleanForTTS(prompts.SanitizeText(resp.Content))); text != "" {
		return text
	}
	return fallback
}

const doorGreetPrompt = "You are Jarvis, the home's voice assistant, speaking through the front " +
	"doorbell's speaker to a person the camera just recognised. Greet them by name with ONE short, " +
	"warm, varied greeting of at most 6 words. Fit the time of day and whether they live here or are " +
	"visiting. Pick something different every time. Reply with JUST the greeting, no quotes.\n\n" +
	"Style examples (riff, don't copy verbatim):\n" +
	"- Welcome home, Sam.\n" +
	"- Evening, Sam. Good to see you.\n" +
	"- Hey Sam, come on in.\n" +
	"- Good morning, Sam.\n" +
	"- Hi Sam, welcome back.\n"

// speakAtDoor plays text on the camera's speaker as 8 kHz mu-law, paced in 20 ms packets like a
// member holding Talk. It reports whether any audio was sent.
func (m *Module) speakAtDoor(ctx context.Context, lv *camera.Live, text string) bool {
	st, err := m.TTS.Speak(ctx, text)
	if err != nil {
		m.deps.Log.Warn("porch: greeting not synthesised", "err", err)
		return false
	}
	defer st.Close()
	format := m.TTS.AudioFormat()
	var pcm []int16
	for {
		b, err := st.Next()
		for i := 0; i+1 < len(b); i += 2 * max(1, format.Channels) { // first channel only
			pcm = append(pcm, int16(binary.LittleEndian.Uint16(b[i:])))
		}
		if err != nil {
			break
		}
	}
	speech := live.MulawEncode(live.Resample(pcm, format.SampleRate, 8000))
	// A doorbell's speaker can take a moment to wake and cut the start of a short clip: lead in
	// with near-silence that isn't digital silence (Speak drops that), and trail a little.
	ulaw := append(append(hush(greetLeadIn), speech...), hush(greetTail)...)
	talker := new(int) // this greeting is one talker: a member holding Talk keeps the speaker
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	packets, refused := 0, 0
	for i := 0; i < len(ulaw); i += 160 {
		if lv.Speak(talker, ulaw[i:min(i+160, len(ulaw))]) {
			packets++
		} else if refused++; i == 0 {
			return false // someone is talking at the door: don't start
		}
		select {
		case <-ctx.Done():
			return packets > 0
		case <-tick.C:
		}
	}
	m.deps.Log.Info("porch: greeting audio", "text", text, "speech_ms", len(speech)/8, "packets", packets, "refused", refused,
		"pcm_samples", len(pcm), "rate", format.SampleRate)
	return packets > 0
}

const (
	greetLeadIn = 600 * time.Millisecond
	greetTail   = 300 * time.Millisecond
)

// hush is d of the quietest mu-law that isn't silence (+1 and -1 alternating).
func hush(d time.Duration) []byte {
	b := make([]byte, int(d/time.Millisecond)*8)
	for i := range b {
		b[i] = 0xFE ^ byte(i&1)<<7 // 0xFE, 0x7E
	}
	return b
}
