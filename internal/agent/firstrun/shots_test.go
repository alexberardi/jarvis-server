package firstrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/audio/device"
	"github.com/alexberardi/jarvis-server/internal/nodeconfig"
)

// TestScreenshots draws the page's three screens (AgentPair, AgentReady, AgentSettings) with
// fake servers, for a PR or QA: JARVIS_FIRSTRUN_SHOTS=<dir> and JARVIS_CHROME=<a headless
// Chrome> (Playwright's chrome-headless-shell works). Off otherwise.
func TestScreenshots(t *testing.T) {
	dir, chrome := os.Getenv("JARVIS_FIRSTRUN_SHOTS"), os.Getenv("JARVIS_CHROME")
	if dir == "" || chrome == "" {
		t.Skip("set JARVIS_FIRSTRUN_SHOTS and JARVIS_CHROME")
	}
	served := map[*Server]bool{}
	shot := func(s *Server, name, hash string) {
		if !served[s] {
			served[s] = true
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			go s.Serve(ctx)
		}
		out := filepath.Join(dir, name+".png")
		cmd := exec.Command(chrome, "--no-sandbox", "--hide-scrollbars", "--window-size=1000,"+map[bool]string{true: "1500", false: "1000"}[hash != ""],
			"--virtual-time-budget=6000", "--screenshot="+out, s.URL()+hash)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, b)
		}
		t.Log("wrote", out)
	}
	who := WhoMe
	whoUses := &Choice{Get: func() string { return who }, Set: func(v string) error { who = v; return nil }}
	listening, helping := true, false
	sw := func(v *bool) *Voice {
		return &Voice{On: func() bool { return *v }, Set: func(b bool) error { *v = b; return nil }}
	}

	// AgentPair: found on the network, a code waiting for the phone.
	f := newFakeJarvisd(t)
	f.approveAt = 1 << 30
	d := (&joinDeps{}).deps(f)
	d.Loopback = "http://127.0.0.1:" + deadPort(t)
	d.Browse = func(_ context.Context, found func(url, name string)) { found(f.URL, "Maple Street house") }
	d.BrowseFor = 200 * time.Millisecond
	d.WaitPairing = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
	d.WhoUses = whoUses
	shot(testServer(t, d), "agent-pair", "")

	// AgentReady: joined on this page, the whole family, help asked for but not allowed yet.
	f2 := newFakeJarvisd(t)
	d2 := (&joinDeps{}).deps(f2)
	d2.WhoUses, d2.Voice, d2.ComputerControl = whoUses, sw(&listening), sw(&helping)
	d2.Mic = func() (device.Capture, error) { return nil, os.ErrNotExist }
	s := testServer(t, d2)
	pickServer(t, s, f2.URL)
	send(s, req(s, "POST", "api/pair", map[string]any{}))
	s.app.wg.Wait()
	send(s, req(s, "POST", "api/pair/confirm", map[string]any{}))
	who = WhoFamily
	shot(s, "agent-ready", "")
	// After Allow: what the computer must still allow, each with its button.
	helping = true
	s.app.d.Permissions = []Permission{
		{ID: "accessibility", Label: "Accessibility", Why: "So Jarvis can type what you dictate, and focus, minimise or close windows.",
			Status: func() string { return Granted }},
		{ID: "screen", Label: "Screen Recording", Why: "So Jarvis can read what's on your screen when you ask it to.",
			Status: func() string { return NotAsked }},
	}
	shot(s, "agent-ready-allow", "")
	helping = false

	// AgentSettings: opened again once set up.
	helping = true
	d3 := Deps{GOOS: "linux", ComputerName: "test-pc", WhoUses: whoUses, Voice: sw(&listening), ComputerControl: sw(&helping),
		Running: func() bool { return true }, Remove: func(context.Context) error { return nil },
		Logs: "journalctl --user -u jarvis-agent.service",
		Mic:  func() (device.Capture, error) { return nil, os.ErrNotExist },
		Creds: func() (node.Creds, bool) {
			return node.Creds{NodeID: "n1", ConfigURL: "http://maple-street.local:7700", Name: "test-pc"}, true
		}}
	d3.Settings = func(context.Context, map[string]any) (nodeconfig.View, error) {
		return nodeconfig.View{Fields: nodeconfig.Fields("desktop")[:2],
			Values: map[string]any{"wake_ack_audio_enabled": true, "wake_word_threshold": 0.5}}, nil
	}

	shot(testServer(t, d3), "agent-settings", "")
	shot(testServer(t, d3), "agent-settings-advanced", "#advanced")
}
