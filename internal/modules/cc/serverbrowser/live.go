package serverbrowser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"
)

// The live view (ALWAYS-ON.md G5 slice 2, decision 3): the run's member and household admins
// watch a run's tab as a CDP screencast, and one of them at a time takes it over, which pauses
// the run at its next action (Act answers Paused) until they hand it back.

// ErrNotLive: the run has no tab open in a server browser (it hasn't looked yet, or it ended).
var ErrNotLive = errors.New("serverbrowser: the task isn't open in Jarvis's browser")

// ErrNotHeld: input from a viewer who hasn't taken the tab over.
var ErrNotHeld = errors.New("take it over first")

// Viewer is someone watching a run's tab.
type Viewer struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
	Admin  bool   `json:"admin"` // watching another member's run, as a household admin
}

// Frame is one screencast frame: a JPEG of the page and the page's size in CSS pixels, which
// input coordinates are in.
type Frame struct {
	JPEG          []byte
	Width, Height int
}

// LiveState is who is watching a run's tab and who has taken it over (nil: nobody).
type LiveState struct {
	Watchers []Viewer `json:"watchers"`
	HeldBy   *Viewer  `json:"held_by"`
}

// Watch is one viewer's stream. Frames and States keep only the newest value; Done closes when
// the run's tab closes.
type Watch struct {
	Frames <-chan Frame
	States <-chan LiveState
	Done   <-chan struct{}

	v      Viewer
	frames chan Frame
	states chan LiveState
	done   chan struct{}
}

// live is a tab's live-view state, under Executor.mu.
type live struct {
	watches []*Watch
	heldBy  *Viewer
	cast    string // the session being screencast ("": none)
	last    *Frame
	acks    []int // frames to acknowledge, so Chromium sends the next
	pend    *Frame
	wake    chan struct{}
}

// latest replaces what ch holds with v (one reader, writers under Executor.mu).
func latest[T any](ch chan T, v T) {
	select {
	case <-ch:
	default:
	}
	ch <- v
}

// Watch adds v to runID's viewers until ctx ends, starting the screencast for the first.
func (e *Executor) Watch(ctx context.Context, runID string, v Viewer) (*Watch, error) {
	e.mu.Lock()
	t := e.runs[runID]
	e.mu.Unlock()
	if t != nil {
		// A run waiting on its member (a sign-in, up to an hour) outlives its idle browser:
		// watching opens it again, on the errand's page.
		t.mu.Lock()
		var err error
		if t.url != "" {
			err = e.browser(ctx, t.run, t)
		}
		t.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	e.mu.Lock()
	if t == nil || t.session == "" {
		e.mu.Unlock()
		return nil, ErrNotLive
	}
	w := &Watch{v: v, frames: make(chan Frame, 1), states: make(chan LiveState, 1), done: make(chan struct{})}
	w.Frames, w.States, w.Done = w.frames, w.states, w.done
	t.live.watches = append(t.live.watches, w)
	if t.live.last != nil {
		w.frames <- *t.live.last
	}
	e.castLocked(t)
	e.stateLocked(t)
	e.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-w.done:
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if i := slices.Index(t.live.watches, w); i >= 0 {
			t.live.watches = slices.Delete(t.live.watches, i, i+1)
			close(w.done)
			e.stateLocked(t)
		}
		if len(t.live.watches) == 0 && t.live.cast != "" {
			b, s := t.b, t.live.cast
			t.live.cast = ""
			go func() { _ = b.Call(context.Background(), s, "Page.stopScreencast", nil, nil) }()
		}
	}()
	return w, nil
}

// Live reports whether runID has a tab open, and who is watching it.
func (e *Executor) Live(runID string) (bool, LiveState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.runs[runID]
	if t == nil || t.session == "" {
		return false, LiveState{}
	}
	return true, t.live.state()
}

// TakeOver gives v control of runID's tab: input from v goes to the page, and the run pauses at
// its next action. Someone else holding it already is an error naming them.
func (e *Executor) TakeOver(runID string, v Viewer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.runs[runID]
	if t == nil || t.session == "" {
		return ErrNotLive
	}
	if h := t.live.heldBy; h != nil && h.UserID != v.UserID {
		return fmt.Errorf("%s has taken it over", h.Name)
	}
	t.live.heldBy = &v
	e.stateLocked(t)
	return nil
}

// HandBack ends a take-over of runID; it reports whether there was one.
func (e *Executor) HandBack(runID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.runs[runID]
	if t == nil || t.live.heldBy == nil {
		return false
	}
	t.live.heldBy = nil
	e.stateLocked(t)
	return true
}

func (e *Executor) held(runID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.runs[runID]
	return t != nil && t.live.heldBy != nil
}

// Input is one input event from the viewer who has taken a tab over. X and Y are in the page's
// CSS pixels (Frame's Width and Height).
type Input struct {
	Op     string  `json:"op"` // mouse_down, mouse_up, mouse_move, wheel, text, key
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	DeltaX float64 `json:"delta_x"`
	DeltaY float64 `json:"delta_y"`
	Text   string  `json:"text"` // text: what was typed
	Key    string  `json:"key"`  // key: one of liveKeys
}

// liveKeys are the keys a viewer sends by name, with their Windows virtual key codes (CDP
// wants them for the page to see the key) and the text the key types.
var liveKeys = map[string]struct {
	code int
	text string
}{
	"Enter": {13, "\r"}, "Backspace": {8, ""}, "Tab": {9, ""}, "Escape": {27, ""}, "Delete": {46, ""},
	"ArrowLeft": {37, ""}, "ArrowUp": {38, ""}, "ArrowRight": {39, ""}, "ArrowDown": {40, ""},
	"Home": {36, ""}, "End": {35, ""}, "PageUp": {33, ""}, "PageDown": {34, ""},
}

