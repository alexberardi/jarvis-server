package admin

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	pconfig "github.com/alexberardi/jarvis-server/internal/platform/config"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/module"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

var errNoVerifier = errors.New("admin: no user verifier")

// passRoute maps one admin path onto another listener's route, dispatched in process
// (inventory §3.2, AD1). The admin checks the route's tier first; the target module's own
// guard still runs after it (the household checks live there).
type passRoute struct {
	pattern  string // admin mux pattern, "METHOD /api/..."
	listener string // target listener
	strip    string // admin path prefix removed...
	prefix   string // ...and replaced by this one
	tier     tier   // the zero value is tierSuperuser
}

func authRoute(pattern string, t tier) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerAuth, strip: "/api", tier: t}
}

func superuserRoute(pattern string) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerAuth, strip: "/api/admin", prefix: "/superuser"}
}

func llmRoute(pattern string) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerLLM, strip: "/api/llm"}
}

// ccUserRoute is a cc route a household member uses (webapp 01 §2.2). cc checks the
// membership and that the node belongs to the household.
func ccUserRoute(pattern string) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierUser}
}

// ccStoreRoute is a cc route of the admin Store page: superuser-only here, household checks in cc.
func ccStoreRoute(pattern string) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerCC, strip: "/api/cc"}
}

// inboxRoute is a notifications inbox route (webapp 01 §2.2, Q2): the rows are the caller's own.
func inboxRoute(pattern string) passRoute {
	return passRoute{pattern: pattern, listener: pconfig.ListenerNotifications, strip: "/api/notifications", tier: tierUser}
}

