package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeEnv(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "google-journey.env")
	if err := os.WriteFile(p, []byte("# loop google-consent\nexport GOOGLE_REFRESH_TOKEN='1//refresh-abc'\nGOOGLE_CLIENT_ID=app.apps.googleusercontent.com\nGOOGLE_CLIENT_SECRET=\"shh-secret\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadEnv(t *testing.T) {
	a, err := readEnv(writeEnv(t))
	if err != nil || a.refresh != "1//refresh-abc" || a.clientID != "app.apps.googleusercontent.com" || a.secret != "shh-secret" || a.email != defaultEmail {
		t.Fatalf("%+v %v", a, err)
	}
	p := filepath.Join(t.TempDir(), "half.env")
	_ = os.WriteFile(p, []byte("GOOGLE_CLIENT_ID=x\n"), 0o600)
	if _, err := readEnv(p); err == nil {
		t.Fatal("an env file without the token was taken")
	}
}

// The run's files are scanned for the secrets; errors never quote them.
func TestLeaksAndRedaction(t *testing.T) {
	a, _ := readEnv(writeEnv(t))
	dir := t.TempDir()
	files := map[string]string{"ok.log": "chat: loop-journey-2026-12-28", "a/refresh.log": "token 1//refresh-abc",
		"secret.json": `{"s":"shh-secret"}`, "access.txt": "Bearer ya29.a0AfB_byC1234567890abcdefghij"}
	for name, body := range files {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := leaks(dir, a)
	if err != nil || strings.Join(got, ",") != "a/refresh.log,access.txt,secret.json" {
		t.Fatalf("leaks %v %v", got, err)
	}
	e := redactErr(errors.New("bad 1//refresh-abc shh-secret ya29.a0AfB_byC1234567890abcdefghij"), a).Error()
	if strings.Contains(e, "refresh-abc") || strings.Contains(e, "shh-secret") || strings.Contains(e, "byC123") {
		t.Fatal(e)
	}
}

// A rerun finds the events and the mail and adds nothing.
func TestSeedingIsIdempotent(t *testing.T) {
	var events []string
	mails := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cal" && r.Method == "GET":
			items := []map[string]string{}
			for _, e := range events {
				if e == r.URL.Query().Get("q") {
					items = append(items, map[string]string{"summary": e})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.URL.Path == "/cal" && r.Method == "POST":
			var b struct{ Summary string }
			_ = json.NewDecoder(r.Body).Decode(&b)
			events = append(events, b.Summary)
		case r.URL.Path == "/mail" && r.Method == "GET":
			msgs := []map[string]string{}
			if mails > 0 {
				msgs = append(msgs, map[string]string{"id": "m1"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": msgs})
		case r.URL.Path == "/mail" && r.Method == "POST":
			mails++
		}
	}))
	defer srv.Close()
	calendarURL, gmailURL = srv.URL+"/cal", srv.URL+"/mail"
	g := &api{c: srv.Client()}
	ti := titlesFor(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	if ti.Today != "loop-journey-2026-12-31" || ti.Tomorrow != "loop-journey-2027-01-01" || ti.Mail != "loop-journey-mail-2026-12-31" {
		t.Fatalf("%+v", ti)
	}
	for range 2 {
		if err := g.ensureEvent(ti.Today, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), "UTC"); err != nil {
			t.Fatal(err)
		}
		if err := g.ensureMail(ti.Mail); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 1 || mails != 1 {
		t.Fatalf("events %v, mails %d: want one each", events, mails)
	}
}
