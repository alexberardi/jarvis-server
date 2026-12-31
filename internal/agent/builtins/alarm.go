package builtins

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/alarms"
	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// Alarm is the alarm command (docs/ALARMS.md): the node's alarms, one record each in its
// store under "alarm" (D3), anyone's to set and change (D4: no speaker needed), and the
// alarms.Runner's list. The app and web create and edit them as stored data.
type Alarm struct {
	Store  *nodesettings.Store
	Log    *slog.Logger
	Now    func() time.Time      // nil: time.Now
	Loc    func() *time.Location // the household's zone; nil: time.Local
	Runner *alarms.Runner        // woken on every change; nil: none

	mu sync.Mutex // one change at a time: the runner, the command and the app read, then write
}

const (
	alarmName      = "alarm"
	alarmStorage   = "alarm"
	alarmSnoozeKey = "DEFAULT_SNOOZE_LENGTH"
	alarmPushKey   = "ALARM_PUSH_NOTIFICATIONS" // on unless turned off (D13)
	alarmUserKey   = "NOTIFICATION_USER"        // the push's member; empty: the household (D4)
	// DefaultSnooze is the snooze without DEFAULT_SNOOZE_LENGTH: a bedside clock's 9 minutes.
	DefaultSnooze = 9 * time.Minute
)

func (a *Alarm) Available(context.Context) []node.ToolDef {
	return []node.ToolDef{withTiles(def(alarmName), alarmTile)}
}

func (a *Alarm) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Zone is the household's zone the alarms use (the reminders share it).
func (a *Alarm) Zone() *time.Location { return a.loc() }

func (a *Alarm) loc() *time.Location {
	if a.Loc != nil {
		if l := a.Loc(); l != nil {
			return l
		}
	}
	return time.Local
}

func (a *Alarm) log() *slog.Logger {
	if a.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return a.Log
}

func alarmOf(o nodesettings.Object) (alarms.Alarm, bool) {
	b, _ := json.Marshal(o)
	var al alarms.Alarm
	return al, json.Unmarshal(b, &al) == nil && al.ID != ""
}

func alarmObject(al alarms.Alarm) nodesettings.Object {
	b, _ := json.Marshal(al)
	var o nodesettings.Object
	_ = json.Unmarshal(b, &o)
	return o
}

// List is the alarms in the order they were set (the Runner's List).
func (a *Alarm) List() []alarms.Alarm {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.all()
}

func (a *Alarm) all() []alarms.Alarm {
	var out []alarms.Alarm
	for _, rec := range a.Store.Records(alarmStorage, a.now()) {
		if al, ok := alarmOf(rec.Data); ok {
			out = append(out, al)
		}
	}
	return out
}

// Save writes back an alarm that still exists (the Runner's Save): false if it was deleted.
func (a *Alarm) Save(al alarms.Alarm) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.Store.Data(alarmStorage, al.ID, a.now()); !ok {
		return false
	}
	return a.save(al)
}

func (a *Alarm) save(al alarms.Alarm) bool {
	if err := a.Store.SaveData(alarmStorage, al.ID, alarmObject(al), nil); err != nil {
		a.log().Warn("alarm: not saved", "id", al.ID, "err", err)
		return false
	}
	return true
}

func (a *Alarm) changed() {
	if a.Runner != nil {
		a.Runner.Wake()
	}
}

// Snooze is DEFAULT_SNOOZE_LENGTH in minutes, else DefaultSnooze (the Runner's Snooze).
func (a *Alarm) Snooze() time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(a.Store.Secret(alarmSnoozeKey, "integration", nil))); err == nil && n > 0 && n <= 60 {
		return time.Duration(n) * time.Minute
	}
	return DefaultSnooze
}

// clockOf normalises "6:30", "06:30" and "18:30" to "HH:MM"; false for anything else.
func clockOf(s string) (string, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.Format("15:04"), true
}

// SpokenTime is an alarm's time aloud: "6:50 AM".
func SpokenTime(clock string) string { return spoken(clock) }

func spoken(clock string) string {
	t, err := time.Parse("15:04", clock)
	if err != nil {
		return clock
	}
	return t.Format("3:04 PM")
}

// when is the next ring aloud, from now: "today", "tomorrow", else its weekday (always within
// the week).
func (a *Alarm) when(next time.Time) string {
	loc := a.loc()
	y, m, d := a.now().In(loc).Date()
	switch next.In(loc).Format(time.DateOnly) {
	case time.Date(y, m, d, 12, 0, 0, 0, loc).Format(time.DateOnly):
		return "today"
	case time.Date(y, m, d+1, 12, 0, 0, 0, loc).Format(time.DateOnly):
		return "tomorrow"
	}
	return next.In(loc).Weekday().String()
}

