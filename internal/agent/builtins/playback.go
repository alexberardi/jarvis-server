package builtins

import (
	"context"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/playback"
)

// Playback is playback_control with its fast paths: "pause the music", "resume", "skip this song"
// and "previous song" run with no model, so music still answers while the household's brain is
// down (SIMPLE-SETUP.md N7). With nothing playing, Call fails and the model keeps the turn.
// Starting something by name ("play Miles Davis") needs the music service's search: the model's.
type Playback struct {
	*playback.Tools
	Store *nodesettings.Store // the fast-path switches; nil: all on
}

var playbackPatterns = []pattern{
	regexPattern("playback_control.pause", "Bypass LLM for 'pause' / 'pause the music' / 'stop the music'", "pause the music",
		alone(`pause(?:\s+(?:the\s+|this\s+)?(?:music|song|track|playback|podcast))?|stop\s+(?:the\s+|this\s+)?(?:music|song|track|playback|podcast)`),
		action("pause")),
	regexPattern("playback_control.play", "Bypass LLM for 'resume' / 'unpause' / 'resume the music'", "resume the music",
		alone(`(?:resume|unpause|continue)(?:\s+(?:the\s+)?(?:music|song|track|playback|podcast))?|resume\s+playing|keep\s+playing`),
		action("play")),
	regexPattern("playback_control.next", "Bypass LLM for 'next' / 'skip' / 'skip this song'", "skip this song",
		alone(`(?:next|skip)(?:\s+(?:this\s+|the\s+)?(?:song|track))?|(?:play\s+)?(?:the\s+)?next\s+(?:song|track)`),
		action("next")),
	regexPattern("playback_control.previous", "Bypass LLM for 'previous' / 'previous song' / 'go back a song'", "previous song",
		alone(`previous(?:\s+(?:song|track))?|go\s+back\s+(?:a|one)\s+(?:song|track)|(?:play\s+)?(?:the\s+)?(?:previous|last)\s+(?:song|track)(?:\s+again)?`),
		action("previous")),
}

func (p *Playback) Direct(ctx context.Context, said string) (map[string]any, bool) {
	return directBy(ctx, p.Store, playback.ToolName, playbackPatterns, said, func(a map[string]any) map[string]any {
		out, _ := p.Call(ctx, playback.ToolName, a, node.Request{})
		return out
	})
}

func (p *Playback) FastPaths(command string) []nodesettings.FastPath {
	if command != playback.ToolName {
		return nil
	}
	return patternList(playbackPatterns)
}

// PlaybackMatch is the arguments Direct would try for what was said, with every pattern on.
func PlaybackMatch(said string) (Match, bool) {
	for _, p := range playbackPatterns {
		if args, ok := p.match(said); ok {
			return Match{playback.ToolName, args}, true
		}
	}
	return Match{}, false
}
