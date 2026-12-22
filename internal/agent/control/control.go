// Package control is the running agent's local control socket (installers plan item 1.9): how
// a second launch, the start-only shortcut, the jarvis-agent://start link and uninstall reach
// the agent that is already running. It is also the agent's single-instance lock: a second
// `run` finds the socket live and stops.
//
// One JSON line per connection, one answer: {"cmd": "show-running"} → {"ok": true}, with an
// "answer" for the commands that report something (computer-status). The commands are a closed
// set and take no arguments. The socket lives in the browser socket's
// user-only directory, is 0600, and peers must be this user (browser.Listen).
package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"syscall"
	"time"
)

// The commands.
const (
	// ShowRunning flashes the island's "Jarvis is running" pill.
	ShowRunning = "show-running"
	// Quit stops the agent (stop, the tray menu, uninstall, a reinstall replacing it).
	Quit = "quit"
	// Ping only checks the agent is there (start at login: no pill).
	Ping = "ping"
	// VoiceOn and VoiceOff turn listening for the wake word on or off, as the status icon's
	// toggle does (the setup page's switch).
	VoiceOn  = "voice-on"
	VoiceOff = "voice-off"
	// Health answers ok only once the agent is connected to jarvisd (MQTT): the self-update's
	// check that a new version came up (01-no-cli-plan 1.7). The answer names the version.
	Health = "health"
	// ComputerStop stops what Jarvis is doing with the computer (a computer task, a
	// recording): the tray's "Stop Jarvis", `jarvis-agent computer stop`. The answer says
	// whether anything was stopped.
	ComputerStop = "computer-stop"
	// ComputerStatus answers what Jarvis is doing with the computer: "idle", or the activity
	// and its intent ("controlling: Ordering the blue mug").
	ComputerStatus = "computer-status"
	// ComputerOn and ComputerOff turn computer control on or off, as the status icon's
	// "Computer control" does (COMPUTER-CONTROL.md C11). Off stops a task going on.
	ComputerOn  = "computer-on"
	ComputerOff = "computer-off"
	// ComputerRecordStart and ComputerRecordStop start a recording of what the user does in
	// the browser and stop it, sending the trace to jarvisd, as the status icon's "Record a macro…"
	// and "Stop recording" do (`jarvis-agent computer record start|stop`). Start answers the
	// recording's id; stop "<id> <events>".
	ComputerRecordStart = "computer-record-start"
	ComputerRecordStop  = "computer-record-stop"
	// ComputerRecordDesktop starts a recording of the desktop instead (`jarvis-agent computer
	// record start --desktop`; macOS); ComputerRecordStop stops it.
	ComputerRecordDesktop = "computer-record-desktop"
	// Permissions answers the macOS grants the agent holds itself, as "name=status" pairs
	// ("accessibility=granted microphone=not_asked"): the setup page says "restart Jarvis to
	// apply" for one granted since the agent started.
	Permissions = "permissions"
	SettingsGet = "settings-get"
	SettingsSet = "settings-set"
	// SecretsGet and SecretsSet list and set the packages' secrets for the setup page's Secrets
	// section (the request's settings: key → value, "" clears); the answer is JSON, and never
	// holds a sensitive value.
	SecretsGet = "secrets-get"
	SecretsSet = "secrets-set"
)

// Commands is every command the agent accepts.
var Commands = []string{ShowRunning, Quit, Ping, VoiceOn, VoiceOff, Health, ComputerStop, ComputerStatus, ComputerOn, ComputerOff,
	ComputerRecordStart, ComputerRecordStop, ComputerRecordDesktop, Permissions, SettingsGet, SettingsSet, SecretsGet, SecretsSet}

// IOTimeout bounds a request and its answer.
const IOTimeout = 3 * time.Second

// RecordTimeout bounds the recording commands: stopping waits up to 10 s for the browser
// extension to send its last events.
const RecordTimeout = 15 * time.Second

// Timeout bounds cmd's request and answer.
func Timeout(cmd string) time.Duration {
	if cmd == ComputerRecordStart || cmd == ComputerRecordStop || cmd == ComputerRecordDesktop {
		return RecordTimeout
	}
	return IOTimeout
}

type request struct {
	Cmd      string         `json:"cmd"`
	Settings map[string]any `json:"settings,omitempty"`
}

type response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Answer is what a command reports (computer-status).
	Answer string `json:"answer,omitempty"`
	// Version is the answering agent's version (every answer, from agents that know it).
	Version string `json:"version,omitempty"`
}

type RejectedError struct{ Message string }

func (e *RejectedError) Error() string { return e.Message }

// Reply is an agent's answer.
type Reply struct {
	Version string // "" from an agent that predates it
	Answer  string // what the command reported, if anything
}

// Handler runs a command (one of Commands).
type Handler func(cmd string) error

// AnswerHandler runs a command and returns what it reports.
type AnswerHandler func(cmd string) (string, error)

