package cc

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // decoders for tool images
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/alexberardi/jarvis-server/internal/agent/dictate"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/connectors"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/parse"
	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// Jarvis as an MCP server (docs/autonomy/SKILLS-AND-MCP-SERVER.md M1–M5), slice 1: a
// streamable-HTTP endpoint authenticated by a member's personal access token (mcp_tokens.go).
// Its tools are the member's chat toolset, assembled by the same warmup a chat runs (M2): the
// server tools, the chat node's own tools, and the member's connectors. A call runs like a live
// chat turn's (M4): no confirmation and no policy check; only a tool's own confirmation (a
// desktop agent parking a submit, confirm_gate.go) still applies. Images come back inline,
// downscaled; documents as a link valid 15 minutes (M5). No MCP resources in v1.
//
// The server is stateless (no Mcp-Session-Id) and answers with JSON, not SSE, so it works through
// any proxy and the web app's gateway. The OAuth slice adds a second way to authenticate in
// mcpAuthenticate's place; everything after it takes only an mcpToken (member + household).

const (
	mcpPath = "/api/v0/mcp"
	// mcpSessionTTL is how long a token's assembled toolset is reused before it is built again
	// (a new connector or node tool shows up within it).
	mcpSessionTTL = time.Minute
	// mcpImageMax is the longest side of an image in a tool result (M5).
	mcpImageMax = 1280
	// mcpFileTTL is how long a document's download link works (M5).
	mcpFileTTL = 15 * time.Minute
	// mcpFileMax and mcpFilesMax cap one held document and all of them (memory only).
	mcpFileMax  = 20 << 20
	mcpFilesMax = 100 << 20
	// mcpFilesKey is a node tool output's documents: [{"name", "data" (base64)}], lifted out
	// like image_attachments (tool_images.go) and handed to the client as links.
	mcpFilesKey = "file_attachments"
)

// mcpHidden are chat tools an MCP client is not offered: its own model asks its own user
// (request_validation), and a desktop agent's parked submit waits for its user's answer in
// Jarvis, never for the client's model (desktop_confirm, confirm_gate.go).
var mcpHidden = map[string]bool{"request_validation": true, dictate.ToolConfirm: true}

// mcpSession is a token's assembled toolset.
type mcpSession struct {
	tok   mcpToken
	conv  *conversation
	built time.Time
}

func (m *Module) registerMCPServer(mux *http.ServeMux) {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		s, _ := r.Context().Value(mcpSessionKey{}).(*mcpSession)
		if s == nil {
			return nil
		}
		return m.mcpServer(s, m.callerBase(r.Context(), r))
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// Every request carries a bearer token a rebinding page can't have; and the household's
		// public route arrives on loopback with an outside Host.
		DisableLocalhostProtection: true})
	mux.Handle(mcpPath, m.mcpAuth(h))
	mux.HandleFunc("GET "+mcpPath+"/files/{id}", m.handleMCPFile) // the id is the capability
	m.registerMCPTokenRoutes(mux)
}

type mcpSessionKey struct{}

// mcpAuth authenticates the token and puts the member's session on the request.
func (m *Module) mcpAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The limiter is consulted only after a failure: behind the public route every caller
		// shares the loopback peer, and outsiders' bad tokens must not lock members out.
		tok, err := m.mcpAuthenticate(r.Context(), authn.BearerToken(r))
		if errors.Is(err, errMCPAuth) {
			from, now := peerAddr(r), m.now()
			if m.mcpFails.blocked(from, now) {
				w.Header().Set("Retry-After", strconv.Itoa(int(mcpAuthFailWindow.Seconds())))
				detail(w, http.StatusTooManyRequests, "Too many failed sign-ins from this address. Try again later.")
				return
			}
			m.mcpFails.fail(from, now)
			m.deps.Log.Info("cc: mcp request refused", "from", from)
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			detail(w, http.StatusUnauthorized, "Invalid, expired or revoked token")
			return
		}
		if err != nil {
			m.internalError(w, err)
			return
		}
		s, err := m.mcpSessionFor(r.Context(), tok)
		if err != nil {
			m.internalError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpSessionKey{}, s)))
	})
}

func (m *Module) mcpSessionFor(ctx context.Context, tok mcpToken) (*mcpSession, error) {
	if v, ok := m.mcpSessions.Load(tok.ID); ok {
		if s := v.(*mcpSession); m.now().Sub(s.built) < mcpSessionTTL {
			s2 := *s
			s2.tok = tok
			return &s2, nil
		}
	}
	conv, err := m.mcpConversation(ctx, tok.HouseholdID, tok.UserID, "mcp-"+tok.ID)
	if err != nil {
		return nil, err
	}
	now := m.now()
	m.mcpSessions.Range(func(k, v any) bool { // sweep: revoked or idle tokens' toolsets
		if now.Sub(v.(*mcpSession).built) >= mcpSessionTTL {
			m.mcpSessions.Delete(k)
		}
		return true
	})
	s := &mcpSession{tok: tok, conv: conv, built: now}
	m.mcpSessions.Store(tok.ID, s)
	return s, nil
}

