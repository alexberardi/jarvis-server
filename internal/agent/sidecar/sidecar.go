// Package sidecar is the Python package sidecar: the Go agent starts one Python child, kept
// warm, that loads IJarvisCommand packages and answers JSON-lines requests over stdin/stdout.
// Go keeps the node identity, key and MQTT; the child only ever sees tool calls. The packages
// are the ones internal/agent/packages installed (a commands .json file), or for the spike's
// --sidecar-commands, the modules in a directory. Live is the one in service.
//
// Storage (JarvisStorage's secrets and command data) is answered from the agent's settings
// store over the same pipes (DESIGN §16): the child asks between a request and its reply.
// With a Host (the Pi profile), the SDK's other backends ask the same way.
//
// Not built yet (see docs/agent/DESIGN.md): restart-on-crash, per-call cancellation.
package sidecar

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// Storage is the agent's settings store as the child's StorageBackend reaches it
// (*nodesettings.Store implements it).
type Storage interface {
	Secret(key, scope string, uid *int64) string
	SetSecret(key, value, scope, valueType string, uid *int64) error
	DeleteSecret(key, scope string, uid *int64) error
	SaveData(command, key string, data nodesettings.Object, expires *time.Time) error
	Data(command, key string, now time.Time) (nodesettings.Object, bool)
	Records(command string, now time.Time) []nodesettings.Record
	DeleteData(command, key string) (bool, error)
	DeleteAllData(command string) (int, error)
}

// secretLister is the part of a Storage that lists secrets (nodesettings.Store), for the
// Python node's secret_service.get_all_secrets and get_secret_scope.
type secretLister interface {
	Secrets(scope string, uid *int64) []nodesettings.SecretRow
	ScopeOf(key string) string
}

// Host answers the child's SDK backend requests other than storage (llm.*, cc.*, timer.*,
// audio.*, alerts.*, inbox.*, signals.*: docs/agent/go-pi-node.md §5.2). The result is
// JSON-encoded back to the child; an error reaches the command as an exception, which the
// SDK's helpers turn into their safe default.
type Host interface {
	Answer(ctx context.Context, method string, params json.RawMessage) (any, error)
}

// Subset is a Host that serves only some backend families ("llm", "cc", "timer", "audio",
// "alerts", "inbox", "signals", "invoker"): the child registers those and the rest keep the
// SDK's defaults (sdkhost.Host on a desktop, which has no timers or volume). None: all of them.
type Subset interface {
	Backends() []string
}

// Takeover is a Host that takes over the speaker for a music command (sdkhost.Host on a Pi):
// BeforeCall runs before every call, with the command's declared takes_over_playback_binary
// ("" when it declares none), and stops the other players when the call is a "play".
type Takeover interface {
	BeforeCall(ctx context.Context, command, declared string, args map[string]any)
}

// Options are what a sidecar's commands reach in the agent. Storage nil leaves storage calls
// unanswered (a secret reads as unset); Host nil registers no other backend in the child.
type Options struct {
	Storage Storage
	Host    Host
}

//go:embed jarvis_sidecar.py
var hostScript []byte

// nodeCompat is the Python node's modules that Pantry packages import (nodecompat/README.md),
// written beside the script for every child.
//
//go:embed all:nodecompat
var nodeCompat embed.FS

