package cc

import (
	"context"
	"errors"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/computeruse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/prompts"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/serverbrowser"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// A household admin turning Jarvis's own browser on starts the Chromium download; turning it off,
// or a member trying, doesn't. The no-sandbox override is install-wide, not a household's.
func TestServerBrowserSwitch(t *testing.T) {
	e := newEnv(t)
	fetches := 0
	e.m.FetchChromium = func(context.Context) error { fetches++; return nil }
	admin := e.auth.addUser(5, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(6, "hh1", authn.RoleMember)
	put := func(tok, key string, v any) *resp {
		return e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, map[string]any{"value": v}, bearer(tok))
	}

	put(member, settingServerBrowser, true).detail(403, "User has member role, requires admin or higher")
	put(admin, settingServerBrowser, false).want(200)
	if fetches != 0 {
		t.Fatalf("switched off or refused, %d downloads started", fetches)
	}
	put(admin, settingServerBrowser, true).want(200)
	if fetches != 1 {
		t.Fatalf("switched on: %d downloads started, want 1", fetches)
	}
	if !e.m.Settings().Bool(context.Background(), settingServerBrowser, settings.Scope{HouseholdID: "hh1"}) {
		t.Fatal("the household's switch isn't on")
	}
	put(admin, settingBrowserNoSandbox, true).detail(404, "Setting is not household-controllable: "+settingBrowserNoSandbox)

	// The pool is up with the module, and refuses a browser while Chromium isn't installed.
	if e.m.browsers == nil {
		t.Fatal("no browser pool")
	}
}

// A run in Jarvis's own browser never goes to a node: the executor runs it here (here without
// Chromium installed), it has no files, and its approvals are the server browser's own.
func TestServerBrowserRunsStayOnTheServer(t *testing.T) {
	agent := &computerAgent{reply: func(string, map[string]any, int) string { return `{"success": true}` }}
	e := newEnv(t, envOpts{configure: func(m *Module) { m.Publisher = agent; agent.m = m }})
	ctx := context.Background()
	store := &computer.Store{DB: e.m.deps.DB}
	uid := int64(5)
	run, err := store.Create(ctx, computer.Run{HouseholdID: "hh-1", UserID: &uid, NodeID: computer.ServerBrowserNode,
		WorkflowID: "wf_1", Goal: "buy", Target: "browser"})
	if err != nil {
		t.Fatal(err)
	}
	ex := computerExec{m: e.m, store: store}
	tgt := computeruse.Target{Kind: "browser", Site: "shop.example"}
	if _, err := ex.Observe(ctx, computer.Observe{RunID: run.ID, Target: tgt, Snapshot: true}); !errors.Is(err, serverbrowser.ErrNoChromium) {
		t.Fatalf("observe: %v", err)
	}
	if _, err := ex.Act(ctx, computer.Batch{RunID: run.ID, Target: tgt, Actions: []computeruse.Action{{Kind: "wait", Intent: "w", MS: 1}}}); !errors.Is(err, serverbrowser.ErrNoChromium) {
		t.Fatalf("act: %v", err)
	}
	// Its files are its Downloads, nothing else.
	if info, err := ex.Files(ctx, computer.Files{RunID: run.ID, Op: "list", Path: computer.DownloadsDir}); err != nil || len(info.Entries) != 0 {
		t.Fatalf("downloads: %+v %v", info, err)
	}
	if _, err := ex.Files(ctx, computer.Files{RunID: run.ID, Op: "list", Path: computer.DocumentsDir}); err == nil {
		t.Fatal("listed Documents")
	}
	ex.Stop(ctx, run.ID)
	if len(agent.sent()) != 0 {
		t.Fatalf("sent to a node: %v", agent.sent())
	}

	// A token minted for the run is spent by the server browser, once, and no node can use it.
	tok, err := computerApprovals{e.m}.Mint(ctx, "hh-1", run.NodeID, run.ID, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := e.m.spendApproval(ctx, "hh-1", "node-1", tok, "d1"); ok {
		t.Fatal("a node spent the server browser's token")
	}
	if !e.m.browserExec.Verify(ctx, "hh-1", tok, "d1") || e.m.browserExec.Verify(ctx, "hh-1", tok, "d1") {
		t.Fatal("the server browser's token isn't single use")
	}
}

// A member switches Jarvis's own browser off for their own errands only (decision 6).
func TestServerBrowserMemberSwitch(t *testing.T) {
	ce := newChatEnv(t, prompts.Qwen3_5_9B)
	ctx := context.Background()
	path := "/api/v0/mobile/household/" + voiceHH + "/server-browser"
	if got := ce.do("GET", path, nil, bearer("tok-7")).want(200).json(); got["household_on"] != false || got["use"] != true {
		t.Fatalf("default = %v", got)
	}
	ce.do("GET", "/api/v0/mobile/household/hh-other/server-browser", nil, bearer("tok-7")).detail(403, "Not a member of this household")
	ce.do("PUT", path, map[string]any{}, bearer("tok-7")).detail(400, "use: required")
	ce.do("PUT", path, map[string]any{"use": false}, bearer("tok-7")).want(200)
	if ce.m.settings.Bool(ctx, settingBrowserMine, settings.Scope{UserID: 7}) || !ce.m.settings.Bool(ctx, settingBrowserMine, settings.Scope{UserID: 8}) {
		t.Fatal("the switch isn't the caller's own")
	}
	if err := ce.m.settings.Set(ctx, settingServerBrowser, true, settings.Scope{HouseholdID: voiceHH}); err != nil {
		t.Fatal(err)
	}
	if got := ce.do("GET", path, nil, bearer("tok-7")).want(200).json(); got["household_on"] != true || got["use"] != false {
		t.Fatalf("after = %v", got)
	}
}