// describe is an alarm aloud: "6:50 AM alarm on weekdays", "gym alarm at 8:15 AM (off)".
func describe(al alarms.Alarm) string {
	s := spoken(al.Time) + " alarm"
	if al.Label != "" {
		s = al.Label + " alarm at " + spoken(al.Time)
	}
	switch d := al.Days.Say(); d {
	case "":
	case "every day":
		s += " every day"
	default:
		s += " on " + d
	}
	if !al.Enabled {
		s += " (off)"
	}
	return s
}

// --- the command ---

func (a *Alarm) Call(_ context.Context, name string, args map[string]any, _ node.Request) (map[string]any, bool) {
	if name != alarmName {
		return nil, false
	}
	if out := validated(def(name), args); out != nil {
		return out, true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	action, _ := args["action"].(string)
	if action == "list" {
		return a.list(), true
	}
	defer a.changed()
	if action == "set" {
		return a.set(args), true
	}
	al, out := a.pick(args)
	if out != nil {
		return out, true
	}
	switch action {
	case "delete":
		if _, err := a.Store.DeleteData(alarmStorage, al.ID); err != nil {
			return failure(err.Error(), map[string]any{}), true
		}
		return done("Deleted your " + describe(al) + "."), true
	case "enable", "disable":
		al.Enabled = action == "enable"
		al.SnoozeUntil, al.SkipDate = "", ""
		a.save(al)
		if !al.Enabled {
			return done("Your " + spoken(al.Time) + " alarm is off."), true
		}
		next, _ := al.Next(a.now(), a.loc())
		return done(fmt.Sprintf("Your %s alarm is on. It rings %s.", spoken(al.Time), a.when(next))), true
	}
	return a.skip(al), true // skip
}

func done(msg string) map[string]any { return finish(map[string]any{"message": msg}, true, false) }

func (a *Alarm) set(args map[string]any) map[string]any {
	raw, _ := args["time"].(string)
	clock, ok := clockOf(raw)
	if !ok {
		q := "What time should the alarm be?"
		return finish(map[string]any{"error": q, "message": q}, false, true)
	}
	days, err := daysArg(args["days"])
	if err != nil {
		return failure(err.Error(), map[string]any{})
	}
	label, _ := args["label"].(string)
	al := alarms.Alarm{ID: "alm_" + newHex(4), Time: clock, Days: days, Label: strings.TrimSpace(label), Enabled: true,
		CreatedAt: a.now().UTC().Format(time.RFC3339)}
	if !a.save(al) {
		return failure("The alarm couldn't be saved.", map[string]any{})
	}
	a.log().Info("alarm: set", "id", al.ID, "time", al.Time, "days", al.Days.String())
	next, _ := al.Next(a.now(), a.loc())
	msg := fmt.Sprintf("Alarm set for %s %s.", spoken(clock), a.when(next))
	if d := days.Say(); d != "" {
		msg = fmt.Sprintf("Alarm set for %s, %s. The next one is %s.", spoken(clock), d, a.when(next))
	}
	return finish(map[string]any{"alarm_id": al.ID, "time": clock, "days": days.String(), "message": msg}, true, false)
}

func daysArg(v any) (alarms.Days, error) {
	var parts []string
	switch d := v.(type) {
	case []any:
		for _, x := range d {
			parts = append(parts, fmt.Sprint(x))
		}
	case string:
		parts = append(parts, d)
	}
	return alarms.ParseDays(strings.Join(parts, ","))
}

// pick is the alarm args name, by its time and label, or the only one there is; out is the
// answer when there is no such alarm or more than one.
func (a *Alarm) pick(args map[string]any) (alarms.Alarm, map[string]any) {
	all := a.all()
	if len(all) == 0 {
		return alarms.Alarm{}, done("You don't have any alarms.")
	}
	clock, hasTime := "", false
	if raw, ok := args["time"].(string); ok && raw != "" {
		if clock, hasTime = clockOf(raw); !hasTime {
			return alarms.Alarm{}, failure("I didn't understand the time "+raw+".", map[string]any{})
		}
	}
	label, _ := args["label"].(string)
	find := func(clock string) []alarms.Alarm {
		var match []alarms.Alarm
		for _, al := range all {
			if (!hasTime || al.Time == clock) && (label == "" || strings.EqualFold(al.Label, label)) {
				match = append(match, al)
			}
		}
		return match
	}
	match := find(clock)
	if len(match) == 0 && hasTime {
		// "my 7 o'clock alarm" says no AM or PM: the model's guess may be the other half of the day.
		t, _ := time.Parse("15:04", clock)
		match = find(t.Add(12 * time.Hour).Format("15:04"))
	}
	switch {
	case len(match) == 1:
		return match[0], nil
	case len(match) == 0:
		return alarms.Alarm{}, done("You don't have a " + spoken(clock) + " alarm.")
	}
	names := make([]string, len(match))
	for i, al := range match {
		names[i] = describe(al)
	}
	q := "Which alarm: " + strings.Join(names, ", or ") + "?"
	return alarms.Alarm{}, finish(map[string]any{"error": q, "message": q}, false, true)
}

// skip skips al's next ring; a one-time alarm is simply turned off.
func (a *Alarm) skip(al alarms.Alarm) map[string]any {
	next, ok := al.Next(a.now(), a.loc())
	if !ok {
		return done("Your " + spoken(al.Time) + " alarm is already off.")
	}
	if len(al.Days) == 0 {
		al.Enabled = false
		a.save(al)
		return done("OK, your " + spoken(al.Time) + " alarm won't ring " + a.when(next) + ".")
	}
	al.SkipDate, al.SnoozeUntil = next.In(a.loc()).Format(time.DateOnly), ""
	a.save(al)
	after, _ := al.Next(next, a.loc())
	return done(fmt.Sprintf("OK, skipping %s's %s alarm. It rings again %s.", a.when(next), spoken(al.Time), a.when(after)))
}

func (a *Alarm) list() map[string]any {
	all := a.all()
	if len(all) == 0 {
		return done("You don't have any alarms.")
	}
	names := make([]string, len(all))
	for i, al := range all {
		names[i] = describe(al)
	}
	head := "You have one alarm: "
	if len(all) > 1 {
		head = fmt.Sprintf("You have %d alarms: ", len(all))
	}
	return done(head + strings.Join(names, "; ") + ".")
}

// Secrets are the ring's push and the snooze length, for the app's settings.
func (a *Alarm) Secrets(command string) []nodesettings.SecretSpec {
	if command != alarmName {
		return nil
	}
	return []nodesettings.SecretSpec{{Key: alarmPushKey, Scope: "integration", ValueType: "bool", FriendlyName: "Push when it rings",
		Description: "Send a push with Snooze and Stop to a phone when an alarm rings (on unless turned off)"},
		{Key: alarmUserKey, Scope: "integration", ValueType: "user", FriendlyName: "Push to",
			Description: "Who gets the push when an alarm rings; nobody picked: the whole household"},
		{Key: alarmSnoozeKey, Scope: "integration", ValueType: "string", FriendlyName: "Snooze length (minutes)",
			Description: fmt.Sprintf("How long Snooze waits before the alarm rings again, in minutes (1-60; default %d)", int(DefaultSnooze/time.Minute))}}
}

// --- the app's and web's Stored data ---

func (a *Alarm) DataCommands() []nodesettings.DataCommand {
	return []nodesettings.DataCommand{browserDef(alarmName)}
}

// Summaries is display_summary: the time and label, how it repeats, off.
func (a *Alarm) Summaries(_ context.Context, _ string, records []nodesettings.Object) ([]map[string]any, error) {
	out := make([]map[string]any, len(records))
	for i, o := range records {
		al, ok := alarmOf(o)
		if !ok {
			continue
		}
		title := spoken(al.Time)
		if al.Label != "" {
			title += " · " + al.Label
		}
		sub := al.Days.Say()
		if sub == "" {
			sub = "Once"
		}
		if !al.Enabled {
			sub += " • off"
		} else if al.SkipDate != "" {
			sub += " • skipping " + al.SkipDate
		}
		if al.ThenBriefing {
			sub += " • then the briefing"
		}
		out[i] = map[string]any{"title": title, "subtitle": sub, "icon": "alarm"}
	}
	return out, nil
}

// applyFields is a create's or an edit's values checked and applied to al.
func applyFields(al *alarms.Alarm, o nodesettings.Object) error {
	if v, ok := o.Get("time"); ok {
		var s string
		_ = json.Unmarshal(v, &s)
		clock, ok := clockOf(s)
		if !ok {
			return &nodesettings.ErrRejected{Message: "Time must be HH:MM, 24-hour (e.g. 06:50)"}
		}
		al.Time = clock
	}
	if v, ok := o.Get("days"); ok {
		var d alarms.Days
		if err := json.Unmarshal(v, &d); err != nil {
			return &nodesettings.ErrRejected{Message: "Repeat: " + err.Error() + " (use day names, weekdays, weekends or daily)"}
		}
		al.Days = d
	}
	if v, ok := o.Get("label"); ok {
		_ = json.Unmarshal(v, &al.Label)
	}
	if v, ok := o.Get("enabled"); ok {
		if err := json.Unmarshal(v, &al.Enabled); err != nil {
			return &nodesettings.ErrRejected{Message: "On must be true or false"}
		}
	}
	if v, ok := o.Get("then_briefing"); ok {
		if err := json.Unmarshal(v, &al.ThenBriefing); err != nil {
			return &nodesettings.ErrRejected{Message: "Then the morning briefing must be true or false"}
		}
	}
	if v, ok := o.Get("skip_date"); ok {
		var s string
		_ = json.Unmarshal(v, &s)
		if _, err := time.Parse(time.DateOnly, s); s != "" && err != nil {
			return &nodesettings.ErrRejected{Message: "Skipping must be a date, YYYY-MM-DD"}
		}
		al.SkipDate = s
	}
	return nil
}

// Create is the app's and web's "Add": a time, and optionally days, a label and on.
func (a *Alarm) Create(_ context.Context, command string, values nodesettings.Object, _ json.Number) (string, json.RawMessage, error) {
	if command != alarmName {
		return "", nil, fmt.Errorf("no command %q", command)
	}
	if _, ok := values.Get("time"); !ok {
		return "", nil, &nodesettings.ErrRejected{Message: "An alarm needs a time"}
	}
	al := alarms.Alarm{ID: "alm_" + newHex(4), Enabled: true, CreatedAt: a.now().UTC().Format(time.RFC3339)}
	if err := applyFields(&al, values); err != nil {
		return "", nil, err
	}
	a.mu.Lock()
	ok := a.save(al)
	a.mu.Unlock()
	if !ok {
		return "", nil, fmt.Errorf("alarm not saved")
	}
	a.changed()
	b, _ := json.Marshal(al)
	return al.ID, b, nil
}

// UpdateRecord is the app's and web's edits, checked: a bad time or repeat is refused rather
// than stored where the Runner would skip it.
func (a *Alarm) UpdateRecord(command, key string, patch nodesettings.Object, visible func(nodesettings.Object) bool) (nodesettings.Object, bool, error) {
	if command != alarmName {
		return nodesettings.Object{}, false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	o, found := a.Store.Data(alarmStorage, key, a.now())
	al, ok := alarmOf(o)
	if !found || !ok || !visible(o) {
		return nodesettings.Object{}, true, &nodesettings.ErrRejected{Message: "Alarm " + key + " not found"}
	}
	if err := applyFields(&al, patch); err != nil {
		return nodesettings.Object{}, true, err
	}
	if !a.save(al) {
		return nodesettings.Object{}, true, fmt.Errorf("alarm not saved")
	}
	defer a.changed()
	return alarmObject(al), true, nil
}

// RingCard is the inbox item, with its push, that a ring of al posts (D13): Snooze and Stop run
// this command's callbacks on the node. nil when the push is turned off.
func (a *Alarm) RingCard(al alarms.Alarm) map[string]any {
	if slices.Contains([]string{"false", "0", "no", "off"}, strings.ToLower(strings.TrimSpace(a.Store.Secret(alarmPushKey, "integration", nil)))) {
		return nil
	}
	title := "Alarm"
	if al.Label != "" {
		title = "Alarm: " + al.Label
	}
	data := map[string]any{"alarm_id": al.ID}
	summary := "Ringing now (" + spoken(al.Time) + ")"
	card := map[string]any{"title": title, "summary": summary, "body": summary, "category": "alarm",
		"create_push_notification": true, "target_type": "household", "dedupe_key": "alarm:" + al.ID + ":" + a.now().UTC().Format(time.RFC3339),
		"metadata": map[string]any{"interactive_elements": []any{
			tileButton("snooze", "Snooze", alarmName, "snooze", data),
			tileButton("stop", "Stop", alarmName, "stop", data),
		}}}
	if id, err := strconv.ParseInt(strings.TrimSpace(a.Store.Secret(alarmUserKey, "integration", nil)), 10, 64); err == nil && id > 0 {
		card["user_id"], card["target_type"] = id, "user"
	}
	return card
}
