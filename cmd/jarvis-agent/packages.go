package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/node"
	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
	"github.com/alexberardi/jarvis-server/internal/agent/packages"
	"github.com/alexberardi/jarvis-server/internal/agent/sdkhost"
	"github.com/alexberardi/jarvis-server/internal/agent/sidecar"
)

// newPackages is the installed Pantry packages under root, served by live (DESIGN.md §6).
// JARVIS_AGENT_UV runs that uv instead of downloading the pinned one; JARVIS_AGENT_SDK installs
// that jarvis-command-sdk requirement instead of the pinned commit (a local checkout, say).
// host answers the packages' SDK backends: all of them on a Pi (pibuiltins.go), the
// command-center and alert families on a desktop (sdkhost.DesktopBackends).
func newPackages(root string, live *sidecar.Live, st sidecar.Storage, host *sdkhost.Host, log *slog.Logger) *packages.Manager {
	hc := &http.Client{Timeout: 5 * time.Minute}
	var h sidecar.Host // a nil *sdkhost.Host must stay a nil interface: no backends
	if host != nil {
		h = host
	}
	secrets, _ := st.(packages.SecretStore) // the node settings store; a test install's go with it
	return &packages.Manager{
		Root: root,
		Python: &packages.Python{Root: root, UV: os.Getenv("JARVIS_AGENT_UV"), SDK: os.Getenv("JARVIS_AGENT_SDK"),
			HTTP: hc, Run: packages.ExecRunner, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH},
		HTTP:     hc,
		GOOS:     runtime.GOOS,
		Sidecars: packages.LiveSidecars{Live: live, Log: log, Storage: st, Host: h},
		Log:      log,
		Secrets:  secrets,
	}
}

// wirePackages answers the app's package install, uninstall and revert requests and Forge test
// installs, and lists
// the installed packages in report_tools. Call it after wireNodeSettings (which sets Topics).
func wirePackages(r *node.Runner, pm *packages.Manager, live *sidecar.Live, log *slog.Logger) {
	if pm == nil {
		return
	}
	q := &packages.Requests{NodeID: r.Creds.NodeID, Manager: pm, Log: log}
	if r.Topics == nil {
		r.Topics = map[string]func(context.Context, *node.CC, []byte){}
	}
	// Forge test installs too, on a Pi and a computer alike: they run no system setup.
	topics := append(slices.Clone(packages.Topics), packages.TopicTestInstall)
	for _, topic := range topics {
		r.Topics[topic] = func(ctx context.Context, cc *node.CC, payload []byte) { q.Handle(ctx, cc, topic, payload) }
	}
	r.Packages = pm.Report
	r.AgentContext = func(ctx context.Context) map[string]json.RawMessage { return agentContext(ctx, live, log) }
	// What a Forge test install does (logs, scans, device controls) goes to jarvisd for Send to Forge.
	serve := r.OnConnected
	r.OnConnected = func(ctx context.Context, cc *node.CC) {
		go q.ShipTestEvents(ctx, cc, live.DeviceCall, 5*time.Second)
		if serve != nil {
			serve(ctx, cc)
		} else {
			<-ctx.Done()
		}
	}
}

// wireSetup answers an add-on's Secrets page (nodesettings.Setup) and lets a sealed write set what
// the package declares for the person it is for.
func wireSetup(r *node.Runner, h *nodesettings.Handler, pm *packages.Manager, live *sidecar.Live, log *slog.Logger) {
	if pm == nil || live == nil {
		return
	}
	h.PackageFields = func(ctx context.Context, pkg string, uid *int64, draft map[string]string) ([]nodesettings.SecretSpec, error) {
		d, err := live.PackageSetup(ctx, pkg, uid, draft, true)
		out := make([]nodesettings.SecretSpec, 0, len(d.Fields))
		for _, f := range d.Fields {
			out = append(out, f.SecretSpec)
		}
		return out, err
	}
	h.StoreAuth = func(_ context.Context, pkg, provider string, values map[string]string, uid int64) error {
		vals := make(map[string]any, len(values))
		for k, v := range values {
			vals[k] = v
		}
		who, err := live.StorePackageAuth(pkg, provider, vals, uid)
		if err == nil && who == "" {
			err = fmt.Errorf("nothing in %s signs in with %s", pkg, provider)
		}
		return err
	}
	s := &nodesettings.Setup{Handler: h, Source: live, Manifest: pm.Setup, Log: log}
	r.Requests[nodesettings.TopicSetup] = s.Handle
}

// agentContextWait bounds how long a conversation start or tool report waits for the agents'
// context: the sidecar answers one request at a time and may be in a package agent's run.
const agentContextWait = 2 * time.Second

// agentContext is the package agents' context for node_context.agents and report_tools
// (sidecar.AgentContext), or nil when there is none, it fails, or the sidecar is busy longer
// than agentContextWait (the turn goes on without it, as with no packages).
func agentContext(ctx context.Context, live *sidecar.Live, log *slog.Logger) map[string]json.RawMessage {
	if live == nil {
		return nil
	}
	type result struct {
		agents map[string]json.RawMessage
		err    error
	}
	done := make(chan result, 1)
	go func() {
		a, err := live.AgentContext(ctx)
		done <- result{a, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			log.Warn("agent context unavailable", "err", r.err)
		}
		return r.agents
	case <-time.After(agentContextWait):
		log.Warn("agent context: the sidecar is busy; sending none")
		return nil
	case <-ctx.Done():
		return nil
	}
}
