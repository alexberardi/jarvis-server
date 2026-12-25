package builtins

import (
	"context"
	"reflect"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/devices"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/node/nodetest"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/playback"
)

// Lights and music run on the speaker with no model, so they keep working while the brain is
// down (SIMPLE-SETUP.md N7), as timers already do.

func TestControlDeviceFastPathMatches(t *testing.T) {
	for said, want := range map[string]map[string]any{
		"turn on the kitchen light":           {"device_name": "kitchen light", "action": "turn_on"},
		"Turn off the Office Light.":          {"device_name": "office light", "action": "turn_off"},
		"switch the fan off":                  {"device_name": "fan", "action": "turn_off"},
		"Jarvis, turn on my desk lamp please": {"device_name": "desk lamp", "action": "turn_on"},
		"turn the tv on":                      {"device_name": "tv", "action": "turn_on"},
	} {
		m, ok := ControlDeviceMatch(said)
		if !ok || m.Command != "control_device" || !reflect.DeepEqual(m.Args, want) {
			t.Errorf("%q = %+v %v, want %v", said, m, ok, want)
		}
	}
	for _, said := range []string{"turn it off", "turn on the lights in the kitchen", "turn off the fan and the tv",
		"turn off the music", "turn the volume up", "turn it down a notch", "switch on everything",
		"can you turn on the kitchen light and then tell me a joke"} {
		if m, ok := ControlDeviceMatch(said); ok {
			t.Errorf("%q claimed: %+v", said, m)
		}
	}
}

