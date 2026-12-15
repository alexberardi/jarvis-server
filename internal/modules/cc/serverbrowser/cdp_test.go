package serverbrowser

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

func TestConn(t *testing.T) {
	toBrowser, fromConn := io.Pipe()
	fromBrowser, toConn := io.Pipe()
	c := NewConn(fromConn, fromBrowser)
	events := make(chan Event, 4)
	c.OnEvent(func(e Event) { events <- e })

	// The fake browser: answers id 1 with a result, id 2 with an error, sends an event first.
	go func() {
		r := bufio.NewReader(toBrowser)
		for {
			frame, err := r.ReadBytes(0)
			if err != nil {
				return
			}
			var m struct {
				ID        int64  `json:"id"`
				Method    string `json:"method"`
				SessionID string `json:"sessionId"`
			}
			json.Unmarshal(frame[:len(frame)-1], &m)
			toConn.Write([]byte(`{"method":"Page.loadEventFired","sessionId":"` + m.SessionID + `","params":{"timestamp":1}}` + "\x00"))
			if m.Method == "Hang" {
				continue
			}
			if m.Method == "Bad.call" {
				toConn.Write([]byte(`{"id":` + itoa(m.ID) + `,"error":{"code":-32601,"message":"'Bad.call' wasn't found"}}` + "\x00"))
				continue
			}
			toConn.Write([]byte(`{"id":` + itoa(m.ID) + `,"result":{"echo":"` + m.Method + `/` + m.SessionID + `"}}` + "\x00"))
		}
	}()
	ctx := context.Background()
	var out struct{ Echo string }
	if err := c.Call(ctx, "S1", "Page.navigate", map[string]any{"url": "about:blank"}, &out); err != nil || out.Echo != "Page.navigate/S1" {
		t.Fatalf("call: %v %+v", err, out)
	}
	if e := <-events; e.Method != "Page.loadEventFired" || e.SessionID != "S1" {
		t.Fatalf("event %+v", e)
	}
	var ce *Error
	if err := c.Call(ctx, "", "Bad.call", nil, nil); !errors.As(err, &ce) || ce.Code != -32601 || ce.Method != "Bad.call" {
		t.Fatalf("error reply: %v", err)
	}
	// A call waiting when the browser goes away fails, and so does every call after.
	hung := make(chan error, 1)
	go func() { hung <- c.Call(ctx, "", "Hang", nil, nil) }()
	<-events // the fake has read the call (it sends an event per call)
	toConn.Close()
	if err := <-hung; !errors.Is(err, ErrClosed) {
		t.Fatalf("pending call when the browser closed: %v", err)
	}
	if err := c.Call(ctx, "", "Browser.getVersion", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
