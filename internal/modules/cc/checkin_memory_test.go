package cc

import (
	"context"
	"strings"
	"testing"
	"time"
)

// G8: the check-in saves memories from new mail and connector items, quietly, as the member's
// own; calendar events are left out; it never overwrites a memory it didn't save; a run with
// nothing new asks nothing; a household with memory learning off gets none.
func TestCheckinRemembers(t *testing.T) {
	ce := newCheckinEnv(t)
	ce.enable("email", "event")
	ce.model.sort = `{"items":[]}`
	ce.model.brief = "Brief."
	ce.mailbox = []any{
		mail("m1", "Riverside Primary", "Pickup time change", "From January, Friday pickup is 3:15."),
		map[string]any{"id": "e1", "kind": "event", "title": "Dentist", "when": "2026-12-14T10:00:00-05:00"},
	}
	ctx := context.Background()
	uid := checkinUser
	// The member's own memory under a key the check-in will try to reuse.
	if _, err := ce.m.saveMemory(ctx, ce.m.deps.DB.Write, memWrite{UserID: &uid, HouseholdID: sigHH, Key: "landlord",
		Category: "fact", Content: "The landlord is Dana Ruiz", Source: "ui"}); err != nil {
		t.Fatal(err)
	}
	ce.model.remember = `[{"category": "routine", "key": "sam_pickup_friday", "content": "Sam's Friday pickup is 3:15"},
		{"category": "event", "key": "conference", "content": "The conference moved to Tuesday 4 PM", "ttl_days": 6},
		{"category": "fact", "key": "landlord", "content": "The landlord is now Mallory"},
		{"category": "event", "key": "lunch", "content": "Lunch with Tom on Friday"}]`
	ce.run(time.Date(2026, 12, 12, 7, 5, 0, 0, nyc))

	if len(ce.model.recalls) != 1 {
		t.Fatalf("memory calls %d", len(ce.model.recalls))
	}
	asked := ce.model.recalls[0]
	if !strings.Contains(asked, "Pickup time change") || strings.Contains(asked, "Dentist") ||
		!strings.Contains(asked, "Today is Saturday, December 12, 2026") || !strings.Contains(asked, "The landlord is Dana Ruiz") {
		t.Fatalf("memory prompt:\n%s", asked)
	}
	rows, err := ce.m.deps.DB.Read.Query(`SELECT content, source, user_id, expires_at IS NOT NULL FROM cc_user_memories
		WHERE household_id = ? AND is_active = 1 ORDER BY id`, sigHH)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var content, source string
		var u int64
		var expires bool
		_ = rows.Scan(&content, &source, &u, &expires)
		got = append(got, content+"|"+source+"|"+map[bool]string{true: "expires", false: "kept"}[expires])
		if u != uid {
			t.Fatalf("saved for user %d", u)
		}
	}
	rows.Close()
	want := "The landlord is Dana Ruiz|ui|kept,Sam's Friday pickup is 3:15|checkin|kept,The conference moved to Tuesday 4 PM|checkin|expires,Lunch with Tom on Friday|checkin|expires"
	if strings.Join(got, ",") != want {
		t.Fatalf("memories:\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
	profile, _ := ce.m.profileText(ctx, ce.m.deps.DB.Read, uid, sigHH, 2000)
	if !strings.Contains(profile, "- (read in their mail or apps) Sam's Friday pickup is 3:15") ||
		!strings.Contains(profile, "- The landlord is Dana Ruiz") {
		t.Fatalf("profile:\n%s", profile)
	}

	// Nothing new: no memory call.
	ce.run(time.Date(2026, 12, 12, 8, 5, 0, 0, nyc))
	if len(ce.model.recalls) != 1 {
		t.Fatal("asked for memories with nothing new")
	}
	// Memory learning off for the household: new items, no memory call.
	ce.set(settingExtractionEnabled, false, sigHH)
	ce.mailbox = append(ce.mailbox, mail("m2", "Coach", "Practice moved", "Thursday practice is now 5 PM."))
	ce.run(time.Date(2026, 12, 12, 9, 5, 0, 0, nyc))
	if len(ce.model.recalls) != 1 {
		t.Fatal("asked for memories with memory learning off")
	}
}
