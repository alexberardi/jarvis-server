package cc

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

// Q7: a member's brief is read back only to that member, once they are known.
func TestCheckinBriefReadsBackToItsMember(t *testing.T) {
	ce := newCheckinEnv(t)
	ctx := context.Background()
	if ce.m.checkinBriefDefs(ctx, sigHH, checkinUser) != nil {
		t.Fatal("offered with the check-in off")
	}
	ce.enable("email")
	if len(ce.m.checkinBriefDefs(ctx, sigHH, checkinUser)) != 1 || ce.m.checkinBriefDefs(ctx, sigHH, 8) != nil ||
		ce.m.checkinBriefDefs(ctx, sigHH, 0) != nil {
		t.Fatal("offered to the wrong people")
	}
	tool := checkinBrief{m: ce.m}
	read := func(uid int64) string {
		out, err := tool.Execute(ctx, servertools.Call{}, servertools.Turn{HouseholdID: sigHH,
			Speaker: servertools.Speaker{UserID: uid}})
		if err != nil {
			t.Fatal(err)
		}
		return pyjson.Dumps(out, false)
	}
	if got := read(checkinUser); !strings.Contains(got, "hasn't written a brief") {
		t.Fatalf("before any brief: %s", got)
	}

	ce.mailbox = []any{mail("m1", "Oak Property", "Lease renewal", "Please sign by Friday")}
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Lease needs signing"}]}`
	ce.model.brief = "**Today:** sign the lease by Friday."
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))

	if got := read(checkinUser); !strings.Contains(got, "sign the lease") || !strings.Contains(got, "Saturday, December 12") {
		t.Fatalf("member's brief: %s", got)
	}
	if got := read(8); strings.Contains(got, "lease") {
		t.Fatalf("another member heard it: %s", got)
	}
	if got := read(0); !strings.Contains(got, "no_speaker") || strings.Contains(got, "lease") {
		t.Fatalf("unknown speaker: %s", got)
	}
}

// On a shared voice node the tool comes with a matched voice and goes with it.
func TestCheckinBriefOnSharedVoice(t *testing.T) {
	ve := newVoiceEnv(t, prompts.Gemma4, func(m *Module) { m.DevSpeakerHints = true })
	if err := ve.m.saveCheckinMember(context.Background(), checkinMember{HouseholdID: voiceHH, UserID: 7,
		Sources: []string{"email"}, StartHour: 7, EndHour: 22}); err != nil {
		t.Fatal(err)
	}
	ve.start("sv1", "[]")
	if reqs := ve.eng.requests(); len(reqs) > 0 && slices.Contains(offeredTools(reqs[len(reqs)-1]), checkinBriefTool) {
		t.Fatal("offered before anyone spoke")
	}
	offered := func(speaker int64) bool {
		ve.eng.say("Hi.")
		ve.turn("/api/v0/voice/command", "sv1", "hello", map[string]any{"speaker_user_id": speaker}).want(200)
		return slices.Contains(offeredTools(ve.eng.last()), checkinBriefTool)
	}
	if !offered(7) {
		t.Fatal("member 7 wasn't offered their brief")
	}
	if offered(8) {
		t.Fatal("member 8 was offered member 7's brief")
	}
	if !offered(7) {
		t.Fatal("not offered again when member 7 came back")
	}
}
