package builtins

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/alarms"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// Board tiles of the built-in commands (docs/PACKAGE-TILES.md "Built-in commands' tiles"): a
// built-in declares them in its schema's board_tiles, as a package does, and answers them here
// in Go, in the SDK's wire shapes (tile_data_to_dict). Their data is this node's own store, so
// every declaration says per_node (B2): jarvisd asks the tile's node, never any node.

// tileListRows is the SDK's TILE_LIST_ROWS: rows past it are counted in "more".
const tileListRows = 5

// tileDecl is one tile's declaration, BoardTile.to_dict() plus per_node.
func tileDecl(id, title, description, shape string, sizes []string, refresh int) map[string]any {
	return map[string]any{
		"id": id, "title": title, "description": description, "shape": shape, "sizes": sizes,
		"scope": "household", "params": []any{}, "refresh_seconds": refresh, "per_node": true,
	}
}

// withTiles puts tiles in a definition's command schema (report_tools' available_commands).
func withTiles(d node.ToolDef, tiles ...map[string]any) node.ToolDef {
	if d.Command == nil {
		d.Command = map[string]any{}
	}
	list := make([]any, len(tiles))
	for i, t := range tiles {
		list[i] = t
	}
	d.Command["board_tiles"] = list
	return d
}

var (
	shoppingTile = tileDecl("items", "Shopping list", "What's left to buy on the shopping list", "list", []string{"wide", "large"}, 120)
	todoTile     = tileDecl("tasks", "To-do list", "The open tasks on the to-do list", "list", []string{"wide", "large"}, 120)
	timersTile   = tileDecl("running", "Timers", "The running timers, counting down", "status", []string{"small", "wide"}, 60)
	alarmTile    = tileDecl("next", "Next alarm", "When the next alarm rings", "value", []string{"small", "wide"}, 600)
	// Personal (P2): a reminder has an owner, so each viewer sees their own and the unowned ones.
	reminderTile = func() map[string]any {
		d := tileDecl("upcoming", "Reminders", "Your upcoming reminders, soonest first", "list", []string{"wide", "large"}, 120)
		d["scope"] = "personal"
		return d
	}()
)

// Tiler is a built-in that answers its own board tiles.
type Tiler interface {
	// Tile is one of its tiles' data in its wire form, for user (a personal tile's viewer; nil
	// for a household tile); handled is false for another command's.
	Tile(command, tileID string, user *int64) (data map[string]any, handled bool, err error)
}

// TileSource answers the built-ins' tiles and asks Next (the sidecar's packages) for every other
// command's. It is nodesettings.Tiles' Source.
type TileSource struct {
	Tilers []Tiler
	Next   nodesettings.TileSource // nil: no packages
}