// writeNodeCompat writes nodecompat/ under dir and returns its path.
func writeNodeCompat(dir string) (string, error) {
	root := filepath.Join(dir, "nodecompat")
	err := fs.WalkDir(nodeCompat, "nodecompat", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		b, err := nodeCompat.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
	return root, err
}

// Sidecar is one running Python child. Requests are serialised: the child handles one at a
// time, which is enough for a spike and matches how a Pi node runs commands.
type Sidecar struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Scanner
	log   *slog.Logger
	dir   string
	// logged closes when the child's stderr is read to the end.
	logged chan struct{}

	mu      sync.Mutex
	nextID  int
	tools   []node.ToolDef
	secrets map[string][]nodesettings.SecretSpec
	extras  map[string]extras
	browser []nodesettings.DataCommand
	context []nodesettings.ContextCommand
	pkgOf   map[string]string              // command -> the installed package it came from
	player  map[string]string              // command -> its takes_over_playback_binary
	music   []MusicCommand                 // the IJarvisMusicCommand sources, in load order
	failed  map[string]string              // package -> why its commands didn't load
	scopes  map[string]map[string][]string // package -> sign-in provider -> scopes
	agents  []AgentDef
	// agentComps are the agents as the settings snapshot lists them (Devices().Agents).
	agentComps []nodesettings.DeviceComponent

	devMu   sync.Mutex
	devices nodesettings.Devices
	store   Storage
	host    Host
	now     func() time.Time
}

// extras are the snapshot fields a package may declare beyond its secrets.
type extras struct {
	AssociatedService string          `json:"associated_service"`
	SetupGuide        json.RawMessage `json:"setup_guide"`
}

