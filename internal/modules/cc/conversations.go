package cc

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/servertools"
	"github.com/alexberardi/jarvis-server/internal/modules/llm/pyjson"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// ChatGPT-style conversation history (loop item 226; docs/cc/13-mobile-chat-inbox-settings.md
// "Conversations"). A conversation is the member's thread messages that share a
// conversation_id, so this reads cc_thread_messages, the one store; it is "open" (the app can
// continue it) while it is still the caller's live chat conversation in convCache.

const (
	conversationsPageMax = 100
	// toolsCheckWait bounds the report_tools round trip that looks for a changed tool list
	// (a turn waits for it only at its end, a detail read up front).
	toolsCheckWait = 3 * time.Second
)

type conversationSummary struct {
	ID            string  `json:"id"`
	NodeID        *string `json:"node_id"`
	FirstUserText string  `json:"first_user_text"`
	StartedAt     string  `json:"started_at"`
	LastAt        string  `json:"last_at"`
	Open          bool    `json:"open"`
}

// openConversation is the caller's live chat conversation with this id in this household, or nil:
// what mobile chat would continue (chatStream's warm check). peek, so listing never slides the
// idle TTL.
func (m *Module) openConversation(id, hh string, uid int64) *conversation {
	c := m.convs.peek(id)
	if c == nil || c.chatUserID != uid || c.householdID != hh {
		return nil
	}
	return c
}

// GET …/conversations?before=<cursor>&limit=<n>: the caller's conversations, newest activity first.
// next_before (the last row's newest message id) fetches the next page; null on the last page.
func (m *Module) handleListConversations(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > conversationsPageMax {
		limit = 20
	}
	sqlq := `SELECT t.conversation_id, MAX(t.id), MAX(t.node_id), MIN(t.created_at), MAX(t.created_at),
		COALESCE((SELECT f.text FROM cc_thread_messages f WHERE f.household_id = t.household_id AND f.user_id = t.user_id
			AND f.conversation_id = t.conversation_id AND f.role = 'user' ORDER BY f.id LIMIT 1), '')
		FROM cc_thread_messages t WHERE t.household_id = ? AND t.user_id = ? AND t.conversation_id IS NOT NULL
		GROUP BY t.conversation_id`
	args := []any{hh, u.ID}
	if before > 0 {
		sqlq += ` HAVING MAX(t.id) < ?`
		args = append(args, before)
	}
	sqlq += ` ORDER BY MAX(t.id) DESC LIMIT ?`
	args = append(args, limit)
	rows, err := m.deps.DB.Read.QueryContext(r.Context(), sqlq, args...)
	if err != nil {
		m.internalError(w, err)
		return
	}
	defer rows.Close()
	out := []conversationSummary{}
	var lastID int64
	for rows.Next() {
		var (
			c    conversationSummary
			node sql.NullString
		)
		if err := rows.Scan(&c.ID, &lastID, &node, &c.StartedAt, &c.LastAt, &c.FirstUserText); err != nil {
			m.internalError(w, err)
			return
		}
		if node.Valid {
			c.NodeID = &node.String
		}
		c.Open = m.openConversation(c.ID, hh, u.ID) != nil
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		m.internalError(w, err)
		return
	}
	var next any
	if len(out) == limit {
		next = lastID
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"conversations": out, "next_before": next})
}

// GET …/conversations/{conversation_id}: one of the caller's conversations, read-only, oldest
// first. 404 when the caller has no such conversation (another member's reads the same). An open
// one also says whether its node's tools changed since it started (tools_changed).
func (m *Module) handleGetConversation(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	cid := r.PathValue("conversation_id")
	// shortcut: the whole conversation in one page; a conversation ends after convIdleTTL of
	// quiet, so it stays short. Page it (before=) if clients ever see long ones.
	msgs, err := m.threadMessages(r.Context(), hh, u.ID, cid, 0, time.Time{}, -1)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if len(msgs) == 0 {
		detail(w, http.StatusNotFound, "Conversation not found")
		return
	}
	body := map[string]any{"id": cid, "messages": msgs, "open": false}
	if conv := m.openConversation(cid, hh, u.ID); conv != nil {
		body["open"] = true
		if row, err := m.nodeByID(r.Context(), conv.nodeID); err == nil && m.nodeReachable(row) {
			if tc := m.toolsChanged(r.Context(), conv, row.nodeID); tc != nil {
				body["tools_changed"] = tc
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// toolsChanged asks the conversation's node for its tools now and compares them with the ones the
// conversation was warmed with: {added: [names], removed: [names]}, or nil when they are the same
// or the node didn't answer within toolsCheckWait. The conversation keeps its tools either way
// (they are prompt bytes, fixed at warmup for the prefix cache); clients suggest a new one.
func (m *Module) toolsChanged(ctx context.Context, conv *conversation, nodeID string) *pyjson.Object {
	ctx, cancel := context.WithTimeout(ctx, toolsCheckWait)
	defer cancel()
	now, _, _, ok := m.fetchNodeTools(ctx, nodeID)
	if !ok { // shortcut: a node that now reports no tools at all reads as "no answer", not "all removed"
		return nil
	}
	return toolsDiff(conv.nodeTools, now)
}

// startToolsCheck runs toolsChanged beside a chat turn; the turn reads the channel for its done.
func (m *Module) startToolsCheck(ctx context.Context, conv *conversation, row *nodeRow) <-chan *pyjson.Object {
	if conv == nil || !m.nodeReachable(row) {
		return nil
	}
	ch := make(chan *pyjson.Object, 1)
	go func() { ch <- m.toolsChanged(ctx, conv, row.nodeID) }()
	return ch
}

// withToolsChanged adds the check's result to a done event (waiting at most toolsCheckWait from
// the turn's start, usually not at all).
func withToolsChanged(done *pyjson.Object, check <-chan *pyjson.Object) *pyjson.Object {
	if check == nil {
		return done
	}
	if tc := <-check; tc != nil {
		done.Set("tools_changed", tc)
	}
	return done
}

func clientToolNames(tools []*pyjson.Object) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		if n := toolName(t); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// toolsDiff compares tool names; nil when nothing was added or removed. Names read as display
// names ("get_calendar_events" → "Get calendar events"): a node's report carries no other label.
func toolsDiff(warmed []string, now []*pyjson.Object) *pyjson.Object {
	had := map[string]bool{}
	for _, n := range warmed {
		had[n] = true
	}
	added, removed := []any{}, []any{}
	has := map[string]bool{}
	for _, n := range clientToolNames(now) {
		has[n] = true
		if !had[n] {
			added = append(added, toolDisplayName(n))
		}
	}
	for _, n := range warmed {
		if !has[n] {
			removed = append(removed, toolDisplayName(n))
		}
	}
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}
	return servertools.Obj("added", added, "removed", removed)
}

func toolDisplayName(name string) string {
	s := strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}