const liveTextMax = 1000

// Input sends in to runID's tab when uid has taken it over.
func (e *Executor) Input(ctx context.Context, runID string, uid int64, in Input) error {
	e.mu.Lock()
	t := e.runs[runID]
	var b *Browser
	var session string
	held := false
	if t != nil {
		b, session = t.b, t.session
		held = t.live.heldBy != nil && t.live.heldBy.UserID == uid
	}
	e.mu.Unlock()
	switch {
	case t == nil || session == "":
		return ErrNotLive
	case !held:
		return ErrNotHeld
	}
	b.Touch()
	mouse := func(typ string, extra map[string]any) error {
		p := map[string]any{"type": typ, "x": in.X, "y": in.Y}
		for k, v := range extra {
			p[k] = v
		}
		return b.Call(ctx, session, "Input.dispatchMouseEvent", p, nil)
	}
	switch in.Op {
	case "mouse_down":
		return mouse("mousePressed", map[string]any{"button": "left", "buttons": 1, "clickCount": 1})
	case "mouse_up":
		return mouse("mouseReleased", map[string]any{"button": "left", "buttons": 0, "clickCount": 1})
	case "mouse_move":
		return mouse("mouseMoved", nil)
	case "wheel":
		return mouse("mouseWheel", map[string]any{"deltaX": in.DeltaX, "deltaY": in.DeltaY})
	case "text":
		if in.Text == "" || utf8.RuneCountInString(in.Text) > liveTextMax {
			return fmt.Errorf("text: 1 to %d characters", liveTextMax)
		}
		return b.Call(ctx, session, "Input.insertText", map[string]any{"text": in.Text}, nil)
	case "key":
		k, ok := liveKeys[in.Key]
		if !ok {
			return fmt.Errorf("key: unknown %q", in.Key)
		}
		down := map[string]any{"type": "rawKeyDown", "key": in.Key, "code": in.Key, "windowsVirtualKeyCode": k.code}
		if k.text != "" {
			down["type"], down["text"] = "keyDown", k.text
		}
		if err := b.Call(ctx, session, "Input.dispatchKeyEvent", down, nil); err != nil {
			return err
		}
		return b.Call(ctx, session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": in.Key, "code": in.Key,
			"windowsVirtualKeyCode": k.code}, nil)
	}
	return fmt.Errorf("op: unknown %q", in.Op)
}

func (l *live) state() LiveState {
	s := LiveState{Watchers: []Viewer{}}
	for _, w := range l.watches {
		if !slices.ContainsFunc(s.Watchers, func(v Viewer) bool { return v.UserID == w.v.UserID }) {
			s.Watchers = append(s.Watchers, w.v)
		}
	}
	if l.heldBy != nil {
		h := *l.heldBy
		s.HeldBy = &h
	}
	return s
}

// stateLocked sends every viewer the tab's state.
func (e *Executor) stateLocked(t *tab) {
	s := t.live.state()
	for _, w := range t.live.watches {
		latest(w.states, s)
	}
}

// castLocked starts the tab's screencast when someone watches it and it isn't running on the
// tab's current session (a new one after the browser restarted).
func (e *Executor) castLocked(t *tab) {
	if len(t.live.watches) == 0 || t.session == "" || t.live.cast == t.session {
		return
	}
	t.live.cast, t.live.acks, t.live.pend = t.session, nil, nil
	if t.live.wake == nil {
		t.live.wake = make(chan struct{}, 1)
		go e.pump(t)
	}
	b, s := t.b, t.session
	go func() {
		_ = b.Call(context.Background(), s, "Page.startScreencast",
			map[string]any{"format": "jpeg", "quality": 60, "maxWidth": 1280, "maxHeight": 1280}, nil)
	}()
}

// frame takes a screencast frame from route (on the read goroutine, under e.mu): the newest is
// kept and every one is acknowledged by pump.
func (t *tab) frame(params json.RawMessage) {
	var p struct {
		Data      string `json:"data"`
		SessionID int    `json:"sessionId"`
		Metadata  struct {
			DeviceWidth  float64 `json:"deviceWidth"`
			DeviceHeight float64 `json:"deviceHeight"`
		} `json:"metadata"`
	}
	if json.Unmarshal(params, &p) != nil || t.live.wake == nil {
		return
	}
	t.live.acks = append(t.live.acks, p.SessionID)
	if data, err := base64.StdEncoding.DecodeString(p.Data); err == nil {
		t.live.pend = &Frame{JPEG: data, Width: int(p.Metadata.DeviceWidth), Height: int(p.Metadata.DeviceHeight)}
	}
	select {
	case t.live.wake <- struct{}{}:
	default:
	}
}

// pump acknowledges t's frames and hands the newest to its viewers, until the tab closes.
func (e *Executor) pump(t *tab) {
	for range t.live.wake {
		e.mu.Lock()
		acks, f, b, s := t.live.acks, t.live.pend, t.b, t.live.cast
		t.live.acks, t.live.pend = nil, nil
		if f != nil {
			t.live.last = f
			for _, w := range t.live.watches {
				latest(w.frames, *f)
			}
		}
		e.mu.Unlock()
		if b == nil || s == "" {
			continue
		}
		b.Touch() // watched: not idle
		for _, id := range acks {
			_ = b.Call(context.Background(), s, "Page.screencastFrameAck", map[string]any{"sessionId": id}, nil)
		}
	}
}

// closeLiveLocked ends every watch of a tab that closed.
func (t *tab) closeLiveLocked() {
	for _, w := range t.live.watches {
		close(w.done)
	}
	t.live.watches, t.live.heldBy, t.live.cast = nil, nil, ""
	if t.live.wake != nil {
		close(t.live.wake)
		t.live.wake = nil
	}
}