func TestControlDeviceDirect(t *testing.T) {
	f := &fakeCC{devices: []map[string]any{direct("light.kitchen", "Kitchen Light", "lifx")}}
	cc := f.start(t)
	ctx := context.Background()
	reg := &devices.Registry{}
	fam := &fakeFamilies{res: map[string]any{"success": true}}
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	tool := &ControlDevice{Devices: reg, Families: fam, CC: func() *node.CC { return cc }, Store: st}

	// Not offered here (no family): the household's own control_device keeps the turn.
	if _, ok := tool.Direct(ctx, "turn on the kitchen light"); ok {
		t.Fatal("ran while control_device isn't offered")
	}
	if _, err := reg.Refresh(ctx, cc); err != nil {
		t.Fatal(err)
	}
	fam.protocols = []string{"lifx"}
	out, ok := tool.Direct(ctx, "turn on the kitchen light")
	if !ok || out["message"] != "Turn On Kitchen Light" || !node.TakeSignals(out).Speak {
		t.Fatalf("direct = %v %v", out, ok)
	}
	if fam.params["action_name"] != "turn_on" || fam.params["context"].(map[string]any)["entity_id"] != "light.kitchen" {
		t.Fatalf("family got %v", fam.params)
	}
	// A name no device has goes to the model, unspoken.
	if out, ok := tool.Direct(ctx, "turn on the news"); ok {
		t.Fatalf("unknown device = %v", out)
	}
	// The app's switch turns the fast path off.
	if err := st.SetFastPathEnabled("control_device", "control_device.turn_on_off", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := tool.Direct(ctx, "turn on the kitchen light"); ok {
		t.Fatal("ran with its fast path off")
	}
	nodetest.NeverDirect(t, &ControlDevice{Devices: reg, Families: fam, CC: func() *node.CC { return cc }})
}

func TestPlaybackFastPathMatches(t *testing.T) {
	for said, want := range map[string]string{
		"pause": "pause", "Pause the music.": "pause", "stop the music": "pause", "resume": "play",
		"resume the music please": "play", "unpause": "play", "next": "next", "skip this song": "next",
		"next song": "next", "previous song": "previous", "go back a song": "previous", "play the last track again": "previous",
	} {
		m, ok := PlaybackMatch(said)
		if !ok || m.Args["action"] != want {
			t.Errorf("%q = %+v %v, want %s", said, m, ok, want)
		}
	}
	for _, said := range []string{"stop", "play some jazz", "play Miles Davis", "Pause, let me think about that.",
		"Next week is going to be busy.", "skip the gym today"} {
		if m, ok := PlaybackMatch(said); ok {
			t.Errorf("%q claimed: %+v", said, m)
		}
	}
}

type radio struct {
	st       playback.State
	controls []string
}

func (r *radio) ID() string   { return "pkg:radio" }
func (r *radio) Name() string { return "Radio" }
func (r *radio) Status(context.Context) (*playback.State, error) {
	c := r.st
	return &c, nil
}
func (r *radio) Control(_ context.Context, action string, _ map[string]any) (*playback.State, error) {
	r.controls = append(r.controls, action)
	r.st.State = map[string]string{"pause": "paused", "play": "playing"}[action]
	c := r.st
	return &c, nil
}

func TestPlaybackDirect(t *testing.T) {
	ctx := context.Background()
	var sources []playback.Source
	hub := &playback.Hub{Sources: func() []playback.Source { return sources }}
	p := &Playback{Tools: &playback.Tools{Hub: hub}}

	// Nothing plays: the model keeps the turn.
	if out, ok := p.Direct(ctx, "pause the music"); ok {
		t.Fatalf("nothing playing = %v", out)
	}
	r := &radio{st: playback.State{State: "playing", MediaTitle: "So What", Actions: []string{"pause", "play", "next"}}}
	sources = []playback.Source{r}
	hub.Tick(ctx)
	out, ok := p.Direct(ctx, "pause the music")
	if !ok || out["success"] != true || !node.TakeSignals(out).Speak || !reflect.DeepEqual(r.controls, []string{"pause"}) {
		t.Fatalf("pause = %v %v, controls %v", out, ok, r.controls)
	}
	nodetest.NeverDirect(t, p)
}

// N15: control_device on the speaker's own families asks command-center's house rules first,
// for the speaker who said it, so a held quick route doesn't run here (the request goes to
// command-center, which says why) and neither does a routine's held step.
func TestControlDeviceAsksTheHouseRules(t *testing.T) {
	const held = `Not done: it's against a house rule, "Sam can't turn on the kitchen light."`
	f := &fakeCC{devices: []map[string]any{direct("light.kitchen", "Kitchen Light", "lifx")}, refuse: held}
	cc := f.start(t)
	ctx := node.WithSpeaker(context.Background(), uid(8))
	reg := &devices.Registry{}
	if _, err := reg.Refresh(ctx, cc); err != nil {
		t.Fatal(err)
	}
	fam := &fakeFamilies{protocols: []string{"lifx"}, res: map[string]any{"success": true}}
	tool := &ControlDevice{Devices: reg, Families: fam, CC: func() *node.CC { return cc }}

	if out, ok := tool.Direct(ctx, "turn on the kitchen light"); ok || fam.params != nil {
		t.Fatalf("a held quick route ran here: %v %v %v", out, ok, fam.params)
	}
	asked := f.last("/api/v0/node/house-rules/check")
	args, _ := asked["args"].(map[string]any)
	if asked["tool"] != "control_device" || asked["user_id"] != 8.0 || args["device_name"] != "Kitchen Light" ||
		args["entity_id"] != "light.kitchen" || args["action"] != "turn_on" {
		t.Fatalf("asked %v", asked)
	}

	routine := &Routine{Tools: tool, CC: func() *node.CC { return cc }}
	def := map[string]any{"steps": []any{map[string]any{"command": "control_device", "label": "light",
		"args": map[string]any{"device_name": "kitchen light", "action": "turn_on"}}}}
	out, _ := routine.Call(context.Background(), "routine", map[string]any{"routine_name": "x", "routine_definition": def}, node.Request{UserID: uid(8)})
	if out["success"] != false || out["errors"].(map[string]string)["light"] != held || fam.params != nil {
		t.Fatalf("a routine's held step ran: %v %v", out, fam.params)
	}
	if got := f.last("/api/v0/node/house-rules/check")["user_id"]; got != 8.0 {
		t.Fatalf("the routine asked for %v", got)
	}

	f.mu.Lock()
	f.refuse = ""
	f.mu.Unlock()
	if out, ok := tool.Direct(ctx, "turn on the kitchen light"); !ok || fam.params["action_name"] != "turn_on" {
		t.Fatalf("an allowed quick route didn't run: %v %v", out, ok)
	}
}

// N15: a run with no user of its own (Run now) asks for whoever tapped it, and a step an installed
// package's control_device would serve is asked about too.
func TestRoutineStepsAskForWhoTappedRunNow(t *testing.T) {
	f := &fakeCC{refuse: "Not done."}
	cc := f.start(t)
	ran := &ranTools{}
	routine := &Routine{Tools: ran, CC: func() *node.CC { return cc }}
	def := map[string]any{"steps": []any{map[string]any{"command": "control_device", "label": "light",
		"args": map[string]any{"device_name": "kitchen light", "action": "turn_on"}}}}
	out, _ := routine.Call(context.Background(), "routine", map[string]any{"routine_name": "x", "routine_definition": def}, node.Request{HouseRulesUserID: uid(8)})
	if out["success"] != false || len(ran.names) != 0 || f.last("/api/v0/node/house-rules/check")["user_id"] != 8.0 {
		t.Fatalf("held step: %v, ran %v, asked %v", out, ran.names, f.last("/api/v0/node/house-rules/check"))
	}
}

// ranTools stands for a package's commands: it runs anything.
type ranTools struct{ names []string }

func (*ranTools) Available(context.Context) []node.ToolDef { return nil }
func (r *ranTools) Call(_ context.Context, name string, _ map[string]any, _ node.Request) (map[string]any, bool) {
	r.names = append(r.names, name)
	return map[string]any{"success": true}, true
}