// Serve answers connections on ln until ctx ends or ln is closed.
func Serve(ctx context.Context, ln net.Listener, h Handler) error {
	return ServeVersion(ctx, ln, h, "")
}

// ServeVersion is Serve, naming version in every answer.
func ServeVersion(ctx context.Context, ln net.Listener, h Handler, version string) error {
	return ServeAnswers(ctx, ln, func(cmd string) (string, error) { return "", h(cmd) }, version)
}

// ServeAnswers is ServeVersion with a handler that reports something.
type RequestHandler func(cmd string, settings map[string]any) (string, error)

func ServeAnswers(ctx context.Context, ln net.Listener, h AnswerHandler, version string) error {
	return ServeRequests(ctx, ln, func(cmd string, _ map[string]any) (string, error) { return h(cmd) }, version)
}

func ServeRequests(ctx context.Context, ln net.Listener, h RequestHandler, version string) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handle(c, h, version)
	}
}

func handle(c net.Conn, h RequestHandler, version string) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(IOTimeout))
	line, err := bufio.NewReader(io.LimitReader(c, 64<<10)).ReadBytes('\n')
	var req request
	resp := response{OK: true}
	switch {
	case err != nil:
		return
	case json.Unmarshal(line, &req) != nil:
		resp = response{Error: "bad request"}
	case !slices.Contains(Commands, req.Cmd):
		resp = response{Error: fmt.Sprintf("unknown command %q", req.Cmd)}
	default:
		_ = c.SetDeadline(time.Now().Add(Timeout(req.Cmd)))
		answer, err := h(req.Cmd, req.Settings)
		if err != nil {
			resp = response{Error: err.Error()}
		} else {
			resp.Answer = answer
		}
	}
	resp.Version = version
	b, _ := json.Marshal(resp)
	_, _ = c.Write(append(b, '\n'))
}

// Dialer connects to the control socket (browser.Dial on the real path; a pipe in tests).
type Dialer func() (net.Conn, error)

// ErrNotRunning: nothing answers on the socket.
var ErrNotRunning = errors.New("the agent isn't running")

// Send asks the running agent to do cmd. ErrNotRunning when no agent answers.
func Send(dial Dialer, cmd string) error {
	_, err := Ask(dial, cmd)
	return err
}

// Ask is Send, returning the answer.
func Ask(dial Dialer, cmd string) (Reply, error) { return ask(dial, cmd, nil, false) }

// AskSettings preserves unexpected dial failures: they do not prove the agent stopped.
func AskSettings(dial Dialer, values map[string]any) (Reply, error) {
	cmd := SettingsGet
	if values != nil {
		cmd = SettingsSet
	}
	return ask(dial, cmd, values, true)
}

// AskSecrets is AskSettings for the packages' secrets: values nil lists them.
func AskSecrets(dial Dialer, values map[string]any) (Reply, error) {
	cmd := SecretsGet
	if values != nil {
		cmd = SecretsSet
	}
	return ask(dial, cmd, values, true)
}

// maxAnswer bounds an answer line (the secrets list carries the packages' setup guides).
const maxAnswer = 1 << 20

func ask(dial Dialer, cmd string, values map[string]any, strict bool) (Reply, error) {
	c, err := dial()
	if err != nil {
		if strict && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) {
			return Reply{}, err
		}
		return Reply{}, ErrNotRunning
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(Timeout(cmd)))
	b, _ := json.Marshal(request{Cmd: cmd, Settings: values})
	if _, err := c.Write(append(b, '\n')); err != nil {
		return Reply{}, err
	}
	line, err := bufio.NewReader(io.LimitReader(c, maxAnswer)).ReadBytes('\n')
	if err != nil {
		return Reply{}, fmt.Errorf("the agent didn't answer: %w", err)
	}
	var resp response
	if err := json.Unmarshal(line, &resp); err != nil {
		return Reply{}, err
	}
	r := Reply{Version: resp.Version, Answer: resp.Answer}
	if !resp.OK {
		return r, &RejectedError{Message: resp.Error}
	}
	return r, nil
}

// WaitGone waits until no agent answers (after Quit), checking up to attempts times.
func WaitGone(ctx context.Context, dial Dialer, attempts int, pause func()) bool {
	for n := 0; n < attempts && ctx.Err() == nil; n++ {
		if errors.Is(Send(dial, Ping), ErrNotRunning) {
			return true
		}
		pause()
	}
	return false
}

// WaitSend retries Send while the agent isn't up yet: after starting one, until it opens its
// socket. pause is called between attempts (time.Sleep; a no-op in tests).
func WaitSend(ctx context.Context, dial Dialer, cmd string, attempts int, pause func()) error {
	for n := 0; ; n++ {
		err := Send(dial, cmd)
		if !errors.Is(err, ErrNotRunning) || n+1 >= attempts || ctx.Err() != nil {
			return err
		}
		pause()
	}
}
