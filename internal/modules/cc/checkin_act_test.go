package cc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochi-mqtt/server/v2/packets"
)

func TestCheckinRemindAt(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, nyc)
	for due, want := range map[string]string{
		"2026-12-18": "2026-12-17 09:00", // the morning before
		"2026-12-17": "2026-12-17 09:00", // the morning before has passed: the morning of
		"2026-12-16": "",                 // both passed
		"Friday":     "",
	} {
		at, ok := checkinRemindAt(due, now, nyc)
		if got := map[bool]string{true: at.In(nyc).Format("2006-01-02 15:04")}[ok]; got != want {
			t.Errorf("%s: got %q want %q", due, got, want)
		}
	}
}

// The check-in sets a silent reminder for a deadline in mail (never for a calendar event),
// lists it in the brief with a Remove button, and pushes it once when it's due.
func TestCheckinRemindsOfADeadline(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email")
	ce.mailbox = []any{
		mail("m1", "Dentist", "Your bill", "$120 due Friday"),
		mail("m2", "School", "Play on Friday", "See you there"),
		mail("m3", "Gym", "Membership ends", "Renew by the 19th"),
	}
	ce.mailbox[1].(map[string]any)["kind"] = "event"
	ce.enable("email", "event")
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Dentist bill due Friday","due":"2026-12-18"},` +
		`{"n":2,"decision":"brief","why":"School play","due":"2026-12-18"},` +
		`{"n":3,"decision":"brief","why":"Gym renewal","due":"2026-12-19"}]}`
	ce.model.brief = "Three things."
	ce.run(time.Date(2026, 12, 16, 7, 5, 0, 0, nyc))

	items := ce.items()
	if len(items) != 1 {
		t.Fatalf("cards: %+v", items)
	}
	brief := items[0]
	if !strings.Contains(brief.Body, "Reminder Thu Dec 17, 9 AM: Dentist: Your bill") ||
		!strings.Contains(brief.Body, "Reminder Fri Dec 18, 9 AM: Gym") || strings.Contains(brief.Body, "School play)\n- Reminder") ||
		strings.Count(brief.Body, "- Reminder") != 2 {
		t.Fatalf("brief: %s", brief.Body)
	}
	els, _ := brief.Metadata["interactive_elements"].([]any)
	if len(els) != 2 {
		t.Fatalf("buttons: %v", brief.Metadata)
	}

	// Remove the gym one: only its member can, and only once.
	gym := els[1].(map[string]any)
	data := gym["data"].(map[string]any)
	ctx := context.Background()
	other := int64(99)
	if r, _ := ce.m.removeCheckinReminder(ctx, callbackContext{HouseholdID: sigHH, UserID: &other, Data: data}); r.Success {
		t.Fatal("another member removed it")
	}
	u := checkinUser
	if r, _ := ce.m.removeCheckinReminder(ctx, callbackContext{HouseholdID: sigHH, UserID: &u, Data: data}); !r.Success {
		t.Fatal(r)
	}
	if r, _ := ce.m.removeCheckinReminder(ctx, callbackContext{HouseholdID: sigHH, UserID: &u, Data: data}); r.Success {
		t.Fatal("removed twice")
	}

	// The hourly ticks: nothing before it's due, the dentist one at 9 on Thursday, once.
	tick := func(at time.Time) {
		if err := ce.m.sendCheckinReminders(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	tick(time.Date(2026, 12, 17, 8, 0, 0, 0, nyc))
	if len(ce.items()) != 1 {
		t.Fatal("sent early")
	}
	tick(time.Date(2026, 12, 17, 9, 0, 0, 0, nyc))
	tick(time.Date(2026, 12, 17, 10, 0, 0, 0, nyc))
	tick(time.Date(2026, 12, 18, 10, 0, 0, 0, nyc))
	items = ce.items()
	if len(items) != 2 || items[1].Title != "Reminder: Dentist bill due Friday" || items[1].UserID == nil || *items[1].UserID != checkinUser {
		t.Fatalf("reminders sent: %+v", items)
	}
}

// A reply the sort asks for is drafted by the email command on the node the mail came from, as
// the member; the brief says so. Mail it didn't ask for is left alone.
func TestCheckinAsksForAReplyDraft(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email")
	// The desk has no mail; the laptop has it, and answers the draft request on one connection.
	laptop := ce.createNode("laptop", sigHH)
	inbox := []any{mail("m1", "Pat", "Dinner Saturday?", "Are you free?"), mail("m2", "Shop", "Sale", "x")}
	var mu sync.Mutex
	var asked []string
	c := ce.dialNode(laptop)
	c.subscribe("jarvis/nodes/" + laptop.id + "/context/+")
	c.subscribe("jarvis/nodes/" + laptop.id + "/commands")
	go func() {
		for pk := range c.in {
			if pk.FixedHeader.Type != packets.Publish {
				continue
			}
			if strings.HasSuffix(pk.TopicName, "/commands") {
				var arr []struct {
					Command string         `json:"command"`
					Details map[string]any `json:"details"`
				}
				if json.Unmarshal(pk.Payload, &arr) != nil || len(arr) != 1 || arr[0].Command != "callback" {
					continue
				}
				jobID := arr[0].Details["request_id"].(string)
				job, _ := ce.m.loadCallbackJob(context.Background(), ce.m.deps.DB.Read, jobID)
				mu.Lock()
				asked = append(asked, fmt.Sprintf("%s.%s %s as %v", job.command, job.callback, job.data.String, *job.user()))
				mu.Unlock()
				if err := nodeCallback(ce.srv.URL, laptop, jobID, map[string]any{"success": true,
					"context_data": map[string]any{"drafted": true}}); err != nil {
					t.Error(err)
				}
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(pk.Payload, &p)
			out := map[string]any{"ok": true, "providers": []any{map[string]any{"command_name": "email",
				"operations": []any{map[string]any{"name": "checkin_items"}}}}}
			if strings.HasSuffix(pk.TopicName, "/query") {
				out = map[string]any{"ok": true, "command_name": "email", "data": map[string]any{"items": inbox}}
			}
			raw, _ := json.Marshal(out)
			cid, _ := p["correlation_id"].(string)
			c.publish(pk.TopicName+"/response/"+cid, raw)
		}
	}()
	ce.model.sort = `{"items":[{"n":1,"decision":"brief","why":"Pat asks about dinner","reply":true},` +
		`{"n":2,"decision":"ignore","why":"Promotion","reply":true}]}`
	ce.model.brief = "Pat asks about dinner."
	ce.run(time.Date(2026, 12, 16, 7, 5, 0, 0, nyc))

	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != `email.checkin_draft {"message_id": "m1"} as 7` {
		t.Fatalf("drafts asked: %v", asked)
	}
	if items := ce.items(); len(items) != 1 || !strings.Contains(items[0].Body, "Reply drafted in your inbox: Pat: Dinner Saturday?") {
		t.Fatalf("brief: %+v", items)
	}
}
