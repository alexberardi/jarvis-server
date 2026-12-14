package nodesettings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
)

type fakeTiles struct {
	gotUID    *int64
	gotParams string
	data      json.RawMessage
	err       error
}

func (f *fakeTiles) TileData(_ context.Context, _, _ string, params json.RawMessage, uid *int64) (json.RawMessage, error) {
	f.gotUID, f.gotParams = uid, string(params)
	return f.data, f.err
}

func TestTilesHandle(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ask := func(h *Tiles, payload string) (string, map[string]any) {
		t.Helper()
		topic, body := h.Handle(context.Background(), "jarvis/nodes/n1/tiles/data", []byte(payload))
		var out map[string]any
		if topic != "" {
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatalf("%s: %v", body, err)
			}
		}
		return topic, out
	}

	f := &fakeTiles{data: json.RawMessage(`{"shape":"value","value":"3","label":"x","buttons":[]}`)}
	h := &Tiles{Source: f, Log: log}
	topic, got := ask(h, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count","user_id":"7"}`)
	if topic != "jarvis/nodes/n1/tiles/data/response/c1" || got["ok"] != true || f.gotUID == nil || *f.gotUID != 7 || f.gotParams != "{}" {
		t.Fatalf("topic %q, got %v, uid %v, params %s", topic, got, f.gotUID, f.gotParams)
	}

	// Nothing to answer to.
	for _, p := range []string{`not json`, `{"command_name":"shopping"}`, `{"correlation_id":"a/b"}`} {
		if topic, _ := ask(h, p); topic != "" {
			t.Errorf("%s answered on %q", p, topic)
		}
	}

	// Every other failure is an answer with a code.
	off, err := OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	if err := off.SetEnabled("shopping", false); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		h       *Tiles
		payload string
		code    string
	}{
		{h, `{"correlation_id":"c1","tile_id":"count"}`, TileFailed},
		{h, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count","params":[1]}`, TileFailed},
		{&Tiles{Log: log}, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count"}`, TileNotInstalled},
		{&Tiles{Source: f, Store: off, Log: log}, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count"}`, TileNotInstalled},
		{&Tiles{Source: &fakeTiles{err: &TileError{Code: TileUnsupported, Message: "old SDK"}}, Log: log}, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count"}`, TileUnsupported},
		{&Tiles{Source: &fakeTiles{err: errors.New("sidecar gone")}, Log: log}, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count"}`, TileFailed},
		{&Tiles{Source: &fakeTiles{data: json.RawMessage(`"` + string(make([]byte, MaxContextResponse)) + `"`)}, Log: log}, `{"correlation_id":"c1","command_name":"shopping","tile_id":"count"}`, TileFailed},
	} {
		if _, got := ask(c.h, c.payload); got["ok"] != false || got["code"] != c.code {
			t.Errorf("%s = %v, want code %s", c.payload, got, c.code)
		}
	}
}
