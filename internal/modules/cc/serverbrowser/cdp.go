package serverbrowser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Conn speaks the Chrome DevTools Protocol over Chromium's --remote-debugging-pipe: one JSON
// message per NUL-terminated frame each way. A pipe, not a debugging port, so no other process on
// the server can attach to a member's signed-in browser.
type Conn struct {
	w io.Writer

	mu      sync.Mutex
	next    int64
	pending map[int64]chan reply
	events  []func(Event)
	err     error // set once the read side ends; every call after fails with it
}

// Event is a CDP event: its method, the flat session it came from ("" for the browser) and its
// params.
type Event struct {
	Method    string
	SessionID string
	Params    json.RawMessage
}

type reply struct {
	result json.RawMessage
	err    error
}

// Error is an error CDP answered a call with.
type Error struct {
	Method  string
	Code    int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("cdp %s: %s (%d)", e.Method, e.Message, e.Code) }

// ErrClosed is what calls fail with once the browser's pipe has closed.
var ErrClosed = errors.New("the browser closed")

// NewConn reads replies and events from r until it ends; w gets the calls.
func NewConn(w io.Writer, r io.Reader) *Conn {
	c := &Conn{w: w, pending: map[int64]chan reply{}}
	go c.read(r)
	return c
}

// OnEvent adds a handler for every event; handlers run on the read goroutine, so they must not
// block or call back into c.
func (c *Conn) OnEvent(h func(Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, h)
}

// Call sends method with params (nil for none) on session ("" for the browser target) and
// decodes the result into out (nil to drop it).
func (c *Conn) Call(ctx context.Context, session, method string, params, out any) error {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.next++
	id := c.next
	ch := make(chan reply, 1)
	c.pending[id] = ch
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	b, err := json.Marshal(msg)
	if err == nil {
		_, err = c.w.Write(append(b, 0))
	}
	if err != nil {
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("cdp %s: %w", method, err)
	}
	c.mu.Unlock()

	select {
	case r := <-ch:
		if r.err != nil {
			if e, ok := r.err.(*Error); ok {
				e.Method = method
			}
			return r.err
		}
		if out != nil {
			return json.Unmarshal(r.result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Conn) read(r io.Reader) {
	br := bufio.NewReaderSize(r, 1<<20)
	var err error
	for {
		var frame []byte
		frame, err = br.ReadBytes(0)
		if err != nil {
			break
		}
		frame = bytes.TrimSuffix(frame, []byte{0})
		var m struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			SessionID string          `json:"sessionId"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			Error     *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(frame, &m) != nil {
			continue
		}
		c.mu.Lock()
		if m.ID != 0 {
			if ch, ok := c.pending[m.ID]; ok {
				delete(c.pending, m.ID)
				r := reply{result: m.Result}
				if m.Error != nil {
					r.err = &Error{Code: m.Error.Code, Message: m.Error.Message}
				}
				ch <- r
			}
			c.mu.Unlock()
			continue
		}
		hs := c.events
		c.mu.Unlock()
		for _, h := range hs {
			h(Event{Method: m.Method, SessionID: m.SessionID, Params: m.Params})
		}
	}
	c.mu.Lock()
	c.err = ErrClosed
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- reply{err: ErrClosed}
	}
	c.mu.Unlock()
}
