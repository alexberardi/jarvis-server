package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/sdkhost"
)

// A node turned down to 15% rings at 40% and goes back to 15% (ALARMS.md D12); one already
// louder is left alone.
func TestLoudEnoughRaisesAndRestores(t *testing.T) {
	for _, c := range []struct {
		now  string
		want []string
	}{
		{"15%", []string{"pactl set-sink-volume @DEFAULT_SINK@ 40%", "pactl set-sink-volume @DEFAULT_SINK@ 15%"}},
		{"60%", nil},
	} {
		var set []string
		audio := &sdkhost.Audio{Path: filepath.Join(t.TempDir(), "volume.json"), Run: func(_ context.Context, name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			if strings.HasPrefix(cmd, "pactl get-sink-volume") {
				return "Volume: front-left: 9830 /  " + c.now + " / -49.44 dB,   front-right: 9830 /  " + c.now + " / -49.44 dB", nil
			}
			if strings.HasPrefix(cmd, "pactl set-sink-volume") {
				set = append(set, cmd)
			}
			return "", nil
		}}
		loudEnough(context.Background(), audio)()
		if !slices.Equal(set, c.want) {
			t.Errorf("at %s: %v, want %v", c.now, set, c.want)
		}
	}
	loudEnough(context.Background(), nil)() // a computer: nothing to do
}

// The household's zone comes from jarvisd once, then survives a restart with no server.
func TestZoneCache(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	path := filepath.Join(t.TempDir(), "timezone.json")
	z := loadZone(path, log)
	if z.Loc() != time.Local {
		t.Fatal("unknown zone is not the machine's")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/generate/date-context" || r.URL.Query().Get("timezone") == "" {
			t.Errorf("asked %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"timezone":{"user_timezone":"America/Chicago","current_timezone":"America/Chicago"}}`)
	}))
	defer srv.Close()
	z.refresh(context.Background(), node.NewCC(srv.URL, node.Creds{NodeID: "n1", NodeKey: "k"}))
	if z.Loc().String() != "America/Chicago" {
		t.Fatalf("after refresh: %s", z.Loc())
	}
	if again := loadZone(path, log); again.Loc().String() != "America/Chicago" {
		t.Fatalf("after restart: %s", again.Loc())
	}
	// A bad answer keeps what it had.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"timezone":{"user_timezone":"Mars/Olympus"}}`)
	}))
	defer bad.Close()
	z.refresh(context.Background(), node.NewCC(bad.URL, node.Creds{NodeID: "n1", NodeKey: "k"}))
	if z.Loc().String() != "America/Chicago" {
		t.Fatalf("after a bad zone: %s", z.Loc())
	}
}

type routineTools struct {
	on    bool
	asked []any
	out   map[string]any
}

func (r *routineTools) Available(context.Context) []node.ToolDef { return nil }
func (r *routineTools) Call(_ context.Context, name string, args map[string]any, _ node.Request) (map[string]any, bool) {
	if !r.on || name != "routine" {
		return nil, false
	}
	r.asked = append(r.asked, args["routine_name"])
	return r.out, true
}

// After a stop (D15) the morning briefing runs and is said, with its deferred media step; with
// the routine command turned off nothing is run or said.
func TestBriefAfterSaysTheMorningBriefing(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	started := false
	sig := node.Signals{OnResponseComplete: func() error { started = true; return nil }}
	tools := &routineTools{on: true, out: map[string]any{"success": true, "message": "Good morning.", node.SignalsKey: sig}}
	var said []string
	say := func(_ context.Context, s string) error { said = append(said, s); return nil }
	briefAfter(context.Background(), tools, say, "a", log)
	if !slices.Equal(tools.asked, []any{"morning_briefing"}) || !slices.Equal(said, []string{"Good morning."}) || !started {
		t.Fatalf("asked %v, said %v, media started %v", tools.asked, said, started)
	}
	off := &routineTools{}
	said = nil
	briefAfter(context.Background(), off, say, "a", log)
	if len(said) != 0 {
		t.Fatalf("said %v with the routine off", said)
	}
}