func (s *TileSource) TileData(ctx context.Context, command, tileID string, params json.RawMessage, uid *int64) (json.RawMessage, error) {
	for _, t := range s.Tilers {
		data, ok, err := t.Tile(command, tileID, uid)
		if !ok {
			continue
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(data)
	}
	if s.Next == nil {
		return nil, &nodesettings.TileError{Code: nodesettings.TileNotInstalled, Message: fmt.Sprintf("command '%s' not installed", command)}
	}
	return s.Next.TileData(ctx, command, tileID, params, uid)
}

func noTile(command, tileID string) error {
	return &nodesettings.TileError{Code: nodesettings.TileFailed, Message: fmt.Sprintf("'%s' has no tile '%s'", command, tileID)}
}

// upperFirst capitalises the first letter only ("iPhone charger" stays as it is).
func upperFirst(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}

// tileButton is a button's wire form (the SDK's TileButton.to_dict): a tap runs command's
// callback with data, as the viewer (P1, B3).
func tileButton(id, label, command, callback string, data map[string]any) map[string]any {
	return map[string]any{"id": id, "label": label, "command": command, "callback": callback, "data": data,
		"navigation_type": "stack"}
}

// tileCallback opens one of command's tile button callbacks (B4): ok is false for another
// command's, else out is the failure to answer, if any (the command turned off, a callback it
// doesn't have, or a missing value under key). Built-ins' callbacks answer as the sidecar's do.
func tileCallback(params map[string]any, command string, names map[string]string) (name, value string, out map[string]any, ok bool) {
	if params["command_name"] != command {
		return "", "", nil, false
	}
	if enabled, isBool := params["enabled"].(bool); isBool && !enabled {
		return "", "", map[string]any{"success": false, "error": "Command '" + command + "' not found on this node"}, true
	}
	name = pyStr(params["callback_name"])
	key, known := names[name]
	if !known {
		return "", "", map[string]any{"success": false, "error": "Callback '" + name + "' not registered on '" + command + "'"}, true
	}
	data, _ := params["data"].(map[string]any)
	v, _ := data[key].(string)
	if value = strings.TrimSpace(v); value == "" {
		return "", "", map[string]any{"success": false, "error": name + " requires " + key + "."}, true
	}
	return name, value, nil, true
}

// callbackResult is a command result as a callback's answer.
func callbackResult(out map[string]any) map[string]any {
	ok, _ := out["success"].(bool)
	msg, _ := out["message"].(string)
	var e any
	if !ok {
		e = cmpOrStr(pyStr(out["error"]), msg)
	}
	return map[string]any{"success": ok, "error": e, "context_data": map[string]any{"message": msg}}
}

// listTile is a list tile's wire form: the first rows, the rest counted.
func listTile(rows []map[string]any, empty string) map[string]any {
	more := max(0, len(rows)-tileListRows)
	return map[string]any{"shape": "list", "rows": rows[:min(len(rows), tileListRows)], "more": more, "empty": empty, "buttons": []any{}}
}

// Tile is the shopping list's "items": what's left to buy, as read() orders it.
func (s *Shopping) Tile(command, tileID string, _ *int64) (map[string]any, bool, error) {
	if command != shoppingName {
		return nil, false, nil
	}
	if tileID != "items" {
		return nil, true, noTile(command, tileID)
	}
	var open []rec
	for _, r := range s.records() {
		if r.truthy("item") && !r.truthy("checked") {
			open = append(open, r)
		}
	}
	slices.SortStableFunc(open, func(a, b rec) int {
		return strings.Compare(strings.ToLower(a.str("item")), strings.ToLower(b.str("item")))
	})
	rows := []map[string]any{}
	for _, r := range open {
		row := map[string]any{"title": upperFirst(r.str("item")),
			"buttons": []any{tileButton("bought", "Bought", shoppingName, "check_off", map[string]any{"item": r.str("item")})}}
		if q := r.quantity(); q > 1 {
			row["subtitle"] = "×" + strconv.Itoa(q)
		}
		rows = append(rows, row)
	}
	return listTile(rows, "Nothing to buy"), true, nil
}

// Tile is the to-do list's "tasks": the open tasks, oldest first, as read() orders them.
func (t *Todo) Tile(command, tileID string, _ *int64) (map[string]any, bool, error) {
	if command != todoName {
		return nil, false, nil
	}
	if tileID != "tasks" {
		return nil, true, noTile(command, tileID)
	}
	var open []rec
	for _, r := range t.records() {
		if r.truthy("task") && !r.truthy("completed") {
			open = append(open, r)
		}
	}
	slices.SortStableFunc(open, func(a, b rec) int { return strings.Compare(a.str("added_at"), b.str("added_at")) })
	rows := []map[string]any{}
	for _, r := range open {
		rows = append(rows, map[string]any{"title": r.str("task"),
			"buttons": []any{tileButton("done", "Done", todoName, "complete", map[string]any{"task": r.str("task")})}})
	}
	return listTile(rows, "Nothing to do"), true, nil
}

// Tile is check_timers' "running": the timer that ends first counting down (the app counts
// from ends_at), and how many more there are.
func (t *Timers) Tile(command, tileID string, _ *int64) (map[string]any, bool, error) {
	if command != "check_timers" {
		return nil, false, nil
	}
	if tileID != "running" {
		return nil, true, noTile(command, tileID)
	}
	active := t.Service.Active()
	if len(active) == 0 {
		return map[string]any{"shape": "status", "title": "Timers", "status": "None running", "icon": "timer-off-outline", "buttons": []any{}}, true, nil
	}
	slices.SortStableFunc(active, func(a, b map[string]any) int {
		return strings.Compare(fmt.Sprint(a["ends_at"]), fmt.Sprint(b["ends_at"]))
	})
	title := "Timer"
	if l, ok := labelOf(active[0]).(string); ok && l != "" {
		title = upperFirst(l)
	}
	status := "Running"
	if n := len(active) - 1; n > 0 {
		status = fmt.Sprintf("Running, and %d more", n)
	}
	cancel := tileButton("cancel", "Cancel", "check_timers", "cancel", map[string]any{"timer_id": active[0]["timer_id"]})
	return map[string]any{"shape": "status", "title": title, "status": status, "icon": "timer-outline",
		"ends_at": active[0]["ends_at"], "buttons": []any{cancel}}, true, nil
}

// Tile is the alarm's "next": the enabled alarm that rings first, in the household's zone.
func (a *Alarm) Tile(command, tileID string, _ *int64) (map[string]any, bool, error) {
	if command != alarmName {
		return nil, false, nil
	}
	if tileID != "next" {
		return nil, true, noTile(command, tileID)
	}
	now := a.now()
	var first alarms.Alarm
	var at time.Time
	for _, al := range a.all() {
		if next, ok := al.Next(now, a.loc()); ok && (at.IsZero() || next.Before(at)) {
			first, at = al, next
		}
	}
	if at.IsZero() {
		return map[string]any{"shape": "value", "notice": "No alarms set", "buttons": []any{}}, true, nil
	}
	d := map[string]any{"shape": "value", "value": at.In(a.loc()).Format("3:04 PM"), "label": upperFirst(a.when(at)),
		"icon": "alarm", "buttons": []any{tileButton("skip", "Skip", alarmName, "skip", map[string]any{"alarm_id": first.ID})}}
	if first.Label != "" {
		d["detail"] = first.Label
	}
	return d, true, nil
}

// Tile is the reminder's "upcoming": the viewer's reminders not yet announced, soonest first,
// with when each is due (a snoozed one at its snooze time).
func (r *Reminder) Tile(command, tileID string, user *int64) (map[string]any, bool, error) {
	if command != reminderName {
		return nil, false, nil
	}
	if tileID != "upcoming" {
		return nil, true, noTile(command, tileID)
	}
	type row struct {
		at  time.Time
		row map[string]any
	}
	var list []row
	for _, d := range r.pending(user) {
		at, iso := time.Time{}, d.DueAt
		if t, _, ok := pyFromISO(d.DueAt); ok {
			at = t
		}
		if d.SnoozeUntil != nil {
			if t, _, ok := pyFromISO(*d.SnoozeUntil); ok && t.After(at) {
				at, iso = t, *d.SnoozeUntil
			}
		}
		when := upperFirst(r.human(iso))
		if d.Recurrence != nil {
			when += ", " + *d.Recurrence
		}
		list = append(list, row{at, map[string]any{"title": upperFirst(d.Text), "subtitle": when}})
	}
	slices.SortStableFunc(list, func(a, b row) int { return a.at.Compare(b.at) })
	rows := make([]map[string]any, len(list))
	for i, l := range list {
		rows[i] = l.row
	}
	return listTile(rows, "No reminders"), true, nil
}

// Callback is the shopping tile's Bought (B4): check_off checks data.item off.
func (s *Shopping) Callback(params map[string]any) (map[string]any, bool) {
	_, item, out, ok := tileCallback(params, shoppingName, map[string]string{"check_off": "item"})
	if !ok || out != nil {
		return out, ok
	}
	return callbackResult(s.checkOff([]string{item})), true
}

// Callback is the timers tile's Cancel (B4): cancel stops data.timer_id.
func (t *Timers) Callback(params map[string]any) (map[string]any, bool) {
	_, id, out, ok := tileCallback(params, "check_timers", map[string]string{"cancel": "timer_id"})
	if !ok || out != nil {
		return out, ok
	}
	if !t.Service.Cancel(id) {
		return map[string]any{"success": false, "error": "That timer already ended.",
			"context_data": map[string]any{"message": "That timer already ended."}}, true
	}
	return map[string]any{"success": true, "error": nil, "context_data": map[string]any{"message": "Timer cancelled."}}, true
}

// Callback is the next alarm's Skip (B4): skip skips data.alarm_id's next ring; and the ring
// push's Snooze and Stop (D13), which act only while that alarm rings.
func (a *Alarm) Callback(params map[string]any) (map[string]any, bool) {
	name, id, out, ok := tileCallback(params, alarmName, map[string]string{"skip": "alarm_id", "snooze": "alarm_id", "stop": "alarm_id"})
	if !ok || out != nil {
		return out, ok
	}
	if name != "skip" {
		o, msg := alarms.Snoozed, fmt.Sprintf("Snoozed for %d minutes.", int(a.Snooze()/time.Minute))
		if name == "stop" {
			o, msg = alarms.Stopped, "Alarm stopped."
		}
		ok := a.Runner != nil && a.Runner.ActOn(id, o)
		if !ok {
			msg = "That alarm isn't ringing anymore."
		}
		// inbox is what the app's result screen shows after the card's tap (navigation "stack").
		cd := map[string]any{"message": msg, "inbox": map[string]any{"title": msg, "body": ""}}
		if !ok {
			return map[string]any{"success": false, "error": msg, "context_data": cd}, true
		}
		return map[string]any{"success": true, "error": nil, "context_data": cd}, true
	}
	for _, al := range a.all() {
		if al.ID == id {
			defer a.changed()
			return callbackResult(a.skip(al)), true
		}
	}
	return map[string]any{"success": false, "error": "That alarm is gone.",
		"context_data": map[string]any{"message": "That alarm is gone."}}, true
}