// passRoutes is the pass-through allow-list (I8): exact routes, never a wildcard over a
// module's surface. Each carries its tier (docs/webapp/01 §2.2); a route without one is
// superuser.
var passRoutes = []passRoute{
	// Bootstrap: logging in, refreshing, logging out (it only revokes the refresh token it is
	// given) and first-superuser setup (which needs the setup token, AD2).
	authRoute("POST /api/auth/login", tierOpen),
	authRoute("POST /api/auth/refresh", tierOpen),
	authRoute("POST /api/auth/logout", tierOpen),
	// Redeeming a QR sign-in code (N2): the code is the credential, single use, minutes long.
	authRoute("POST /api/auth/signin-codes/redeem", tierOpen),
	authRoute("GET /api/auth/setup-status", tierOpen),
	authRoute("POST /api/auth/setup", tierOpen),
	// The caller's own account (G10). change-password is open to every user so a
	// must-change-password session can always finish (G8).
	authRoute("GET /api/auth/me", tierUser),
	authRoute("PATCH /api/auth/me", tierUser), // display name
	authRoute("POST /api/auth/change-password", tierUser),
	authRoute("POST /api/auth/signin-codes", tierUser), // a QR to sign the phone in as the caller (N2)
	// The caller's own households: auth lists only their memberships and switches only into one.
	authRoute("GET /api/households", tierUser),
	// One household's people (mobile's Household settings): auth checks membership and the
	// caller's role per route (any member lists; power users invite and revoke; admins rename,
	// change roles and remove; leaving refuses the last admin and an only household).
	authRoute("PATCH /api/households/{household_id}", tierUser),
	authRoute("GET /api/households/{household_id}/members", tierUser),
	authRoute("PATCH /api/households/{household_id}/members/{user_id}", tierUser),
	authRoute("DELETE /api/households/{household_id}/members/{user_id}", tierUser),
	authRoute("POST /api/households/{household_id}/leave", tierUser),
	authRoute("GET /api/households/{household_id}/invites", tierUser),
	authRoute("POST /api/households/{household_id}/invites", tierUser),
	authRoute("DELETE /api/households/{household_id}/invites/{invite_id}", tierUser),
	// Joining another household with an invite code (auth checks the code; the caller joins as
	// themself with the invite's role).
	authRoute("POST /api/households/join", tierUser),
	authRoute("POST /api/auth/switch-household", tierUser),

	// Today's SPA paths for the cross-household views (G7: every user and email, and resetting
	// anyone's password). auth's own superuser guard backs these up.
	superuserRoute("GET /api/admin/households"),
	superuserRoute("GET /api/admin/users"),
	superuserRoute("GET /api/admin/nodes"),
	superuserRoute("POST /api/admin/users/{user_id}/temp-password"),

	// The model manager (docs/llm/06 §5; G6: disk, GPU and the live model for everyone).
	llmRoute("GET /api/llm/v1/hardware"),
	llmRoute("POST /api/llm/v1/hardware/engines"),
	llmRoute("POST /api/llm/v1/hardware/engines/{name}/retry"),
	llmRoute("GET /api/llm/v1/models/catalog"),
	llmRoute("GET /api/llm/v1/models/hf/{repo...}"),
	llmRoute("POST /api/llm/v1/models/install"),
	llmRoute("GET /api/llm/v1/models/installs"),
	llmRoute("GET /api/llm/v1/models/installs/{id}"),
	llmRoute("POST /api/llm/v1/models/installs/{id}/cancel"),
	llmRoute("GET /api/llm/v1/models/installed"),
	llmRoute("POST /api/llm/v1/models/installed"),
	llmRoute("DELETE /api/llm/v1/models/installed/{id}"),
	llmRoute("GET /api/llm/v1/models/labels"),
	llmRoute("PUT /api/llm/v1/models/labels"),

	// Registry reads (internal URLs; no member need); writes go through the BFF.
	{pattern: "GET /api/config/services", listener: pconfig.ListenerConfig, strip: "/api/config"},
	{pattern: "GET /api/config/services/health", listener: pconfig.ListenerConfig, strip: "/api/config"},

	// Node liveness: the Nodes page and the chat node picker. cc lists a non-superuser only the
	// nodes of their own households, and checks ?household_id= membership (G9: the picker
	// passes the active household, which also scopes a superuser's list).
	// The Recordings folder and its picker (item 234): paths on the server, superusers only.
	{pattern: "GET /api/cc/api/v0/recordings-folder", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "GET /api/cc/api/v0/server-folders", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "GET /api/cc/api/v0/display/config/{scope}", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "PUT /api/cc/api/v0/display/config/{scope}", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "GET /api/cc/api/v0/display/assets", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "POST /api/cc/api/v0/display/assets", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "GET /api/cc/api/v0/display/assets/{asset_id}", listener: pconfig.ListenerCC, strip: "/api/cc"},
	{pattern: "DELETE /api/cc/api/v0/display/assets/{asset_id}", listener: pconfig.ListenerCC, strip: "/api/cc"},
	ccUserRoute("GET /api/cc/api/v0/admin/nodes"),
	ccUserRoute("GET /api/cc/api/v0/nodes/{node_id}/node-config"),
	ccUserRoute("PATCH /api/cc/api/v0/nodes/{node_id}/node-config"),
	// A node's room and name (the new speaker's "Where is it?"); cc lets any member of its household.
	ccUserRoute("PATCH /api/cc/api/v0/nodes/{node_id}"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/node-config/basic"),
	// Chat (webapp 01 §3.1): cc's mobile chat, unchanged. A node of another household is 404.
	ccUserRoute("POST /api/cc/api/v0/mobile/chat"),
	ccUserRoute("POST /api/cc/api/v0/mobile/chat/warmup"),
	ccUserRoute("GET /api/cc/api/v0/mobile/chat/capabilities"),
	ccUserRoute("GET /api/cc/api/v0/mobile/nodes/{node_id}/tools"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/actions"),
	// The add-on's Secrets page (docs/SETUP-PARITY.md item 3): what it needs from the caller, the
	// caller's sealed values, and the check. cc requires membership of the node's household.
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/packages/{package}/setup"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/packages/{package}/check"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/secrets/sealed"),
	// The inbox's cards (docs/webapp/03): a tap's callback job and its status; cc checks
	// membership of the target node's (or the named) household and of the job's.
	ccUserRoute("POST /api/cc/api/v0/callbacks"),
	ccUserRoute("GET /api/cc/api/v0/callbacks/{job_id}/status"),
	// The caller's own "don't suggest this again" rows.
	ccUserRoute("GET /api/cc/api/v0/mobile/proposal-suppressions"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/proposal-suppressions/{suppression_id}"),
	// Interactive lists (docs/webapp/03 step 3): a row's live record gate and a picked value saved
	// onto it (cc checks membership of the node's household), and the owner's "Find ID" tab
	// matches (cc: the member who paired the node only).
	// The Stored data page (mobile's Stored data): cc checks the caller is a member of the node's
	// household; the node keeps only editable fields and stamps the owner on a create.
	ccUserRoute("GET /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands"),
	ccUserRoute("GET /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/schema"),
	ccUserRoute("GET /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/records"),
	ccUserRoute("POST /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/records"),
	ccUserRoute("GET /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/records/{key}"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/records/{key}"),
	ccUserRoute("PATCH /api/cc/api/v0/mobile/command-data/nodes/{node_id}/commands/{command_name}/records/{key}"),
	ccUserRoute("GET /api/cc/api/v0/mobile/nodes/{node_id}/browser/matches"),
	// Scheduled errands: the household's one-time and recurring errands, and cancelling one
	// (mobile's Schedules screen); cc checks membership of the household.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/schedules"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/schedules/{schedule_id}/cancel"),
	// Routines (mobile's Routines tab): the household's routines, editing them and run-now (cc
	// holds run-now open until the node reports, up to 60 s); cc checks membership.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/routines"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/routines"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/routines/{routine_id}"),
	ccUserRoute("PATCH /api/cc/api/v0/households/{household_id}/routines/{routine_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/routines/{routine_id}"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/routines/{routine_id}/run-now"),
	// Memories (mobile's Memories screens): the caller's own and, for power users and admins,
	// the household's; cc resolves the caller's role in the household and who may edit what.
	ccUserRoute("GET /api/cc/api/v0/mobile/memories"),
	ccUserRoute("POST /api/cc/api/v0/mobile/memories"),
	ccUserRoute("GET /api/cc/api/v0/mobile/memories/{memory_id}"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/memories/{memory_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/memories/{memory_id}"),
	// The phonebook (mobile's Phonebook screens): businesses Jarvis may call; cc checks
	// membership of the household.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/phone-contacts"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/phone-contacts"),
	ccUserRoute("PATCH /api/cc/api/v0/mobile/household/{household_id}/phone-contacts/{contact_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/phone-contacts/{contact_id}"),
	// Recent commands (mobile's Recent Commands): the caller's own transcripts, what was said,
	// what ran and the reply; cc selects by the caller's user id.
	ccUserRoute("GET /api/cc/api/v0/transcripts/recent"),
	// The household's primary node for the picker's default (§3.3).
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/smart-home/config"),
	// Simple setup 5a: ticking Home Assistant sets the device manager; cc lets only household admins.
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/smart-home/config"),
	// What jarvisd hears on its Wi-Fi for "Add to your home" (N12); cc checks membership.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/lan-devices"),
	// Setting up a Jarvis speaker found there (Speaker 1-2); cc checks membership and only talks
	// to a setup speaker its own browse heard.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/lan-devices/speaker"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/lan-devices/speaker/provision"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/lan-devices/speaker/status"),
	// Devices: member operations, with household/node checks in CC.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/rooms"),
	// Rooms (mobile's Rooms, the Devices page): cc lets any member of the household change them.
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/rooms"),
	ccUserRoute("PATCH /api/cc/api/v0/households/{household_id}/rooms/{room_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/rooms/{room_id}"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/devices"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/devices/import"),
	ccUserRoute("PATCH /api/cc/api/v0/households/{household_id}/devices/{device_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/devices/{device_id}"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/devices/{device_id}/state"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/devices/{device_id}/control"),
	// Camera live view (docs/cc/camera-webrtc.md D2, D8): WHEP offer/answer, renegotiation (hold to talk) and teardown; cc checks
	// the household and, for a session, that it is one of the caller's households.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/cameras"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/cameras/{device_id}/webrtc"),
	ccUserRoute("DELETE /api/cc/api/v0/cameras/webrtc/{session_id}"),
	ccUserRoute("PUT /api/cc/api/v0/cameras/webrtc/{session_id}"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/cameras/ice-servers"),
	// Porch feed (docs/cc/porch-feed.md): a camera's on/off and areas; cc checks member (GET) and household admin (PUT).
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/cameras/{device_id}/porch"),
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/cameras/{device_id}/porch"),
	// Facial recognition: cc checks the household role per route (docs/cc/faces.md).
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/faces"),
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/faces"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/faces/strangers"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/faces/strangers/{group}"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/faces/strangers/{group}"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/faces/strangers/{group}/guest"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/faces/strangers/{group}/claim"),
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/faces/pictures/{face_id}"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/faces/pictures/{face_id}/split"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/faces/guests"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/faces/guests/{guest_id}"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/faces/me"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/faces/me"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/faces/me/added/{group}"),
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/faces/me"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/faces/me/learned"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/device-scan/request"),
	ccUserRoute("GET /api/cc/api/v0/nodes/{node_id}/device-scan/{request_id}"),
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/device-list/request"),
	ccUserRoute("GET /api/cc/api/v0/nodes/{node_id}/device-list/{request_id}"),
	// The household's prompt (Models page editor): cc requires the household admin role.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/prompt"),
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/prompt"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/prompt/reset"),
	ccUserRoute("PUT /api/cc/api/v0/households/{household_id}/prompt/base"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/prompt/import"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/prompt/preview"),
	// A node's trained adapter and its training jobs (SPEC-tuned-models.md §5 B): cc requires the
	// household admin role and the node in that household.
	ccUserRoute("GET /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter"),
	ccUserRoute("DELETE /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter/estimate"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter/jobs"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter/jobs/{job_id}/cancel"),
	ccUserRoute("POST /api/cc/api/v0/households/{household_id}/nodes/{node_id}/adapter/jobs/{job_id}/activate"),
	// Household settings (Account page): cc lets any member read, only a household admin write.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/settings"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/settings/{key...}"),
	// House rules (N15): cc lets any member read, only a household admin add or remove.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/house-rules"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/house-rules"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/house-rules/{id}"),
	// The Household page's voice and time zone (mobile's Household settings): the persona
	// starters and the zone in effect with where it came from; any member reads.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/persona/presets"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/timezone"),
	// Call details (mobile's Call details): the caller's own; cc keys them by the user.
	ccUserRoute("GET /api/cc/api/v0/mobile/call-context"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/call-context"),
	// Signal automations (mobile's Automations): cc lets any member read, only a household admin write.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/signal-automations"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/signal-automations/{kind}"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/checkin"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/checkin"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/checkin/run"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/checkin/digest"),
	// The Autonomy page (PLAN.md P3): members read; cc lets only a household admin change rules.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/autonomy"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/autonomy/rules"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/autonomy/rules/{rule_id}"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/autonomy/activity"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/boards"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/boards"),
	// The board builder (BOARDS.md Q20): check a board as JSON, and a board as JSON with names.
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/boards/check"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/boards/draft"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/boards/{board_id}/document"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/boards/{board_id}/tile-data"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/boards/{board_id}"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/boards/{board_id}"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/board-selection"),
	// The Tasks list (ALWAYS-ON.md G3): cc lists the caller's own, the household's for an admin,
	// and lets only a task's owner or an admin stop it.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/tasks"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/tasks/{kind}/{task_id}/stop"),
	// The member's own thread (ALWAYS-ON.md G3): cc serves only the caller's.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/thread"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/thread"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/thread/retention"),
	// The chat page's History (loop item 227): the caller's own conversations, from the thread.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/conversations"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/conversations/{conversation_id}"),
	// Jarvis's own browser (ALWAYS-ON.md G5): cc reads and sets only the caller's own switch.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/server-browser"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/server-browser"),
	// MCP connectors (ALWAYS-ON.md G7): each member's own.
	// An MCP connector's OAuth sign-in comes back here (its state is the capability).
	{pattern: "GET /api/cc/api/v0/connectors/oauth/callback", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/connectors"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/connectors"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/connectors/{id}"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/connectors/{id}/refresh"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/connectors/{id}/tools"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/connectors/{id}/sign-in"),
	// Accounts (SIMPLE-SETUP.md N1): each member's own Google, Microsoft and Spotify sign-ins, shared by
	// add-ons. The provider sends the browser back to the open callback (its state is the capability).
	{pattern: "GET /api/cc/api/v0/accounts/oauth/callback", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/accounts"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/setup-checklist"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/accounts/{provider}/sign-in"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/accounts/{provider}"),
	// The home's Spotify account (N11): cc takes it from a household admin only. Named, as in cc:
	// {provider}/home would clash with pending/{confirm}.
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/accounts/spotify/home"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/accounts/spotify/home"),
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/accounts/pending/{confirm}"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/accounts/pending/{confirm}/confirm"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/accounts/pending/{confirm}"),
	// Connect your inbox (SIMPLE-SETUP.md N9): an address's mail servers; nothing is stored.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/mail-settings"),
	// Jarvis as an MCP server (SKILLS-AND-MCP-SERVER.md M1–M5): each member's own access tokens;
	// the endpoint authenticates its own token (open here), and a document link's id is its
	// capability.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/mcp-tokens"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/mcp-tokens"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/mcp-tokens/{id}"),
	{pattern: "POST /api/cc/api/v0/mcp", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	{pattern: "GET /api/cc/api/v0/mcp", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	{pattern: "DELETE /api/cc/api/v0/mcp", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	{pattern: "GET /api/cc/api/v0/mcp/files/{id}", listener: pconfig.ListenerCC, strip: "/api/cc", tier: tierOpen},
	// Skills (SKILLS-AND-MCP-SERVER.md S2, S5): each member's own and the household's shared.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/skills"),
	ccUserRoute("PUT /api/cc/api/v0/mobile/household/{household_id}/skills/{id}"),
	ccUserRoute("DELETE /api/cc/api/v0/mobile/household/{household_id}/skills/{id}"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/skills/{id}/revise"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/skills/{id}/try"),
	// Its live view: cc lets in the errand's member and household admins only.
	ccUserRoute("GET /api/cc/api/v0/mobile/household/{household_id}/tasks/errand/{task_id}/live"),
	ccUserRoute("POST /api/cc/api/v0/mobile/household/{household_id}/tasks/errand/{task_id}/live"),
	// Now playing (mobile's Now playing): cc checks membership of the household, or of the
	// node's household for a cover or a control.
	ccUserRoute("GET /api/cc/api/v0/mobile/playback"),
	ccUserRoute("GET /api/cc/api/v0/mobile/playback/cover"),
	ccUserRoute("POST /api/cc/api/v0/mobile/playback/control"),
	// Device-code pairing approval (install plan 1.1; webapp 01 §2.2 Add-ons row): cc counts what
	// waits (never listing codes) plus the caller's own households, and approves a typed code
	// only into one of those.
	ccUserRoute("GET /api/cc/api/v0/nodes/pairings"),
	ccUserRoute("POST /api/cc/api/v0/nodes/pairings/approve"),
	ccUserRoute("POST /api/cc/api/v0/nodes/pairings/deny"),
	// Add-ons: sign a device out (decision 2026-10-14). cc lets only the member who paired it,
	// or an admin of its household, do it; a desktop agent gets no factory reset.
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/sign-out"),
	// A speaker's page (simple setup 5b): play N5's test sound. cc checks the caller is a member
	// of the node's household.
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/test-sound"),
	// Help me fix it (N8): send an offline device's report to its household's admins. cc lets any
	// member of the node's household, once an hour per device.
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/problem-report"),
	// A node's page: reset its encryption key (decision 2026-12-06-k2-reset). cc lets only an
	// admin of its household (a superuser for a node with none) do it, with the node's name typed.
	ccUserRoute("POST /api/cc/api/v0/nodes/{node_id}/k2/reset"),
	// Add-ons and chat: which of the caller's own agents runs on the computer asking (install
	// plan §3.2 Q2 (a)). A hint that grants nothing; cc matches the TCP peer address, which pass
	// keeps (G11), never a forwarded header.
	{pattern: "GET /api/addons/this-device", listener: pconfig.ListenerCC, strip: "/api/addons", prefix: "/api/v0/nodes", tier: tierUser},
	// Taught workflows and recordings (Workflows and Recordings pages, plan P3 piece 26): cc shows a
	// workflow to its owner, and to the household when shared; only the owner or a household
	// admin changes it. A recording is its owner's alone.
	ccUserRoute("GET /api/cc/api/v0/workflows"),
	ccUserRoute("GET /api/cc/api/v0/workflows/{id}"),
	ccUserRoute("PUT /api/cc/api/v0/workflows/{id}"),
	ccUserRoute("DELETE /api/cc/api/v0/workflows/{id}"),
	ccUserRoute("POST /api/cc/api/v0/workflows/{id}/run"),
	ccUserRoute("POST /api/cc/api/v0/workflows/{id}/relearn"),
	ccUserRoute("GET /api/cc/api/v0/workflows/{id}/last-run"),
	ccUserRoute("POST /api/cc/api/v0/workflows/{id}/revise"),
	ccUserRoute("GET /api/cc/api/v0/recordings"),
	ccUserRoute("GET /api/cc/api/v0/recordings/{id}"),
	ccUserRoute("DELETE /api/cc/api/v0/recordings/{id}"),
	ccUserRoute("GET /api/cc/api/v0/recordings/{id}/keyframes/{seq}"),
	ccUserRoute("GET /api/cc/api/v0/recordings/{id}/keyframes/{seq}/crop"),
	// The admin Store page (decision 2026-10-30-admin-store-page): superuser in the gateway, and
	// cc still requires membership of the node's or the Pantry's household (a computer: its
	// owner or a household admin), so a superuser installs only in their own households.
	ccStoreRoute("GET /api/cc/api/v0/households/{household_id}/pantry/commands"),
	ccStoreRoute("GET /api/cc/api/v0/households/{household_id}/pantry/commands/{command_name}"),
	ccStoreRoute("POST /api/cc/api/v0/nodes/{node_id}/package-install"),
	ccStoreRoute("GET /api/cc/api/v0/nodes/{node_id}/package-install/{request_id}"),
	ccStoreRoute("POST /api/cc/api/v0/nodes/{node_id}/package-uninstall"),
	ccStoreRoute("GET /api/cc/api/v0/nodes/{node_id}/package-uninstall/{request_id}"),
	// The Nodes page's Forge test (decision 2026-11-09-web-forge-test): the same tier and the
	// same cc checks, plus the household's Pantry switch, as mobile's test install.
	ccStoreRoute("POST /api/cc/api/v0/nodes/{node_id}/test-install"),
	ccStoreRoute("GET /api/cc/api/v0/nodes/{node_id}/test-install/{request_id}"),
	ccStoreRoute("POST /api/cc/api/v0/nodes/{node_id}/test-install/{request_id}/feedback"),
	ccStoreRoute("POST /api/cc/api/v0/nodes/{node_id}/test-install/{request_id}/run-agents"),

	// Inbox (webapp 01 P5): the caller's own rows. Creating and updating items is app-to-app
	// only and not exposed.
	inboxRoute("GET /api/notifications/api/v0/inbox"),
	inboxRoute("GET /api/notifications/api/v0/inbox/unread-count"),
	inboxRoute("POST /api/notifications/api/v0/inbox/bulk/read"),
	inboxRoute("POST /api/notifications/api/v0/inbox/bulk/delete"),
	inboxRoute("GET /api/notifications/api/v0/inbox/{item_id}"),
	inboxRoute("GET /api/notifications/api/v0/inbox/{item_id}/attachments/{attachment_id}"),
	inboxRoute("PATCH /api/notifications/api/v0/inbox/{item_id}/read"),
	inboxRoute("DELETE /api/notifications/api/v0/inbox/{item_id}"),
}

// forwardedCredentials are headers a pass route never forwards to the target module. The
// gateway authorises the bearer token; the module behind must see that same principal, not a
// node key, app credentials or an admin key riding along (cc's provisioning routes would
// otherwise prefer an X-API-Key over the JWT the tier checked).
var forwardedCredentials = []string{"X-API-Key", "X-Jarvis-App-Id", "X-Jarvis-App-Key", "X-Jarvis-Admin-Token"}

// mountGateway registers the BFF and pass-through routes, each behind its tier, and the
// superuser-gated /api 404 behind them.
func (m *Module) mountGateway(mux *http.ServeMux, deps module.Deps) {
	verify := m.Verify
	if verify == nil {
		// Not wired (tests of the static side): no token verifies.
		verify = func(context.Context, string) (authn.User, error) { return authn.User{}, errNoVerifier }
	}
	m.verify = verify
	m.gate = settings.SuperuserGuard(verify)
	m.mountBFF(mux, deps)
	for _, rt := range passRoutes {
		m.handle(mux, rt.pattern, rt.tier, pass(deps, rt))
	}
	// Anything else under /api is superuser-gated first, so an anonymous caller or a member
	// can't probe the surface, then a JSON 404: /api must never fall through to the SPA (I6).
	notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotFound, "Not Found")
	})
	m.handle(mux, "/api", tierSuperuser, notFound)
	m.handle(mux, "/api/", tierSuperuser, notFound)
}

// pass dispatches to the target listener's mux with the path rewritten. The lookup happens
// per request: the target may register after the admin module.
func pass(deps module.Deps, rt passRoute) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var h http.Handler
		if deps.Handler != nil {
			h = deps.Handler(rt.listener)
		}
		if h == nil {
			httpx.Error(w, http.StatusServiceUnavailable, "The "+rt.listener+" module is not running")
			return
		}
		// The clone keeps r.RemoteAddr, the TCP peer. G11: "this computer" detection
		// (GET /api/addons/this-device) must use that, never X-Forwarded-For, except from a
		// loopback peer (the tunnel); TestPassKeepsThePeerAddress pins it.
		r2 := r.Clone(r.Context())
		if rt.tier != tierOpen {
			for _, h := range forwardedCredentials {
				r2.Header.Del(h)
			}
		}
		r2.Header.Set(httpx.GatewayPrefixHeader, rt.strip)
		r2.URL.Path = rt.prefix + strings.TrimPrefix(r.URL.Path, rt.strip)
		if r.URL.RawPath != "" {
			r2.URL.RawPath = rt.prefix + strings.TrimPrefix(r.URL.RawPath, rt.strip)
		}
		r2.RequestURI = r2.URL.RequestURI()
		h.ServeHTTP(w, r2)
	})
}

// emptyJSONBody treats a body-less POST/PUT/PATCH sent as application/json as `{}` (I9):
// the SPA sends arg-less POSTs that way, and FastAPI-style handlers would 422 "Field required".
func emptyJSONBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
		default:
			next.ServeHTTP(w, r)
			return
		}
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			next.ServeHTTP(w, r)
			return
		}
		empty := r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0
		if !empty && r.ContentLength < 0 {
			// Unknown length (chunked): peek one byte, keeping it for the handler.
			br := bufio.NewReader(r.Body)
			if _, err := br.Peek(1); err == io.EOF {
				empty = true
			} else {
				r.Body = readCloser{br, r.Body}
			}
		}
		if empty {
			r.Body = io.NopCloser(strings.NewReader("{}"))
			r.ContentLength = 2
		}
		next.ServeHTTP(w, r)
	})
}

type readCloser struct {
	io.Reader
	io.Closer
}
