package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
)

// The demo connector is one the check-in can use: Jarvis's own connector client lists
// open_tasks as check-in eligible and gets the tasks as one JSON list.
func TestDemoConnector(t *testing.T) {
	srv := httptest.NewServer(connector("k1"))
	defer srv.Close()
	ctx := context.Background()
	c := connectors.Client{}
	if _, err := c.Tools(ctx, srv.URL, "wrong", "demo"); err == nil {
		t.Fatal("a wrong key was let in")
	}
	tools, err := c.Tools(ctx, srv.URL, "k1", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "open_tasks" || !tools[0].CheckinOK() {
		t.Fatalf("tools: %+v", tools)
	}
	text, err := c.Call(ctx, srv.URL, "k1", "open_tasks", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tasks []map[string]string `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil || len(got.Tasks) != 5 || got.Tasks[0]["due"] == "" {
		t.Fatalf("open_tasks: %s (%v)", text, err)
	}
}

func TestMailAndEventText(t *testing.T) {
	for in, want := range map[string]string{"Oak Property Management": "oak.property.management@demo.test",
		"Dr. Patel's office": "dr.patel.s.office@demo.test", "!!!": "someone@demo.test"} {
		if got := senderAddress(in); got != want {
			t.Errorf("senderAddress(%q) = %q, want %q", in, got, want)
		}
	}
	if got := icsText("a, b; c\\d\ne"); got != `a\, b\; c\\d\ne` {
		t.Errorf("icsText: %q", got)
	}
	if strings.Contains(icsText("x\ny"), "\n") {
		t.Error("a raw line break reached the event")
	}
}
