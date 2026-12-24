package main

import (
	"slices"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/admin"
	"github.com/alexberardi/jarvis-server/internal/modules/auth"
	"github.com/alexberardi/jarvis-server/internal/modules/cc"
	configmod "github.com/alexberardi/jarvis-server/internal/modules/config"
	"github.com/alexberardi/jarvis-server/internal/modules/llm"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/models"
	"github.com/alexberardi/jarvis-server/internal/modules/logs"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/modules/ocr"
	"github.com/alexberardi/jarvis-server/internal/modules/recipes"
	"github.com/alexberardi/jarvis-server/internal/modules/stt"
	"github.com/alexberardi/jarvis-server/internal/modules/tts"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// TestEverySettingHasAScreen keeps the simple settings from orphaning a setting: every definition
// of the modules main wires names the screen it lives on (docs/SIMPLE-SETUP.md, "Where each
// setting lives").
func TestEverySettingHasAScreen(t *testing.T) {
	all := slices.Concat(configmod.Definitions, logs.Definitions, ocr.Definitions, llm.Definitions,
		models.SettingDefinitions(), tts.Definitions, stt.Definitions, notifications.Definitions,
		recipes.Definitions, cc.Definitions(), auth.Definitions(), admin.Definitions)
	if len(all) < 250 {
		t.Fatalf("only %d definitions collected: is a module missing?", len(all))
	}
	for _, d := range all {
		if !slices.Contains(settings.Screens, d.Screen) {
			t.Errorf("%s (category %s): screen %q is not one of settings.Screens", d.Key, d.Category, d.Screen)
		}
	}
}