type request struct {
	ID     int            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

type reply struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
	// From is "child" on a reverse request (the child's storage asking the agent).
	From   string          `json:"from"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Start launches python with the embedded host script over commandsDir (a directory of modules,
// or an installed-packages .json file) and loads the tool list.
// st answers the commands' storage calls; nil leaves them unanswered (a secret reads as unset).
func Start(ctx context.Context, python, commandsDir string, log *slog.Logger, st Storage) (*Sidecar, error) {
	return StartWith(ctx, python, commandsDir, log, Options{Storage: st})
}

// StartWith is Start with the Pi's backends: o.Host set registers them in the child.
func StartWith(ctx context.Context, python, commandsDir string, log *slog.Logger, o Options) (*Sidecar, error) {
	// Not CommandContext: the child lives as long as the Sidecar, and Close ends it.
	cmd, dir, err := child(python, commandsDir, o)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	logged := make(chan struct{})
	go func() { // the child's stderr is its log
		defer close(logged)
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			log.Info("sidecar", "line", sc.Text())
		}
	}()
	out := bufio.NewScanner(stdout)
	out.Buffer(make([]byte, 64<<10), 16<<20)
	s := &Sidecar{cmd: cmd, stdin: stdin, out: out, log: log, logged: logged, dir: dir, store: o.Storage, host: o.Host, now: time.Now,
		secrets: map[string][]nodesettings.SecretSpec{}, extras: map[string]extras{}, pkgOf: map[string]string{},
		player: map[string]string{}}
	var desc struct {
		Tools []struct {
			Name        string                    `json:"name"`
			ClientTool  map[string]any            `json:"client_tool"`
			Command     map[string]any            `json:"command"`
			Secrets     []nodesettings.SecretSpec `json:"secrets"`
			DataBrowser *nodesettings.DataCommand `json:"data_browser"`
			Package     string                    `json:"package"`
			ContextOps  []json.RawMessage         `json:"context_operations"`
			ContextDesc string                    `json:"call_context_description"`
			Player      string                    `json:"takes_over_playback_binary"`
			Music       bool                      `json:"music"`
			extras
		} `json:"tools"`
		Failed map[string]string              `json:"failed"`
		Scopes map[string]map[string][]string `json:"provider_scopes"`
		Agents []struct {
			Name         string                    `json:"name"`
			Package      string                    `json:"package"`
			Interval     int                       `json:"interval_seconds"`
			RunOnStartup bool                      `json:"run_on_startup"`
			Description  string                    `json:"description"`
			Secrets      []nodesettings.SecretSpec `json:"secrets"`
		} `json:"agents"`
		Daemons []struct {
			Name        string                    `json:"name"`
			Description string                    `json:"description"`
			Secrets     []nodesettings.SecretSpec `json:"secrets"`
		} `json:"daemons"`
		deviceComponents
	}
	if err := s.roundTrip("describe", nil, &desc); err != nil {
		s.Close()
		return nil, fmt.Errorf("describe: %w", err)
	}
	for _, t := range desc.Tools {
		s.tools = append(s.tools, node.ToolDef{Name: t.Name, ClientTool: t.ClientTool, Command: t.Command})
		s.secrets[t.Name] = t.Secrets
		s.extras[t.Name] = t.extras
		if t.Package != "" {
			s.pkgOf[t.Name] = t.Package
		}
		s.context = append(s.context, nodesettings.ContextCommand{Name: t.Name, Operations: t.ContextOps,
			Description: contextDescription(t.ContextDesc, t.ContextOps)})
		if t.Player != "" {
			s.player[t.Name] = t.Player
		}
		if t.Music {
			s.music = append(s.music, MusicCommand{Name: t.Name, Binary: t.Player})
		}
		if b := t.DataBrowser; b != nil { // nil: its settings couldn't be read, so it stays out
			b.Name = t.Name
			s.browser = append(s.browser, *b)
		}
	}
	s.failed = desc.Failed
	s.scopes = desc.Scopes
	gen := sidecarGen.Add(1)
	for _, a := range desc.Agents {
		s.agents = append(s.agents, AgentDef{Name: a.Name, Package: a.Package,
			Interval: time.Duration(a.Interval) * time.Second, RunOnStartup: a.RunOnStartup, Sidecar: gen})
		// The settings snapshot's agents (the app's Tasks tab), with their settings.
		s.agentComps = append(s.agentComps, nodesettings.DeviceComponent{Secrets: a.Secrets, Entry: map[string]any{
			"agent_name": a.Name, "description": a.Description, "enabled": true,
			"schedule": map[string]any{"interval_seconds": a.Interval, "run_on_startup": a.RunOnStartup},
		}})
	}
	for _, d := range desc.Daemons {
		// A daemon's settings (a bot's token) are entered where an agent's are: the settings
		// snapshot's agents, marked as a daemon (always running, no interval).
		s.agentComps = append(s.agentComps, nodesettings.DeviceComponent{Secrets: d.Secrets, Entry: map[string]any{
			"agent_name": d.Name, "description": d.Description, "enabled": true, "daemon": true,
			"schedule": map[string]any{"interval_seconds": 0, "run_on_startup": true},
		}})
	}
	s.setDevices(desc.deviceComponents)
	return s, nil
}

// child is the command that runs the host script over target (not started), with the node's
// backends registered when o.Host is set, and the temporary directory the script is in.
func child(python, target string, o Options, more ...string) (*exec.Cmd, string, error) {
	dir, err := os.MkdirTemp("", "jarvis-sidecar-")
	if err != nil {
		return nil, "", err
	}
	script := filepath.Join(dir, "jarvis_sidecar.py")
	if err := os.WriteFile(script, hostScript, 0o600); err != nil {
		os.RemoveAll(dir)
		return nil, "", err
	}
	compat, err := writeNodeCompat(dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, "", err
	}
	args := []string{"-u", script, target}
	if o.Host != nil {
		flag := "--backends"
		if s, ok := o.Host.(Subset); ok && len(s.Backends()) > 0 {
			flag += "=" + strings.Join(s.Backends(), ",")
		}
		args = append(args, flag)
	}
	cmd := exec.Command(python, append(args, more...)...)
	// UTF-8 both ways whatever the platform's locale (Windows' Python would speak cp1252).
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1", "PYTHONIOENCODING=utf-8", "JARVIS_NODECOMPAT="+compat)
	return cmd, dir, nil
}

// Failed are the installed packages whose commands didn't load, with why.
func (s *Sidecar) Failed() map[string]string { return s.failed }

// ProviderScopes are the scopes the packages ask each sign-in provider for, by package:
// jarvisd's PUT /api/v0/node/provider-scopes body's "packages". Read now, as every user with
// settings (a package's sign-in can follow a user's setting, calendar's CALENDAR_TYPE); the set
// read at start if the sidecar can't answer.
func (s *Sidecar) ProviderScopes() map[string]map[string][]string {
	var res struct {
		Packages map[string]map[string][]string `json:"packages"`
	}
	if err := s.roundTrip("provider_scopes", nil, &res); err != nil {
		s.log.Warn("sidecar: provider scopes not read again; the ones read at start stand", "err", err)
		return s.scopes
	}
	return res.Packages
}

// Package is the installed package a command came from ("" for none).
func (s *Sidecar) Package(command string) string { return s.pkgOf[command] }

// PackageCommands are the names of the commands that came from package pkg, sorted.
func (s *Sidecar) PackageCommands(pkg string) []string {
	out := []string{}
	for c, p := range s.pkgOf {
		if p == pkg {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}

// Commands are the sidecar's commands with their declared secrets, for the settings snapshot.
func (s *Sidecar) Commands() []nodesettings.Command {
	out := make([]nodesettings.Command, 0, len(s.tools))
	for _, t := range s.tools {
		desc, _ := t.Command["description"].(string)
		x := s.extras[t.Name]
		c := nodesettings.Command{Name: t.Name, Description: desc, Secrets: s.secrets[t.Name],
			AssociatedService: x.AssociatedService, SetupGuide: x.SetupGuide}
		for _, cc := range s.context {
			if cc.Name == t.Name && len(cc.Operations) > 0 {
				c.SharesContext, c.CallContextDescription = true, cc.Description
			}
		}
		out = append(out, c)
	}
	return out
}

// UserSecrets are the commands' declared secrets as uid sees them (required_secrets read with
// that user set), for that user's settings snapshot: Commands' lists were read at start with no
// user, so a package whose fields follow a user-scoped setting (email's IMAP fields once that
// user's EMAIL_PROVIDER is not gmail) shows only its defaults there.
func (s *Sidecar) UserSecrets(_ context.Context, uid int64) (map[string][]nodesettings.SecretSpec, error) {
	var res struct {
		Secrets map[string][]nodesettings.SecretSpec `json:"secrets"`
	}
	if err := s.roundTrip("user_secrets", map[string]any{"user_id": uid}, &res); err != nil {
		return nil, err
	}
	return res.Secrets, nil
}

// UserAuth are the commands' own OAuth sign-ins as uid sees them (no client secret), for that
// user's settings snapshot: the phone's "Authenticate with" button.
func (s *Sidecar) UserAuth(_ context.Context, uid int64) (map[string]json.RawMessage, error) {
	var res struct {
		Auth map[string]json.RawMessage `json:"auth"`
	}
	if err := s.roundTrip("user_auth", map[string]any{"user_id": uid}, &res); err != nil {
		return nil, err
	}
	return res.Auth, nil
}

// PackageSetup is a package's Secrets page as uid sees it, its fields read with draft's values in
// place of the saved ones. fieldsOnly skips the pickers' choices, which may ask a server.
func (s *Sidecar) PackageSetup(_ context.Context, pkg string, uid *int64, draft map[string]string, fieldsOnly bool) (nodesettings.PackageSetup, error) {
	var res struct {
		nodesettings.PackageSetup
		Missing bool `json:"missing"`
	}
	err := s.roundTrip("package_setup", map[string]any{"package": pkg, "user_id": uid, "draft": draft, "fields_only": fieldsOnly}, &res)
	if err == nil && res.Missing {
		err = nodesettings.ErrNoPackage
	}
	return res.PackageSetup, err
}

// PackageCheck reads something real with the package as uid (their events, their email).
func (s *Sidecar) PackageCheck(_ context.Context, pkg string, uid *int64) (nodesettings.CheckResult, error) {
	var res nodesettings.CheckResult
	err := s.roundTrip("package_check", map[string]any{"package": pkg, "user_id": uid}, &res)
	return res, err
}

// SecretKey is one secret a package declares (its key and scope).
type SecretKey struct {
	Key   string `json:"key"`
	Scope string `json:"scope"`
}

// SecretKeys are the secrets each loaded package declares, by package.
func (s *Sidecar) SecretKeys() (map[string][]SecretKey, error) {
	var res struct {
		Packages map[string][]SecretKey `json:"packages"`
	}
	if err := s.roundTrip("secret_keys", nil, &res); err != nil {
		return nil, err
	}
	return res.Packages, nil
}

// DataCommands are the commands' mobile data-browser settings, read once at start.
func (s *Sidecar) DataCommands() []nodesettings.DataCommand { return s.browser }

// Summaries runs each record through its command's display_summary in one round trip.
func (s *Sidecar) Summaries(_ context.Context, command string, records []nodesettings.Object) ([]map[string]any, error) {
	var res struct {
		Summaries []map[string]any `json:"summaries"`
	}
	if err := s.roundTrip("data_summaries", map[string]any{"command_name": command, "records": records}, &res); err != nil {
		return nil, err
	}
	return res.Summaries, nil
}

// Create runs the command's data_browser_create, which stamps uid as the owner and saves the
// record through JarvisStorage (back into the agent's store, mid-request).
func (s *Sidecar) Create(_ context.Context, command string, values nodesettings.Object, uid json.Number) (string, json.RawMessage, error) {
	var who any // JSON null for no user: the command refuses it
	if uid != "" {
		who = uid
	}
	var res struct {
		Key      string          `json:"key"`
		Record   json.RawMessage `json:"record"`
		Rejected *string         `json:"rejected"`
		Failed   *string         `json:"failed"`
	}
	err := s.roundTrip("data_create", map[string]any{"command_name": command, "fields": values, "requesting_user_id": who}, &res)
	switch {
	case err != nil:
		return "", nil, err
	case res.Rejected != nil:
		return "", nil, &nodesettings.ErrRejected{Message: *res.Rejected}
	case res.Failed != nil:
		return "", nil, errors.New(*res.Failed)
	}
	return res.Key, res.Record, nil
}

// ContextCommands are the commands with the context operations they declared, read once at start.
func (s *Sidecar) ContextCommands() []nodesettings.ContextCommand { return s.context }

// ContextQuery runs one context operation as uid (nil: no user) and returns its result dict.
// An error is the operation raising, or the sidecar failing.
func (s *Sidecar) ContextQuery(_ context.Context, command, operation string, params json.RawMessage, uid *int64) (nodesettings.Object, error) {
	var who any // JSON null for no user
	if uid != nil {
		who = *uid
	}
	var res struct {
		Result *nodesettings.Object `json:"result"`
		Raised *string              `json:"raised"`
	}
	err := s.roundTrip("context_query", map[string]any{"command_name": command, "operation": operation, "params": params, "user_id": who}, &res)
	switch {
	case err != nil:
		return nodesettings.Object{}, err
	case res.Raised != nil:
		return nodesettings.Object{}, errors.New(*res.Raised)
	case res.Result == nil:
		return nodesettings.Object{}, errors.New("context_query: no result")
	}
	return *res.Result, nil
}

// TileData runs a command's get_tile_data for one board tile as uid (nil: no user): the tile's
// checked wire form, or a TileError (docs/PACKAGE-TILES.md). Any other error is the sidecar
// failing.
func (s *Sidecar) TileData(_ context.Context, command, tileID string, params json.RawMessage, uid *int64) (json.RawMessage, error) {
	var who any // JSON null for no user
	if uid != nil {
		who = *uid
	}
	var res struct {
		Data   json.RawMessage `json:"data"`
		Failed *string         `json:"failed"`
		Code   string          `json:"code"`
	}
	if err := s.roundTrip("tile_data", map[string]any{"command_name": command, "tile_id": tileID, "params": params, "user_id": who}, &res); err != nil {
		return nil, err
	}
	if res.Failed != nil {
		return nil, &nodesettings.TileError{Code: res.Code, Message: *res.Failed}
	}
	if len(res.Data) == 0 {
		return nil, errors.New("tile_data: no result")
	}
	return res.Data, nil
}

// DueReminder is one reminder reminders_due found due and marked announced.
type DueReminder struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	UserID *int64 `json:"user_id"`
}

// RemindersDue is one run of the Python node's reminder agent in the child (its
// services.reminder_service, the one owner of the reminders): the due ones, now marked
// announced (a recurring one moved to its next time) and pushed to their owner's phone when
// that setting is on, and how many were pending before it. An error: no built-in reminder
// command in this sidecar.
func (s *Sidecar) RemindersDue(_ context.Context) ([]DueReminder, int, error) {
	var res struct {
		Due     []DueReminder `json:"due"`
		Pending int           `json:"pending"`
	}
	if err := s.roundTrip("reminders_due", map[string]any{}, &res); err != nil {
		return nil, 0, err
	}
	return res.Due, res.Pending, nil
}

// TokenRefresh is one run of the Python node's token refresh agent in the child: every
// package command and device family with requires_background_refresh gets its OAuth token
// renewed (once per provider) when it is close to expiry. The answer is each provider's
// outcome ("ok", "fresh", "failed", "error"; per user "u<id>:ok, ..."), never a token.
func (s *Sidecar) TokenRefresh(_ context.Context) (map[string]string, error) {
	var res struct {
		Results map[string]string `json:"results"`
	}
	if err := s.roundTrip("token_refresh", map[string]any{}, &res); err != nil {
		return nil, err
	}
	return res.Results, nil
}

// AgentDef is one installed package's background agent (an IJarvisAgent) and its schedule.
type AgentDef struct {
	Name, Package string
	Interval      time.Duration
	RunOnStartup  bool
	// Sidecar numbers the sidecar that loaded it: a reinstalled test agent comes from a new one.
	Sidecar uint64
}

// sidecarGen numbers the sidecars started by this process (AgentDef.Sidecar).
var sidecarGen atomic.Uint64

// Agents are the packages' background agents, read once at start (a Pi's sidecar).
func (s *Sidecar) Agents() []AgentDef { return s.agents }

// RunAgent is one run of an agent (its run(), then its get_alerts()): the alerts, each the
// SDK's Alert.to_dict(). An error is the run raising, or the sidecar failing. The sidecar
// serves nothing else while it runs.
func (s *Sidecar) RunAgent(_ context.Context, name string) ([]json.RawMessage, error) {
	var res struct {
		Alerts []json.RawMessage `json:"alerts"`
		Error  *string           `json:"error"`
	}
	if err := s.roundTrip("agent_run", map[string]any{"name": name}, &res); err != nil {
		return nil, err
	}
	if res.Error != nil {
		return nil, errors.New(*res.Error)
	}
	return res.Alerts, nil
}

// AgentContext is each package agent's context after its last run ({"home_assistant": {...}}),
// for a conversation's node_context.agents, as the Python node sent; nil when none has any.
func (s *Sidecar) AgentContext(context.Context) (map[string]json.RawMessage, error) {
	var res struct {
		Agents map[string]json.RawMessage `json:"agents"`
	}
	if err := s.roundTrip("agent_context", nil, &res); err != nil {
		return nil, err
	}
	if len(res.Agents) == 0 {
		return nil, nil
	}
	return res.Agents, nil
}

func (s *Sidecar) roundTrip(method string, params map[string]any, out any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := s.nextID
	b, err := json.Marshal(request{ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	if _, err := s.stdin.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("sidecar gone: %w", err)
	}
	var r reply
	for {
		if !s.out.Scan() {
			if err := s.out.Err(); err != nil {
				return err
			}
			return errors.New("sidecar exited")
		}
		r = reply{}
		if err := json.Unmarshal(s.out.Bytes(), &r); err != nil {
			return fmt.Errorf("bad sidecar reply: %w", err)
		}
		if r.From != "child" {
			break
		}
		// The child's storage asking, mid-request: answer and keep waiting for the reply.
		if err := s.answer(r); err != nil {
			return fmt.Errorf("sidecar gone: %w", err)
		}
	}
	if r.ID != id {
		return fmt.Errorf("sidecar reply id %d, want %d", r.ID, id)
	}
	if r.Error != "" {
		return errors.New(r.Error)
	}
	return json.Unmarshal(r.Result, out)
}

// Available is the tool list loaded at start (packages don't change under a running sidecar).
func (s *Sidecar) Available(context.Context) []node.ToolDef { return s.tools }

// Call forwards one tool call. The context's deadline is not yet propagated to the child.
func (s *Sidecar) Call(ctx context.Context, name string, args map[string]any, req node.Request) (map[string]any, bool) {
	known := false
	for _, t := range s.tools {
		known = known || t.Name == name
	}
	if !known {
		return nil, false
	}
	if tk, ok := s.host.(Takeover); ok {
		tk.BeforeCall(ctx, name, s.player[name], args)
	}
	r := map[string]any{"tool_call_id": req.ToolCallID, "voice_command": req.VoiceCommand}
	if req.UserID != nil {
		r["user_id"] = *req.UserID
	}
	var res struct {
		Output  map[string]any `json:"output"`
		Signals *struct {
			WaitForInput       bool   `json:"wait_for_input"`
			ClearHistory       bool   `json:"clear_history"`
			OnResponseComplete string `json:"on_response_complete"`
		} `json:"signals"`
	}
	if err := s.roundTrip("call", map[string]any{"command_name": name, "arguments": args, "request": r}, &res); err != nil {
		return node.Fail("sidecar: %v", err), true
	}
	if res.Output == nil {
		return node.Fail("sidecar returned no output"), true
	}
	if sg := res.Signals; sg != nil {
		sig := node.Signals{WaitForInput: sg.WaitForInput, ClearHistory: sg.ClearHistory}
		if token := sg.OnResponseComplete; token != "" {
			sig.OnResponseComplete = func() error {
				var done struct {
					Ran bool `json:"ran"`
				}
				if err := s.roundTrip("complete", map[string]any{"token": token}, &done); err != nil {
					return err
				}
				if !done.Ran {
					return fmt.Errorf("sidecar no longer holds %s's deferred step", name)
				}
				return nil
			}
		}
		res.Output[node.SignalsKey] = sig
	}
	return res.Output, true
}

// Close ends the child (closing stdin lets it exit cleanly) and removes its script.
func (s *Sidecar) Close() error {
	_ = s.stdin.Close()
	// Wait closes the stderr pipe, so read the child's last lines first; bounded, as a
	// process the child left behind may hold the pipe open.
	select {
	case <-s.logged:
	case <-time.After(2 * time.Second):
	}
	err := s.cmd.Wait()
	os.RemoveAll(s.dir)
	return err
}

// storageParams are the fields of a child's storage request.
type storageParams struct {
	Command   string              `json:"command"`
	Key       string              `json:"key"`
	Data      nodesettings.Object `json:"data"`
	ExpiresAt *string             `json:"expires_at"`
	Scope     string              `json:"scope"`
	Value     *string             `json:"value"`
	ValueType string              `json:"value_type"`
	UserID    *int64              `json:"user_id"`
}

// answer serves one reverse request from the child.
func (s *Sidecar) answer(q reply) error {
	b, err := s.answerTo(q)
	if err != nil {
		return err
	}
	_, err = s.stdin.Write(b)
	return err
}

// answerTo is the line that answers the child's request q.
func (s *Sidecar) answerTo(q reply) ([]byte, error) {
	var result any
	var err error
	switch {
	case strings.HasPrefix(q.Method, "storage."):
		result, err = s.storage(q.Method, q.Params)
	case s.host != nil:
		result, err = s.host.Answer(context.Background(), q.Method, q.Params)
	default:
		err = fmt.Errorf("unknown method %q", q.Method)
	}
	out := map[string]any{"to": "child", "id": q.ID, "result": result}
	if err != nil {
		s.log.Warn("sidecar: backend call failed", "method", q.Method, "err", err)
		out = map[string]any{"to": "child", "id": q.ID, "error": err.Error()}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// expiry parses the child's expires_at (Python isoformat; a naive time is local, as the node's).
func expiry(p *string) (*time.Time, error) {
	if p == nil || *p == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, *p, time.Local); err == nil {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("bad expires_at %q", *p)
}

// isoformat is Python's datetime.isoformat() of t in UTC (microseconds only when non-zero).
func isoformat(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond()/1000 != 0 {
		return t.Format("2006-01-02T15:04:05.000000+00:00")
	}
	return t.Format("2006-01-02T15:04:05+00:00")
}

func (s *Sidecar) storage(method string, raw json.RawMessage) (any, error) {
	if s.store == nil {
		return nil, errors.New("no storage on this agent")
	}
	var p storageParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
	}
	switch method {
	case "storage.get_secret":
		if v := s.store.Secret(p.Key, p.Scope, p.UserID); v != "" {
			return v, nil
		}
		return nil, nil // Python None: unset
	case "storage.set_secret":
		if p.Value == nil {
			return nil, errors.New("set_secret without a value")
		}
		return nil, s.store.SetSecret(p.Key, *p.Value, p.Scope, p.ValueType, p.UserID)
	case "storage.all_secrets", "storage.secret_scope":
		// N:'s secret_service.get_all_secrets / get_secret_scope, for packages written for the
		// Python node (nodecompat/services/secret_service.py); a store without them answers none.
		sl, ok := s.store.(secretLister)
		if !ok {
			return nil, nil
		}
		if method == "storage.secret_scope" {
			if sc := sl.ScopeOf(p.Key); sc != "" {
				return sc, nil
			}
			return nil, nil
		}
		return sl.Secrets(p.Scope, p.UserID), nil
	case "storage.delete_secret":
		return nil, s.store.DeleteSecret(p.Key, p.Scope, p.UserID)
	case "storage.save":
		exp, err := expiry(p.ExpiresAt)
		if err != nil {
			return nil, err
		}
		return nil, s.store.SaveData(p.Command, p.Key, p.Data, exp)
	case "storage.get":
		if d, ok := s.store.Data(p.Command, p.Key, s.now()); ok {
			return d, nil
		}
		return nil, nil
	case "storage.get_all":
		// As the Pi's CommandDataRepository.get_all: each record with its key and expiry.
		out := []nodesettings.Object{}
		for _, r := range s.store.Records(p.Command, s.now()) {
			d := r.Data
			key, _ := json.Marshal(r.Key)
			d.Set("_data_key", key)
			exp := json.RawMessage("null")
			if r.ExpiresAt != nil {
				exp, _ = json.Marshal(isoformat(*r.ExpiresAt))
			}
			d.Set("_expires_at", exp)
			out = append(out, d)
		}
		return out, nil
	case "storage.delete":
		return s.store.DeleteData(p.Command, p.Key)
	case "storage.delete_all":
		return s.store.DeleteAllData(p.Command)
	}
	return nil, fmt.Errorf("unknown storage method %q", method)
}

// contextDescription is what a command shares with call plans, for the user: its
// call_context_description, else its first operation's description.
func contextDescription(own string, ops []json.RawMessage) string {
	if strings.TrimSpace(own) != "" {
		return strings.TrimSpace(own)
	}
	for _, raw := range ops {
		var op struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(raw, &op) == nil && op.Description != "" {
			return op.Description
		}
	}
	return ""
}
