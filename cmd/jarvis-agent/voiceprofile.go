package main

import (
	"context"
	"log/slog"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/settings"
	"github.com/alexberardi/jarvis-server/internal/agent/voice"
)

// voiceProfileVerbs are enroll_voice and verify_voice: the app's "record on this node" takes,
// recorded through the voice pipeline's microphone. A Pi always records them; a computer only
// while the whole family uses it (N3, docs/SIMPLE-SETUP.md): a "just me" computer's speaker is
// its signed-in member (#143), so there the commands stay ignored.
func voiceProfileVerbs(p profile, mic *voice.Mic, log *slog.Logger, whoUses func() string) map[string]func(context.Context, *node.CC, map[string]any) {
	vp := &voice.VoiceProfiles{Mic: mic, Log: log}
	srv := func(cc *node.CC) *voice.HTTPServer { return voice.NewHTTPServer(cc.BaseURL, cc.Creds) }
	return map[string]func(context.Context, *node.CC, map[string]any){
		"enroll_voice": func(ctx context.Context, cc *node.CC, det map[string]any) {
			if !ignoredOnThisComputer(p, whoUses, log) {
				vp.Enroll(ctx, srv(cc), det)
			}
		},
		"verify_voice": func(ctx context.Context, cc *node.CC, det map[string]any) {
			if !ignoredOnThisComputer(p, whoUses, log) {
				vp.Verify(ctx, srv(cc), det)
			}
		},
	}
}

// ignoredOnThisComputer reports a voice take sent to a "just me" computer. jarvisd refuses to
// start one there; this covers a choice changed since the last heartbeat told it.
func ignoredOnThisComputer(p profile, whoUses func() string, log *slog.Logger) bool {
	if !p.desktop || whoUses() == "family" {
		return false
	}
	log.Info("voice recording ignored: this computer answers as the person signed in to it (who uses it: just me)")
	return true
}

// liveWhoUses is who uses this computer now: --who-uses when given, else agent.json's
// who_uses as the setup page last saved it (it changes while the agent runs), "me" when unset.
func liveWhoUses(flagValue string, explicit bool, path string) func() string {
	return func() string {
		if explicit {
			return flagValue
		}
		if s, _, err := settings.Load(path); err == nil && s.WhoUses != nil {
			return *s.WhoUses
		}
		return "me"
	}
}
