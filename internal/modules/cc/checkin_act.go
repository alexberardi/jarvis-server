package cc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// What the check-in does on its own once an item is sorted (decision
// 2026-12-16-checkin-drafts-and-reminders): a reply draft asked of the email command, which posts
// it to the member's inbox with Send and Ignore (nothing is sent without the tap), and a silent
// reminder for a deadline: a push and an inbox entry from the server, never spoken on a node.

// checkinAct is what the sort asked for on one item.
type checkinAct struct {
	Reply bool   // mail from a real person waiting for an answer
	Due   string // a deadline's date, YYYY-MM-DD
}

const (
	checkinDraftCallback   = "checkin_draft"   // the email command's @callback: draft a reply to one message
	checkinDraftMax        = 5                 // drafts asked for in one run; each waits on the node's model
	checkinRemindHour      = 9                 // a reminder goes at 9 in the morning, the day before the deadline
	checkinRemoveMax       = 5                 // Remove buttons on one brief
	checkinCallbackCommand = "checkin"         // server-plane taps on the check-in's cards
	checkinRemoveCallback  = "remove_reminder" // the brief's Remove button
)

func (m *Module) actCheckin(ctx context.Context, hh string, uid int64, fresh []ledgeredItem, acts map[int64]checkinAct, now time.Time) {
	loc := m.householdLocation(ctx, hh)
	drafts := 0
	for _, it := range fresh {
		a, ok := acts[it.RowID]
		if !ok {
			continue
		}
		// A calendar event's own alert covers it.
		if at, ok := checkinRemindAt(a.Due, now, loc); ok && it.Kind != "event" {
			if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_checkin_items SET remind_at = ? WHERE id = ?`,
				dbTime(at), it.RowID); err != nil {
				m.deps.Log.Warn("cc: check-in reminder not stored", "err", err)
			}
		}
		if a.Reply && it.Kind == "email" && it.Node != "" && drafts < checkinDraftMax {
			drafts++
			if m.checkinDraft(ctx, hh, uid, it.checkinItem) {
				if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_checkin_items SET drafted_at = ? WHERE id = ?`,
					dbTime(m.now()), it.RowID); err != nil {
					m.deps.Log.Warn("cc: check-in draft not recorded", "err", err)
				}
			}
		}
	}
}

// checkinRemindAt is when a deadline's reminder goes: 9 am the day before, else 9 am on the day,
// whichever is still ahead. A date that doesn't parse, or one both have passed, gets none.
func checkinRemindAt(due string, now time.Time, loc *time.Location) (time.Time, bool) {
	d, err := time.ParseInLocation(time.DateOnly, due, loc)
	if err != nil {
		return time.Time{}, false
	}
	on := time.Date(d.Year(), d.Month(), d.Day(), checkinRemindHour, 0, 0, 0, loc)
	for _, at := range []time.Time{on.AddDate(0, 0, -1), on} {
		if at.After(now) {
			return at, true
		}
	}
	return time.Time{}, false
}

// checkinDraft asks the command that returned the mail, on its node and as the member, for a
// reply draft. True when it says one is in the inbox; the package keeps one draft per message.
func (m *Module) checkinDraft(ctx context.Context, hh string, uid int64, it checkinItem) bool {
	u := uid
	ok, res, errMsg := m.runNodeCallback(ctx, it.Node, hh, &u, it.Source, checkinDraftCallback,
		map[string]any{"message_id": it.ID}, fmt.Sprintf("checkin:draft:%s:%d:%s", hh, uid, it.ID))
	if !ok {
		m.deps.Log.Info("cc: check-in draft not written", "node", it.Node, "command", it.Source, "err", errMsg)
		return false
	}
	drafted, _ := res["drafted"].(bool)
	return drafted
}

// sendCheckinReminders sends the reminders that are due (the hourly tick): marked first, so a
// failure loses one push rather than repeating it every hour.
func (m *Module) sendCheckinReminders(ctx context.Context, now time.Time) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT id, household_id, user_id, title, sender, why
		FROM cc_checkin_items WHERE reminded_at IS NULL AND remind_at <= ?`, dbTime(now))
	if err != nil {
		return err
	}
	type due struct {
		id                     int64
		hh, title, sender, why string
		uid                    int64
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.hh, &d.uid, &d.title, &d.sender, &d.why); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range list {
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_checkin_items SET reminded_at = ? WHERE id = ?`,
			dbTime(now), d.id); err != nil {
			return err
		}
		title := d.why
		if title == "" {
			title = d.title
		}
		body := d.title
		if d.sender != "" {
			body = d.sender + ": " + d.title
		}
		u := d.uid
		m.notifyGated(ctx, gatedNote{HouseholdID: d.hh, UserID: &u, Source: checkinSourceName, Category: checkinCategory,
			Title: "Reminder: " + truncateRunes(title, 110), Summary: body, Body: body,
			DedupeKey: "checkin:remind:" + strconv.FormatInt(d.id, 10), Push: true})
	}
	return nil
}

func removeReminderElement(it ledgeredItem) map[string]any {
	label := it.Why
	if label == "" {
		label = it.Title
	}
	return map[string]any{"id": "remove-reminder-" + strconv.FormatInt(it.RowID, 10),
		"label": "Remove reminder: " + truncateRunes(label, 40), "kind": "dismiss",
		"command": checkinCallbackCommand, "callback": checkinRemoveCallback, "target": "server",
		"data": map[string]any{"item": strconv.FormatInt(it.RowID, 10)}, "navigation_type": "new_notification"}
}

// removeCheckinReminder is the Remove tap: only the member's own reminder, only before it went.
func (m *Module) removeCheckinReminder(ctx context.Context, c callbackContext) (callbackResult, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(c.Data["item"])), 10, 64)
	if err != nil || c.UserID == nil {
		return callbackResult{Error: "malformed reminder"}, nil
	}
	res, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_checkin_items SET remind_at = NULL
		WHERE id = ? AND household_id = ? AND user_id = ? AND remind_at IS NOT NULL AND reminded_at IS NULL`, id, c.HouseholdID, *c.UserID)
	if err != nil {
		return callbackResult{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return callbackResult{Error: "no such reminder", ContextData: map[string]any{"message": "That reminder already went or was removed."}}, nil
	}
	return callbackResult{Success: true, ContextData: map[string]any{"message": "Reminder removed."}}, nil
}
