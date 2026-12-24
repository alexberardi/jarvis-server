package cc

import (
	"context"
	"errors"
	"slices"

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// The door screener's rollout mode (docs/cc/door-screener.md D29, D30): beta, off by default.
const settingDoorMode = "door.mode"

const (
	doorModeOff    = "off"    // no screening: no conversation, no mute
	doorModeWatch  = "watch"  // classify and log what it would have done; never speak or mute
	doorModeTalk   = "talk"   // talk to unknown visitors and take a message; the chime rings as today
	doorModeScreen = "screen" // everything in the spec: mute, classify, act per category
)

var doorModes = []string{doorModeOff, doorModeWatch, doorModeTalk, doorModeScreen}

func doorDefinitions() []settings.Definition {
	opts := make([]any, len(doorModes))
	for i, m := range doorModes {
		opts[i] = m
	}
	return []settings.Definition{
		{Key: settingDoorMode, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String, Default: doorModeOff, Household: true, Options: opts,
			Validate: func(v any) error {
				if s, ok := v.(string); !ok || !slices.Contains(doorModes, s) {
					return errors.New("one of off, watch, talk, screen")
				}
				return nil
			},
			Description: "Beta. The door screener at a doorbell camera: off (default); watch (Jarvis decides what it " +
				"would do with each visitor and logs it, but never speaks or mutes the chime); talk (Jarvis asks unknown " +
				"visitors why they came and takes a message, and the chime rings as today); screen (Jarvis also acts on " +
				"what the visit is, as the household set it up)."},
	}
}

// doorMode is hh's door screener mode; an unknown stored value is off.
func (m *Module) doorMode(ctx context.Context, hh string) string {
	if s := m.settings.String(ctx, settingDoorMode, settings.Scope{HouseholdID: hh}); slices.Contains(doorModes, s) {
		return s
	}
	return doorModeOff
}
