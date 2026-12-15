package builtins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/timers"
)

type fakeNext struct{ calls []string }

func (f *fakeNext) TileData(_ context.Context, command, tileID string, _ json.RawMessage, _ *int64) (json.RawMessage, error) {
	f.calls = append(f.calls, command+"/"+tileID)
	return json.RawMessage(`{"shape":"value","value":"57°"}`), nil
}

func tileJSON(t *testing.T, s *TileSource, command, tileID string) map[string]any {
	t.Helper()
	raw, err := s.TileData(context.Background(), command, tileID, nil, nil)
	if err != nil {
		t.Fatalf("%s/%s: %v", command, tileID, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBuiltinTiles(t *testing.T) {
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	tick := func() time.Time { clock = clock.Add(time.Second); return clock }
	shop := &Shopping{Store: st, Now: tick}
	todo := &Todo{Store: st, Now: tick}
	svc := &timers.Service{Path: filepath.Join(t.TempDir(), "timers.json")}
	tm := &Timers{Service: svc, Store: st}
	al := newYorkAlarm(t)
	next := &fakeNext{}
	src := &TileSource{Tilers: []Tiler{shop, todo, tm, al}, Next: next}

	// Empty: each tile says so in its own shape.
	if d := tileJSON(t, src, "shopping_list", "items"); d["shape"] != "list" || d["empty"] != "Nothing to buy" || len(d["rows"].([]any)) != 0 {
		t.Fatalf("empty shopping = %v", d)
	}
	if d := tileJSON(t, src, "check_timers", "running"); d["status"] != "None running" || d["ends_at"] != nil {
		t.Fatalf("no timers = %v", d)
	}
	if d := tileJSON(t, src, "alarm", "next"); d["notice"] != "No alarms set" {
		t.Fatalf("no alarms = %v", d)
	}

	// Shopping: the open items alphabetically, five rows, the rest counted; checked ones left out.
	shop.add([]string{"milk", "eggs", "bread", "apples", "flour", "sugar", "rice"}, nil, false)
	if r, ok := shop.find("milk"); !ok {
		t.Fatal("no milk")
	} else {
		setJSON(&r.obj, "quantity", 2)
		if err := st.SaveData(shoppingName, r.key, r.obj, nil); err != nil {
			t.Fatal(err)
		}
	}
	shop.checkOff([]string{"rice"})
	d := tileJSON(t, src, "shopping_list", "items")
	rows := d["rows"].([]any)
	if len(rows) != 5 || d["more"] != float64(1) || rows[0].(map[string]any)["title"] != "Apples" {
		t.Fatalf("shopping = %v", d)
	}
	if r := rows[4].(map[string]any); r["title"] != "Milk" || r["subtitle"] != "×2" {
		t.Fatalf("milk row = %v", r)
	}

	// To-do: oldest first, completed ones left out.
	todo.add([]string{"call the plumber", "renew passport", "water plants"}, nil)
	todo.setCompleted([]string{"renew passport"}, true)
	d = tileJSON(t, src, "todo_list", "tasks")
	if rows := d["rows"].([]any); len(rows) != 2 || rows[0].(map[string]any)["title"] != "call the plumber" || d["more"] != float64(0) {
		t.Fatalf("todo = %v", d)
	}

	// Timers: the first to end counts down, the rest counted.
	pasta := "pasta"
	if _, err := svc.Set(600, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(300, &pasta); err != nil {
		t.Fatal(err)
	}
	d = tileJSON(t, src, "check_timers", "running")
	if d["title"] != "Pasta" || d["status"] != "Running, and 1 more" || d["ends_at"] == nil {
		t.Fatalf("timers = %v", d)
	}

	// Alarm: the enabled one that rings first (now is Monday 22:00 in New York).
	say(t, al, map[string]any{"action": "set", "time": "6:50", "days": []any{"weekdays"}})
	say(t, al, map[string]any{"action": "set", "time": "05:30", "days": []any{"saturday"}, "label": "fishing"})
	d = tileJSON(t, src, "alarm", "next")
	if d["value"] != "6:50 AM" || d["label"] != "Tomorrow" || d["detail"] != nil {
		t.Fatalf("alarm = %v", d)
	}

	// Another tile of a built-in fails; every other command goes to the packages.
	_, err = src.TileData(context.Background(), "shopping_list", "nope", nil, nil)
	var te *nodesettings.TileError
	if !errors.As(err, &te) || te.Code != nodesettings.TileFailed {
		t.Fatalf("unknown tile err = %v", err)
	}
	if d := tileJSON(t, src, "get_weather", "now"); d["value"] != "57°" || fmt.Sprint(next.calls) != "[get_weather/now]" {
		t.Fatalf("package tile = %v, calls %v", d, next.calls)
	}
	_, err = (&TileSource{}).TileData(context.Background(), "get_weather", "now", nil, nil)
	if !errors.As(err, &te) || te.Code != nodesettings.TileNotInstalled {
		t.Fatalf("no sidecar err = %v", err)
	}
}

// The declarations reach report_tools as a package's do, each per_node.
func TestBuiltinTileDeclarations(t *testing.T) {
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	tm := &Timers{Service: &timers.Service{Path: filepath.Join(t.TempDir(), "t.json")}, Store: st}
	ctx := context.Background()
	want := map[string]string{"shopping_list": "items", "todo_list": "tasks", "check_timers": "running", "alarm": "next"}
	got := map[string]string{}
	for _, a := range [][]node.ToolDef{(&Shopping{Store: st}).Available(ctx), (&Todo{Store: st}).Available(ctx), tm.Available(ctx), (&Alarm{Store: st}).Available(ctx)} {
		for _, d := range a {
			tiles, _ := d.Command["board_tiles"].([]any)
			for _, x := range tiles {
				m := x.(map[string]any)
				if m["per_node"] != true {
					t.Fatalf("%s tile not per_node: %v", d.Name, m)
				}
				got[d.Name] = m["id"].(string)
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("tiles = %v, want %v", got, want)
	}
}

// Reminders' "upcoming" is personal: the viewer's own and the unowned ones, soonest first (a
// snoozed one at its snooze time), past five counted; an announced one is gone.
func TestReminderTile(t *testing.T) {
	r, now := newYorkReminder(t) // Tuesday 2026-10-27 noon
	src := &TileSource{Tilers: []Tiler{r}}
	ask := func(user *int64) map[string]any {
		raw, err := src.TileData(context.Background(), "reminder", "upcoming", nil, user)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	if d := ask(nil); d["shape"] != "list" || d["empty"] != "No reminders" || len(d["rows"].([]any)) != 0 {
		t.Fatalf("empty = %v", d)
	}
	me, other := int64(1), int64(2)
	daily := "daily"
	r.create("take the bins out", now.Add(30*time.Hour), &daily, &me) // tomorrow 6 PM
	r.create("call mum", now.Add(2*time.Hour), nil, nil)              // today 2 PM, unowned
	r.create("dentist", now.Add(3*time.Hour), nil, &other)
	snoozed := r.create("water plants", now.Add(time.Hour), nil, &me) // 1 PM, snoozed to 4 PM
	until := pyISO(now.Add(4 * time.Hour))
	snoozed.SnoozeUntil = &until
	r.save(snoozed)
	done := r.create("old one", now.Add(time.Minute), nil, &me)
	done.Announced = true
	r.save(done)

	d := ask(&me)
	var got []string
	for _, x := range d["rows"].([]any) {
		m := x.(map[string]any)
		got = append(got, fmt.Sprint(m["title"], " | ", m["subtitle"]))
	}
	want := "[Call mum | Today at 2:00 PM Water plants | Today at 4:00 PM Take the bins out | Tomorrow at 6:00 PM, daily]"
	if fmt.Sprint(got) != want {
		t.Fatalf("rows = %v\nwant %v", got, want)
	}
	if d := ask(&other); len(d["rows"].([]any)) != 2 {
		t.Fatalf("other's rows = %v", d["rows"])
	}
	for i := range 5 {
		r.create(fmt.Sprint("extra ", i), now.Add(time.Duration(50+i)*time.Hour), nil, &me)
	}
	if d := ask(&me); len(d["rows"].([]any)) != 5 || d["more"] != float64(3) {
		t.Fatalf("more = %v", d)
	}
	decl := r.Available(context.Background())[0].Command["board_tiles"].([]any)[0].(map[string]any)
	if decl["id"] != "upcoming" || decl["scope"] != "personal" || decl["per_node"] != true {
		t.Fatalf("declaration = %v", decl)
	}
}

// B4: each built-in tile's buttons run its own callbacks, and the tile shows the result.
func TestBuiltinTileButtons(t *testing.T) {
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	shop := &Shopping{Store: st}
	todo := &Todo{Store: st}
	svc := &timers.Service{Path: filepath.Join(t.TempDir(), "timers.json")}
	tm := &Timers{Service: svc, Store: st}
	al := newYorkAlarm(t) // Monday 22:00
	src := &TileSource{Tilers: []Tiler{shop, todo, tm, al}}
	type callbacker interface {
		Callback(map[string]any) (map[string]any, bool)
	}
	// tap sends a button as the app does (POST …/callbacks, then the node's callback params).
	tap := func(c callbacker, b any) map[string]any {
		t.Helper()
		m := b.(map[string]any)
		out, ok := c.Callback(map[string]any{"command_name": m["command"], "callback_name": m["callback"], "data": m["data"]})
		if !ok {
			t.Fatalf("%v not handled", m)
		}
		if out["success"] != true {
			t.Fatalf("%v: %v", m, out)
		}
		return out
	}
	button := func(d map[string]any) any { return d["buttons"].([]any)[0] }
	rowButton := func(d map[string]any, i int) any {
		return d["rows"].([]any)[i].(map[string]any)["buttons"].([]any)[0]
	}

	shop.add([]string{"milk", "eggs"}, nil, false)
	d := tileJSON(t, src, "shopping_list", "items")
	if b := rowButton(d, 1).(map[string]any); b["label"] != "Bought" || fmt.Sprint(b["data"]) != "map[item:milk]" {
		t.Fatalf("milk's button = %v", b)
	}
	tap(shop, rowButton(d, 1))
	if rows := tileJSON(t, src, "shopping_list", "items")["rows"].([]any); len(rows) != 1 || rows[0].(map[string]any)["title"] != "Eggs" {
		t.Fatalf("after Bought: %v", rows)
	}

	todo.add([]string{"call the plumber", "water plants"}, nil)
	tap(todo, rowButton(tileJSON(t, src, "todo_list", "tasks"), 0))
	if rows := tileJSON(t, src, "todo_list", "tasks")["rows"].([]any); len(rows) != 1 || rows[0].(map[string]any)["title"] != "water plants" {
		t.Fatalf("after Done: %v", rows)
	}

	if _, err := svc.Set(300, nil); err != nil {
		t.Fatal(err)
	}
	tap(tm, button(tileJSON(t, src, "check_timers", "running")))
	if d := tileJSON(t, src, "check_timers", "running"); d["status"] != "None running" || len(d["buttons"].([]any)) != 0 {
		t.Fatalf("after Cancel: %v", d)
	}

	say(t, al, map[string]any{"action": "set", "time": "6:50", "days": []any{"weekdays"}})
	tap(al, button(tileJSON(t, src, "alarm", "next")))
	if d := tileJSON(t, src, "alarm", "next"); d["value"] != "6:50 AM" || d["label"] != "Wednesday" {
		t.Fatalf("after Skip: %v", d) // Tuesday's ring skipped
	}

	// Refused: another command's (not handled), a callback it doesn't have, no value, turned off.
	if _, ok := shop.Callback(map[string]any{"command_name": "todo_list", "callback_name": "check_off"}); ok {
		t.Fatal("shopping answered the to-do list's callback")
	}
	for _, p := range []map[string]any{
		{"command_name": "shopping_list", "callback_name": "delete_all", "data": map[string]any{"item": "eggs"}},
		{"command_name": "shopping_list", "callback_name": "check_off", "data": map[string]any{}},
		{"command_name": "shopping_list", "callback_name": "check_off", "data": map[string]any{"item": "eggs"}, "enabled": false},
	} {
		if out, ok := shop.Callback(p); !ok || out["success"] != false {
			t.Fatalf("%v = %v", p, out)
		}
	}
	if out, _ := tm.Callback(map[string]any{"command_name": "check_timers", "callback_name": "cancel", "data": map[string]any{"timer_id": "gone"}}); out["success"] != false {
		t.Fatalf("an ended timer = %v", out)
	}
}