// mcpConversation is the member's chat toolset (chatWarmup's, M2) with the chat node chosen as
// the web app does without a computer of its own (mcpNode). It is never cached as a
// conversation, primed or prompted.
func (m *Module) mcpConversation(ctx context.Context, hh string, uid int64, cid string) (*conversation, error) {
	row := m.mcpNode(ctx, hh, uid)
	n := &nodeCtx{HouseholdID: hh, HouseholdMemberIDs: []int64{uid}, row: row}
	var clientTools, commands []*pyjson.Object
	var agents *pyjson.Object
	if row != nil {
		n.ID = row.nodeID
		if ct, ac, ag, ok := m.fetchNodeTools(ctx, row.nodeID); ok {
			clientTools, commands, agents = ct, ac, ag
		}
	}
	if agents == nil || agents.Len() == 0 {
		agents = m.chatDeviceAgents(ctx, hh)
	}
	nc := servertools.Obj("timezone", m.nodeTimezone(ctx, hh))
	if agents != nil {
		nc.Set("agents", agents)
	}
	return m.warmup(ctx, n, startRequest{ConversationID: cid, NodeContext: nc, Commands: commands,
		ClientTools: clientTools, chatUserID: uid, mcp: true})
}

// mcpNode is chat's default node with no computer of its own (member web app decision
// 2026-10-13): the household's primary node when online, else the first online one; a desktop
// agent only for its owner or an admin. nil: none, and the server tools alone are offered.
func (m *Module) mcpNode(ctx context.Context, hh string, uid int64) *nodeRow {
	nodes, err := m.householdNodes(ctx, hh)
	if err != nil {
		m.deps.Log.Warn("cc: mcp nodes not read", "err", err)
		return nil
	}
	primary := m.settings.String(ctx, settingPrimaryNode, settings.Scope{HouseholdID: hh})
	var first *nodeRow
	for _, n := range nodes {
		if !m.nodeReachable(n) || m.canUseDesktop(ctx, authn.User{ID: uid}, n, "not yours") != nil {
			continue
		}
		if n.nodeID == primary {
			return n
		}
		if first == nil {
			first = n
		}
	}
	return first
}

// mcpServer offers the session's tools.
func (m *Module) mcpServer(s *mcpSession, base string) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: connectors.SelfServerName, Title: "Jarvis Automation", Version: "1"}, nil)
	for _, t := range s.conv.tools {
		name := toolName(t)
		if name == "" || mcpHidden[name] {
			continue
		}
		fn := objGet(t, "function")
		desc, _ := objGet(fn, "description").(string)
		schema := json.RawMessage(`{"type": "object", "properties": {}}`)
		if p, ok := objGet(fn, "parameters").(*pyjson.Object); ok && objGet(p, "type") == "object" {
			schema = json.RawMessage(pyjson.Dumps(p, false))
		}
		if err := addMCPTool(srv, &mcp.Tool{Name: name, Description: desc, InputSchema: schema},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return m.mcpCall(ctx, s, base, name, req.Params.Arguments), nil
			}); err != nil {
			m.deps.Log.Warn("cc: mcp tool not offered", "tool", name, "err", err)
		}
	}
	return srv
}

// addMCPTool is srv.AddTool, which panics on a schema it can't use.
func addMCPTool(srv *mcp.Server, t *mcp.Tool, h mcp.ToolHandler) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%v", p)
		}
	}()
	srv.AddTool(t, h)
	return nil
}

// mcpCall runs one tool as a live chat turn would: a server tool (connectors included) in
// process, anything else on the chat node.
func (m *Module) mcpCall(ctx context.Context, s *mcpSession, base, name string, args json.RawMessage) *mcp.CallToolResult {
	conv := s.conv
	id := uuid4()
	m.deps.Log.Info("cc: mcp tool call", "token_id", s.tok.ID, "user_id", s.tok.UserID, "household_id", s.tok.HouseholdID, "tool", name)
	raw := strings.TrimSpace(string(args))
	if raw == "" || raw == "null" {
		raw = "{}"
	}
	var out any
	var imgs []chatImage
	if !m.mcpMayUseNode(ctx, s) {
		// Re-checked per call (server tools act on the node too): the cached toolset may predate a demotion.
		out = servertools.Obj("success", false, "error", "you can no longer use this computer", "error_code", "forbidden")
	} else if msg := m.houseRuleBlock(ctx, s.tok.HouseholdID, s.tok.UserID, name, argsObject(raw)); msg != "" {
		out = servertools.Obj("success", false, "error", msg) // N15: the token's member is held to their house rules
	} else if conv.serverNames[name] {
		out = m.tools.Execute(ctx, servertools.Call{ID: id, Name: name, Args: argsObject(raw)}, m.toolTurn(conv, ""))
	} else if row, err := m.nodeByID(ctx, conv.nodeID); err != nil || !m.nodeReachable(row) {
		out = servertools.Obj("success", false, "error", "the node is offline", "offline", true, "error_code", "offline")
	} else {
		c := parse.ToolCall{ID: id, Type: "function", Function: parse.FunctionCall{Name: name, Arguments: raw}}
		out, imgs = m.chatToolCall(ctx, conv.nodeID, id, c, nil, s.tok.UserID, "")
	}
	if o, ok := out.(*pyjson.Object); ok {
		out = m.mcpLiftFiles(o, base)
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: pyjson.Dumps(out, false)}}}
	for _, im := range imgs {
		if mt, data, ok := mcpImage(im); ok {
			res.Content = append(res.Content, &mcp.ImageContent{MIMEType: mt, Data: data})
		}
	}
	return res
}

