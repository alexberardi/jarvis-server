package builtins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/alarms"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// newYorkAlarm is the alarm command in New York on Monday 2026-11-23 at 22:00.
func newYorkAlarm(t *testing.T) *Alarm {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 23, 22, 0, 0, 0, loc)
	return &Alarm{Store: st, Loc: func() *time.Location { return loc }, Now: func() time.Time { return now }}
}

func say(t *testing.T, a *Alarm, args map[string]any) map[string]any {
	t.Helper()
	out, ok := a.Call(context.Background(), "alarm", args, node.Request{}) // no speaker: D4
	if !ok {
		t.Fatal("not handled")
	}
	return out
}

func msg(out map[string]any) string { s, _ := out["message"].(string); return s }

func TestAlarmVoiceFlow(t *testing.T) {
	a := newYorkAlarm(t)
	if m := msg(say(t, a, map[string]any{"action": "list"})); m != "You don't have any alarms." {
		t.Fatalf("empty list: %q", m)
	}
	out := say(t, a, map[string]any{"action": "set", "time": "6:50", "days": []any{"weekdays"}})
	if out["success"] != true || msg(out) != "Alarm set for 6:50 AM, weekdays. The next one is tomorrow." {
		t.Fatalf("set: %v", out)
	}
	say(t, a, map[string]any{"action": "set", "time": "08:15", "days": []any{"saturday", "sunday"}, "label": "gym"})
	if m := msg(say(t, a, map[string]any{"action": "list"})); m != "You have 2 alarms: 6:50 AM alarm on weekdays; gym alarm at 8:15 AM on weekends." {
		t.Fatalf("list: %q", m)
	}
	// "Cancel my 6:50 alarm tomorrow" skips Tuesday and keeps the alarm.
	if m := msg(say(t, a, map[string]any{"action": "skip", "time": "06:50"})); m != "OK, skipping tomorrow's 6:50 AM alarm. It rings again Wednesday." {
		t.Fatalf("skip: %q", m)
	}
	if al := a.List()[0]; al.SkipDate != "2026-11-24" || !al.Enabled {
		t.Fatalf("after skip: %+v", al)
	}
	if m := msg(say(t, a, map[string]any{"action": "disable", "time": "6:50"})); m != "Your 6:50 AM alarm is off." {
		t.Fatalf("disable: %q", m)
	}
	if m := msg(say(t, a, map[string]any{"action": "enable", "time": "6:50"})); m != "Your 6:50 AM alarm is on. It rings tomorrow." {
		t.Fatalf("enable (the skip is cleared): %q", m)
	}
	if m := msg(say(t, a, map[string]any{"action": "delete", "label": "gym"})); m != "Deleted your gym alarm at 8:15 AM on weekends." {
		t.Fatalf("delete: %q", m)
	}
	if n := len(a.List()); n != 1 {
		t.Fatalf("%d alarms left", n)
	}
}

func TestAlarmAsksWhatItCannotTell(t *testing.T) {
	a := newYorkAlarm(t)
	out := say(t, a, map[string]any{"action": "set"})
	if out["success"] != false || msg(out) != "What time should the alarm be?" || !out[node.SignalsKey].(node.Signals).WaitForInput {
		t.Fatalf("no time: %v", out)
	}
	if m := msg(say(t, a, map[string]any{"action": "set", "time": "7:00"})); m != "Alarm set for 7:00 AM tomorrow." {
		t.Fatalf("once: %q", m)
	}
	say(t, a, map[string]any{"action": "set", "time": "7:00", "days": []any{"weekends"}})
	out = say(t, a, map[string]any{"action": "delete", "time": "07:00"})
	if !strings.HasPrefix(msg(out), "Which alarm: 7:00 AM alarm, or 7:00 AM alarm on weekends?") {
		t.Fatalf("two at 7: %q", msg(out))
	}
	// "My 7 o'clock alarm" heard as 19:00 still finds the 7 AM one, when there is no 7 PM one.
	a3 := newYorkAlarm(t)
	say(t, a3, map[string]any{"action": "set", "time": "07:00"})
	if m := msg(say(t, a3, map[string]any{"action": "delete", "time": "19:00"})); m != "Deleted your 7:00 AM alarm." {
		t.Fatalf("the other half of the day: %q", m)
	}
	if m := msg(say(t, a, map[string]any{"action": "skip", "time": "09:00"})); m != "You don't have a 9:00 AM alarm." {
		t.Fatalf("no such: %q", m)
	}
	if out := say(t, a, map[string]any{"action": "set", "time": "7:00", "days": []any{"someday"}}); out["success"] != false {
		t.Fatalf("bad day: %v", out)
	}
	// A one-time alarm skipped is turned off.
	a2 := newYorkAlarm(t)
	say(t, a2, map[string]any{"action": "set", "time": "07:00"})
	if m := msg(say(t, a2, map[string]any{"action": "skip"})); m != "OK, your 7:00 AM alarm won't ring tomorrow." || a2.List()[0].Enabled {
		t.Fatalf("skip once: %q %+v", m, a2.List())
	}
}

