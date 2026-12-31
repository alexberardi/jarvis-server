package textfilter

import (
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
)

func TestLocalizeDatetimesStampsANaiveTimeWithTheUsersZone(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	cmds := []any{mustObj(t, `{"command_name":"add_event","parameters":[{"name":"title","type":"string"},{"name":"start","type":"datetime"},{"name":"end","type":"datetime"}]}`)}
	pm := BuildParamMaps(cmds)
	cases := map[string]string{
		`{"title":"Lunch","start":"2026-12-31T12:00:00"}`:                            `{"title":"Lunch","start":"2026-12-31T12:00:00-05:00"}`,
		`{"title":"Lunch","start":"2026-07-01T12:00","end":"2026-07-01T13:00:00.5"}`: `{"title":"Lunch","start":"2026-07-01T12:00:00-04:00","end":"2026-07-01T13:00:00.5-04:00"}`,
		`{"title":"Lunch","start":"2026-03-08T02:30:00"}`:                            `{"title":"Lunch","start":"2026-03-08T03:30:00-04:00"}`, // DST gap: forward, as dates does
		`{"title":"Lunch","start":"2026-11-01T01:30:00"}`:                            `{"title":"Lunch","start":"2026-11-01T01:30:00-04:00"}`, // repeated hour: the first
		`{"title":"Lunch","start":"2026-12-31T12:00:00Z"}`:                           `{"title":"Lunch","start":"2026-12-31T12:00:00Z"}`,      // already absolute: untouched
		`{"title":"2026-12-31T12:00:00","start":"tomorrow"}`:                         `{"title":"2026-12-31T12:00:00","start":"tomorrow"}`,    // not a datetime param / not a time
	}
	for in, want := range cases {
		got := LocalizeDatetimes("add_event", in, pm, ny)
		if got != in && got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
		if got == in && in != want {
			t.Errorf("%s: unchanged, want %s", in, want)
		}
		if len(FindInvalidParams([]ToolCallArgs{{Name: "add_event", Arguments: got}}, pm)) != 0 && want != in {
			t.Errorf("%s: still invalid after localizing: %s", in, got)
		}
	}
	if got := LocalizeDatetimes("other_tool", `{"start":"2026-12-31T12:00:00"}`, pm, ny); got != `{"start":"2026-12-31T12:00:00"}` {
		t.Errorf("an undeclared tool changed: %s", got)
	}
}

func mustObj(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Loads(s)
	if err != nil {
		t.Fatal(err)
	}
	return v.(*pyjson.Object)
}
