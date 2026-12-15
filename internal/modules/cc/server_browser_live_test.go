package cc

import (
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/computer"
)

// The live view lets in the errand's member and household admins, for a run in Jarvis's own
// browser only (decision 3). Watching a tab and taking it over need real Chromium
// (serverbrowser's TestLiveViewInRealChromium).
func TestServerBrowserLiveAccess(t *testing.T) {
	te := newTaskEnv(t)
	if te.m.browserExec == nil {
		t.Fatal("no executor")
	}
	store := &computer.Store{DB: te.m.deps.DB}
	uid := int64(7)
	te.workflow("wf_live", 7, "find a kettle", "running", "")
	te.workflow("wf_desk", 7, "fill in the sheet", "running", "")
	for wf, node := range map[string]string{"wf_live": computer.ServerBrowserNode, "wf_desk": te.node.id} {
		if _, err := store.Create(te.ctx, computer.Run{HouseholdID: voiceHH, UserID: &uid, NodeID: node, WorkflowID: wf,
			Goal: "g", Target: "browser"}); err != nil {
			t.Fatal(err)
		}
	}
	live := tasksPath + "/errand/wf_live/live"
	te.do("GET", live, nil, bearer("tok-8")).detail(403, "Only the errand's owner or a household admin can watch it")
	te.do("GET", "/api/v0/mobile/household/hh-other/tasks/errand/wf_live/live", nil, bearer("tok-7")).detail(403, "Not a member of this household")
	te.do("GET", tasksPath+"/errand/wf_none/live", nil, bearer("tok-7")).detail(404, "Errand not found")
	te.do("GET", tasksPath+"/errand/wf_desk/live", nil, bearer("tok-7")).detail(404, "This errand isn't running in Jarvis's browser")
	for _, tok := range []string{"tok-7", "tok-9"} { // its member, an admin: no tab open yet
		te.do("GET", live, nil, bearer(tok)).detail(409, "Jarvis's browser hasn't opened this errand's page yet")
	}
	te.do("POST", live, map[string]any{}, bearer("tok-7")).detail(400, "op: required")
	te.do("POST", live, map[string]any{"op": "text", "text": "x"}, bearer("tok-7")).detail(409, "Jarvis's browser hasn't opened this errand's page yet")
	te.do("POST", live, map[string]any{"op": "take_over"}, bearer("tok-9")).detail(409, "Jarvis's browser hasn't opened this errand's page yet")
	if got := te.do("POST", live, map[string]any{"op": "hand_back"}, bearer("tok-7")).want(200).json(); got["resumed"] != false {
		t.Fatalf("hand back = %v", got)
	}
	for _, x := range te.list("tok-7", "")["tasks"].([]any) {
		if x.(map[string]any)["live"] != nil {
			t.Fatalf("live with no tab: %v", x)
		}
	}

	// Waiting on its member to sign in: the Tasks row says so, not "approve a step".
	te.workflow("wf_sign", 7, "check my orders", "waiting", "approval")
	r, err := store.Create(te.ctx, computer.Run{HouseholdID: voiceHH, UserID: &uid, NodeID: computer.ServerBrowserNode,
		WorkflowID: "wf_sign", Goal: "g", Target: "browser", History: []computer.Entry{
			{Round: 1, Kind: "handoff_" + computer.HandOffSignIn, Ref: "shop.example.com", Intent: "the user signs in"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.State = computer.RunPaused; store.Save(te.ctx, r) != nil {
		t.Fatal("save")
	}
	for _, x := range te.list("tok-7", "")["tasks"].([]any) {
		if x := x.(map[string]any); x["id"] == "wf_sign" &&
			(x["detail"] != "Paused: shop.example.com wants you to sign in. Take it over in its live view" || x["hand_off"] != "shop.example.com wants you to sign in") {
			t.Fatalf("hand-off row: %v", x)
		}
	}
}
