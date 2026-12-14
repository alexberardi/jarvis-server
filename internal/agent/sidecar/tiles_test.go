package sidecar

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// Board tiles end to end over a real sidecar (docs/PACKAGE-TILES.md): the tile declared in
// report_tools' command schema, and a tile's data run as the viewer, with every failure an answer.
func TestSidecarAnswersTileRequests(t *testing.T) {
	py := python(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc, err := Start(ctx, py, "testdata/tiles", log, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()

	var tiles any
	for _, d := range sc.Available(ctx) {
		if d.Name == "shopping" {
			tiles = d.Command["board_tiles"]
		}
	}
	b, _ := json.Marshal(tiles)
	if want := `[{"description":"","id":"items","params":[{"default_value":"Groceries","description":null,"enum_values":["Groceries","Hardware"],"name":"list_name","options_source":null,"required":false,"type":"string"}],"refresh_seconds":900,"scope":"personal","shape":"list","sizes":["wide","large"],"title":"Shopping list"}]`; string(b) != want {
		t.Fatalf("board_tiles = %s\nwant %s", b, want)
	}

	h := &nodesettings.Tiles{Source: sc, Log: log}
	ask := func(payload string) map[string]any {
		t.Helper()
		topic, body := h.Handle(ctx, "jarvis/nodes/n1/tiles/data", []byte(payload))
		if topic != "jarvis/nodes/n1/tiles/data/response/c1" {
			t.Fatalf("topic = %q", topic)
		}
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return out
	}

	got := ask(`{"correlation_id":"c1","command_name":"shopping","tile_id":"items","user_id":7}`)
	b, _ = json.Marshal(got)
	if want := `{"command_name":"shopping","data":{"buttons":[{"callback":"add_item","command":"shopping","data":{"item":"eggs"},"id":"add","label":"Add eggs","navigation_type":"stack"}],"more":0,"rows":[{"title":"milk for 7"}],"shape":"list"},"ok":true,"tile_id":"items"}`; string(b) != want {
		t.Fatalf("data = %s\nwant %s", b, want)
	}
	// No viewer: the command's own note, not someone's data.
	if got = ask(`{"correlation_id":"c1","command_name":"shopping","tile_id":"items"}`); got["data"].(map[string]any)["notice"] != "Connect your list" {
		t.Fatalf("no viewer = %v", got)
	}
	for _, c := range []struct{ payload, code, err string }{
		{`{"correlation_id":"c1","command_name":"shopping","tile_id":"items","params":{"list_name":"Hardware"},"user_id":7}`, "failed", "the hardware list is offline"},
		{`{"correlation_id":"c1","command_name":"shopping","tile_id":"items","params":{"list_name":"Toys"},"user_id":7}`, "failed", ""},
		{`{"correlation_id":"c1","command_name":"shopping","tile_id":"forecast","user_id":7}`, "failed", "Command 'shopping' has no board tile 'forecast'"},
		{`{"correlation_id":"c1","command_name":"weather","tile_id":"now"}`, "not_installed", "command not loaded"},
	} {
		got = ask(c.payload)
		if got["ok"] != false || got["code"] != c.code || (c.err != "" && got["error"] != c.err) {
			t.Errorf("%s = %v", c.payload, got)
		}
	}
	// The sidecar survives all of it.
	if got = ask(`{"correlation_id":"c1","command_name":"shopping","tile_id":"items","user_id":7}`); got["ok"] != true {
		t.Fatalf("after the errors = %v", got)
	}
}
