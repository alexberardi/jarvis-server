package cc

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// D29, D30: the door screener is beta and off until an admin picks a mode.
func TestDoorModeIsOffByDefaultAndTakesOnlyItsModes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const hh = "hh-door"
	if got := e.m.doorMode(ctx, hh); got != doorModeOff {
		t.Fatalf("default mode %q, want off", got)
	}
	for _, mode := range []string{doorModeWatch, doorModeTalk, doorModeScreen, doorModeOff} {
		if err := e.m.settings.Set(ctx, settingDoorMode, mode, settings.Scope{HouseholdID: hh}); err != nil {
			t.Fatalf("set %s: %v", mode, err)
		}
		if got := e.m.doorMode(ctx, hh); got != mode {
			t.Fatalf("mode %q, want %q", got, mode)
		}
	}
	for _, bad := range []any{"ring", "", true} {
		if err := e.m.settings.Set(ctx, settingDoorMode, bad, settings.Scope{HouseholdID: hh}); err == nil {
			t.Errorf("door.mode took %v", bad)
		}
	}
	if got := e.m.doorMode(ctx, "another-household"); got != doorModeOff {
		t.Fatalf("another household's mode %q, want off", got)
	}
}