// mcpMayUseNode: the member may still use the session's node (a desktop agent: its owner or an
// admin). No node, or one gone, is left to the call's own offline answer; any other lookup
// error refuses (fail closed).
func (m *Module) mcpMayUseNode(ctx context.Context, s *mcpSession) bool {
	if s.conv.nodeID == "" {
		return true
	}
	row, err := m.nodeByID(ctx, s.conv.nodeID)
	if err != nil {
		return errors.Is(err, sql.ErrNoRows)
	}
	return m.canUseDesktop(ctx, authn.User{ID: s.tok.UserID}, row, "not yours") == nil
}

// mcpImage decodes a tool image and fits it within mcpImageMax (M5); one already small enough
// keeps its bytes.
func mcpImage(im chatImage) (string, []byte, bool) {
	_, b64, ok := strings.Cut(im.dataURL, ";base64,")
	if !ok {
		return "", nil, false
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", nil, false
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return im.mime, data, true // not ours to judge; the client shows what it can
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= mcpImageMax && h <= mcpImageMax {
		return im.mime, data, true
	}
	if w >= h {
		w, h = mcpImageMax, max(1, h*mcpImageMax/w)
	} else {
		w, h = max(1, w*mcpImageMax/h), mcpImageMax
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return "", nil, false
	}
	return "image/jpeg", buf.Bytes(), true
}

// --- documents as links (M5) ---

type mcpFile struct {
	name, mime string
	data       []byte
	expires    time.Time
}

// mcpFiles holds documents until their links expire.
// shortcut: memory only, so a restart drops the links (they last 15 minutes anyway); move to
// blobs if documents get big or many.
type mcpFiles struct {
	mu    sync.Mutex
	byID  map[string]mcpFile
	total int
}

func (f *mcpFiles) put(file mcpFile, now time.Time) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, x := range f.byID {
		if !now.Before(x.expires) {
			f.total -= len(x.data)
			delete(f.byID, id)
		}
	}
	if len(file.data) > mcpFileMax || f.total+len(file.data) > mcpFilesMax {
		return "", false
	}
	if f.byID == nil {
		f.byID = map[string]mcpFile{}
	}
	id := randHex(32)
	f.byID[id] = file
	f.total += len(file.data)
	return id, true
}

func (f *mcpFiles) get(id string, now time.Time) (mcpFile, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x, ok := f.byID[id]
	return x, ok && now.Before(x.expires)
}

// mcpLiftFiles replaces each document in a tool output with its name and a download link.
func (m *Module) mcpLiftFiles(o *pyjson.Object, base string) *pyjson.Object {
	raw, ok := o.Get(mcpFilesKey)
	if !ok {
		return o
	}
	list, _ := raw.([]any)
	out := make([]any, 0, len(list))
	for _, e := range list {
		name, _ := objGet(e, "name").(string)
		b64, _ := objGet(e, "data").(string)
		ft, typeOK := notifications.FileTypeOf(name)
		data, err := base64.StdEncoding.DecodeString(b64)
		if !typeOK || err != nil || len(data) == 0 {
			out = append(out, servertools.Obj("name", name, "error", "not a document Jarvis can link"))
			continue
		}
		exp := m.now().Add(mcpFileTTL)
		id, ok := m.mcpFiles.put(mcpFile{name: name, mime: ft.Mime, data: data, expires: exp}, m.now())
		if !ok {
			out = append(out, servertools.Obj("name", name, "error", "too large to link"))
			continue
		}
		out = append(out, servertools.Obj("name", name, "download_url", base+mcpPath+"/files/"+id,
			"expires_at", exp.UTC().Format(time.RFC3339)))
	}
	clean := pyjson.NewObject()
	for _, k := range o.Keys() {
		v, _ := o.Get(k)
		if k == mcpFilesKey {
			v = out
		}
		clean.Set(k, v)
	}
	return clean
}

// GET /api/v0/mcp/files/{id}: a linked document, while its link lasts.
func (m *Module) handleMCPFile(w http.ResponseWriter, r *http.Request) {
	f, ok := m.mcpFiles.get(r.PathValue("id"), m.now())
	if !ok {
		detail(w, http.StatusNotFound, "This link has expired or doesn't exist.")
		return
	}
	w.Header().Set("Content-Type", f.mime)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(f.data)
}

// callerBase is the address this request reached jarvisd on, through the web app's gateway
// too, or oauth.external_url.
func (m *Module) callerBase(ctx context.Context, r *http.Request) string {
	base := m.externalBase(ctx, r)
	if m.settings.String(ctx, settingOAuthExternalURL, settings.Scope{}) == "" {
		base += r.Header.Get(httpx.GatewayPrefixHeader)
	}
	return base
}