// The app and web create and edit alarms as stored data; bad values are refused, not stored.
func TestAlarmStoredData(t *testing.T) {
	a := newYorkAlarm(t)
	obj := func(s string) nodesettings.Object {
		var o nodesettings.Object
		if err := json.Unmarshal([]byte(s), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	var rej *nodesettings.ErrRejected
	if _, _, err := a.Create(context.Background(), "alarm", obj(`{"label":"x"}`), ""); !errors.As(err, &rej) {
		t.Fatalf("no time: %v", err)
	}
	if _, _, err := a.Create(context.Background(), "alarm", obj(`{"time":"7am"}`), ""); !errors.As(err, &rej) {
		t.Fatalf("bad time: %v", err)
	}
	key, rec, err := a.Create(context.Background(), "alarm", obj(`{"time":"6:05","days":"mon, wed"}`), "")
	if err != nil || !strings.Contains(string(rec), `"days":"mon,wed"`) || !strings.Contains(string(rec), `"enabled":true`) {
		t.Fatalf("create: %s %v", rec, err)
	}
	all := func(nodesettings.Object) bool { return true }
	if _, _, err := a.UpdateRecord("alarm", key, obj(`{"days":"funday"}`), all); !errors.As(err, &rej) {
		t.Fatalf("bad days: %v", err)
	}
	o, handled, err := a.UpdateRecord("alarm", key, obj(`{"time":"06:20","enabled":false,"days":"weekdays"}`), all)
	if !handled || err != nil {
		t.Fatal(err)
	}
	al, _ := alarmOf(o)
	if al.Time != "06:20" || al.Enabled || al.Days.String() != "mon,tue,wed,thu,fri" {
		t.Fatalf("edited: %+v", al)
	}
	sums, _ := a.Summaries(context.Background(), "alarm", []nodesettings.Object{o})
	if sums[0]["title"] != "6:20 AM" || sums[0]["subtitle"] != "weekdays • off" {
		t.Fatalf("summary %v", sums[0])
	}
	if _, _, err := a.UpdateRecord("alarm", key, obj(`{"then_briefing":"yes"}`), all); !errors.As(err, &rej) {
		t.Fatalf("then_briefing not a bool: %v", err)
	}
	o, _, err = a.UpdateRecord("alarm", key, obj(`{"then_briefing":true}`), all)
	if al, _ := alarmOf(o); err != nil || !al.ThenBriefing {
		t.Fatalf("then_briefing: %+v %v", al, err)
	}
	if sums, _ := a.Summaries(context.Background(), "alarm", []nodesettings.Object{o}); sums[0]["subtitle"] != "weekdays • off • then the briefing" {
		t.Fatalf("summary %v", sums[0])
	}
	if _, handled, _ := a.UpdateRecord("reminder", key, obj(`{}`), all); handled {
		t.Fatal("handled another command's record")
	}
}

func TestAlarmSnoozeLength(t *testing.T) {
	a := newYorkAlarm(t)
	if a.Snooze() != DefaultSnooze {
		t.Fatal(a.Snooze())
	}
	for v, want := range map[string]time.Duration{"5": 5 * time.Minute, " 12 ": 12 * time.Minute, "0": DefaultSnooze, "90": DefaultSnooze, "x": DefaultSnooze} {
		if err := a.Store.SetSecret(alarmSnoozeKey, v, "integration", "string", nil); err != nil {
			t.Fatal(err)
		}
		if got := a.Snooze(); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}

// The Runner's Save never resurrects an alarm deleted while it rang.
func TestAlarmSaveSkipsDeleted(t *testing.T) {
	a := newYorkAlarm(t)
	say(t, a, map[string]any{"action": "set", "time": "07:00"})
	al := a.List()[0]
	say(t, a, map[string]any{"action": "delete"})
	if a.Save(alarms.Alarm{ID: al.ID, Time: "07:00"}) || len(a.List()) != 0 {
		t.Fatal("a deleted alarm came back")
	}
}

// D13: a ring posts a card with a push and Snooze/Stop, to the household or NOTIFICATION_USER,
// unless the push is turned off; the buttons act only while that alarm rings.
func TestAlarmRingCardAndItsButtons(t *testing.T) {
	a := newYorkAlarm(t)
	al := alarms.Alarm{ID: "alm_1", Time: "06:50", Label: "School run"}
	card := a.RingCard(al)
	if card["title"] != "Alarm: School run" || card["summary"] != "Ringing now (6:50 AM)" || card["target_type"] != "household" ||
		card["create_push_notification"] != true || card["user_id"] != nil {
		t.Fatalf("card %v", card)
	}
	els := card["metadata"].(map[string]any)["interactive_elements"].([]any)
	if len(els) != 2 || els[0].(map[string]any)["callback"] != "snooze" || els[1].(map[string]any)["label"] != "Stop" {
		t.Fatalf("buttons %v", els)
	}
	set := func(k, v, typ string) {
		if err := a.Store.SetSecret(k, v, "integration", typ, nil); err != nil {
			t.Fatal(err)
		}
	}
	set(alarmUserKey, "7", "user")
	if c := a.RingCard(al); c["user_id"] != int64(7) || c["target_type"] != "user" {
		t.Fatalf("to a member: %v", c)
	}
	set(alarmPushKey, "false", "bool")
	if c := a.RingCard(al); c != nil {
		t.Fatalf("push off: %v", c)
	}

	// Nothing ringing (no runner): the tap says so.
	out, ok := a.Callback(map[string]any{"command_name": alarmName, "callback_name": "stop", "data": map[string]any{"alarm_id": "alm_1"}})
	if !ok || out["success"] != false || out["error"] != "That alarm isn't ringing anymore." {
		t.Fatalf("stop, nothing ringing: %v", out)
	}
}
