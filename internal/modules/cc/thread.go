package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/queue"
	"github.com/alexberardi/jarvis-server/internal/platform/scheduler"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// One thread per member (docs/autonomy/ALWAYS-ON.md G3; decisions/2026-12-13-one-thread.md):
// the member's chat turns (web, phone, their channel DM), their voice turns when a node
// recognised them, and Jarvis's inbox items addressed to them, in one stored order. Only the
// member reads it. A chat turn starts with the recent part of it in the model's context.

const (
	threadSourceChat    = "chat"
	threadSourceChannel = "channel"
	threadSourceVoice   = "voice"
	threadSourceInbox   = "inbox"

	settingThreadRetention = "thread.retention_days" // per member (settings.Scope{UserID})
	defaultThreadRetention = 90
	maxThreadRetention     = 3650

	threadContextMessages = 10            // at most this many recent messages reach the model…
	threadContextWindow   = 2 * time.Hour // …and none older than this
	threadMaxText         = 8000          // a stored message is cut to this many runes
	threadPageMax         = 200

	threadSweepJob  = "cc.thread_sweep"
	threadSweepCron = "29 4 * * *" // daily, UTC
)

type threadMessage struct {
	ID          int64   `json:"id"`
	Role        string  `json:"role"`
	Source      string  `json:"source"`
	Text        string  `json:"text"`
	InboxItemID *string `json:"inbox_item_id"`
	Category    string  `json:"category"`
	CreatedAt   string  `json:"created_at"`
}

func threadRetentionDefinition() settings.Definition {
	return settings.Definition{Key: settingThreadRetention, Category: "chat", Screen: settings.ScreenHome, Type: settings.Int,
		Default: defaultThreadRetention,
		Description: "Days a member's Jarvis thread (their chat, recognised voice turns and Jarvis's messages to " +
			"them) is kept; older messages are deleted daily. Set per member.",
		Validate: func(v any) error {
			n, ok := v.(int64)
			if f, isF := v.(float64); isF {
				n, ok = int64(f), f == float64(int64(f))
			}
			if !ok || n < 1 || n > maxThreadRetention {
				return fmt.Errorf("between 1 and %d days", maxThreadRetention)
			}
			return nil
		}}
}

// appendThread stores one message in a member's thread. Failures are logged, never surfaced: the
// thread is a record of the turn, not part of it.
// cid and node are the conversation and node the message belongs to ("" for none: an inbox card,
// a channel card answer), which GET …/conversations groups by.
func (m *Module) appendThread(ctx context.Context, hh string, uid int64, role, source, text string, inboxItemID, category, cid, node string) {
	text = strings.TrimSpace(text)
	if hh == "" || uid <= 0 || text == "" || m.deps.DB == nil {
		return
	}
	if r := []rune(text); len(r) > threadMaxText {
		text = string(r[:threadMaxText]) + "…"
	}
	var item any
	if inboxItemID != "" {
		item = inboxItemID
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := m.deps.DB.Write.ExecContext(wctx, `INSERT INTO cc_thread_messages
		(household_id, user_id, role, source, text, inbox_item_id, category, conversation_id, node_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hh, uid, role, source, text, item, category, sql.NullString{String: cid, Valid: cid != ""}, sql.NullString{String: node, Valid: node != ""}, dbTime(m.now())); err != nil {
		m.deps.Log.Warn("cc: thread write failed (non-fatal)", "household", hh, "source", source, "err", err)
	}
}

// appendThreadTurn stores a finished exchange: what the member said and Jarvis's answer.
func (m *Module) appendThreadTurn(ctx context.Context, hh string, uid int64, source, cid, node, said, answer string) {
	m.appendThread(ctx, hh, uid, "user", source, said, "", "", cid, node)
	m.appendThread(ctx, hh, uid, "assistant", source, answer, "", "", cid, node)
}

// threadInboxText is how a card reads in the thread: its title, then its summary.
func threadInboxText(title, summary string) string {
	title, summary = strings.TrimSpace(title), strings.TrimSpace(summary)
	switch {
	case summary == "" || summary == title:
		return title
	case title == "":
		return summary
	}
	return title + "\n" + summary
}

// threadMessages returns a member's messages, oldest first: the newest limit (-1: all) before id
// before (0: the newest), with since set only those created after it, and with cid set only that
// conversation's.
func (m *Module) threadMessages(ctx context.Context, hh string, uid int64, cid string, before int64, since time.Time, limit int) ([]threadMessage, error) {
	q := `SELECT id, role, source, text, inbox_item_id, category, created_at FROM cc_thread_messages
		WHERE household_id = ? AND user_id = ?`
	args := []any{hh, uid}
	if cid != "" {
		q += ` AND conversation_id = ?`
		args = append(args, cid)
	}
	if before > 0 {
		q += ` AND id < ?`
		args = append(args, before)
	}
	if !since.IsZero() {
		q += ` AND created_at > ?`
		args = append(args, dbTime(since))
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := m.deps.DB.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []threadMessage
	for rows.Next() {
		var (
			t    threadMessage
			item sql.NullString
		)
		if err := rows.Scan(&t.ID, &t.Role, &t.Source, &t.Text, &item, &t.Category, &t.CreatedAt); err != nil {
			return nil, err
		}
		if item.Valid {
			t.InboxItemID = &item.String
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// threadContext is the recent thread as chat history for a new conversation: the last
// threadContextMessages within threadContextWindow. Jarvis's cards read as its own messages, so
// "yes, book it" answers the last one.
func (m *Module) threadContext(ctx context.Context, hh string, uid int64) []chatMsg {
	msgs, err := m.threadMessages(ctx, hh, uid, "", 0, m.now().Add(-threadContextWindow), threadContextMessages)
	if err != nil {
		m.deps.Log.Warn("cc: thread context unavailable", "household", hh, "err", err)
		return nil
	}
	out := make([]chatMsg, 0, len(msgs))
	for _, t := range msgs {
		role := "user"
		if t.Role == "assistant" {
			role = "assistant"
		}
		out = append(out, chatMsg{Role: role, Content: t.Text})
	}
	return out
}

// The recent thread is earlier chat, already answered (decisions/2026-12-29-thread-is-earlier.md):
// replayed as plain turns, models redid its requests and repeated its apologies in every new chat.
// It goes in as one system block after the system prompt (the prompt stays byte-stable for the
// prefix cache), so history trimming keeps or drops it whole and a provider that gathers system
// messages (Anthropic) reads it as one section.
const threadEarlierNote = "Earlier messages from this person's thread, already answered: don't answer, " +
	"redo or apologise for any of them again. Use them only when the new message refers to them " +
	"(a \"yes\" answers the last one)."

func threadBlock(hist []chatMsg) string {
	var b strings.Builder
	b.WriteString("<earlier_thread>\n" + threadEarlierNote + "\n")
	for _, t := range hist {
		who := "User"
		if t.Role == "assistant" {
			who = "Jarvis"
		}
		b.WriteString("\n" + who + ": " + t.Content)
	}
	b.WriteString("\n</earlier_thread>")
	return b.String()
}

// seedThreadContext puts the member's recent thread after a new chat conversation's system
// prompt.
func (m *Module) seedThreadContext(ctx context.Context, conv *conversation, hh string, uid int64) {
	if conv == nil {
		return
	}
	hist := m.threadContext(ctx, hh, uid)
	if len(hist) == 0 {
		return
	}
	conv.mu.Lock()
	defer conv.mu.Unlock()
	if len(conv.messages) == 0 {
		return
	}
	msgs := make([]chatMsg, 0, len(conv.messages)+1)
	msgs = append(msgs, conv.messages[0], chatMsg{Role: "system", Content: threadBlock(hist)})
	msgs = append(msgs, conv.messages[1:]...)
	conv.commit(msgs)
}

func (m *Module) threadRetention(ctx context.Context, uid int64) int {
	n := m.settings.Int(ctx, settingThreadRetention, settings.Scope{UserID: uid})
	if n < 1 {
		return defaultThreadRetention
	}
	return int(n)
}

// sweepThreads deletes each member's messages older than their retention.
func (m *Module) sweepThreads(ctx context.Context) error {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT DISTINCT user_id FROM cc_thread_messages`)
	if err != nil {
		return err
	}
	var users []int64
	for rows.Next() {
		var u int64
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return err
		}
		users = append(users, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var deleted int64
	for _, u := range users {
		cutoff := m.now().AddDate(0, 0, -m.threadRetention(ctx, u))
		res, err := m.deps.DB.Write.ExecContext(ctx, `DELETE FROM cc_thread_messages WHERE user_id = ? AND created_at < ?`,
			u, dbTime(cutoff))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	if deleted > 0 {
		m.deps.Log.Info("cc: thread sweep", "deleted", deleted)
	}
	return nil
}

func (m *Module) registerThread(mux *http.ServeMux) {
	const base = "/api/v0/mobile/household/{household_id}/thread"
	mux.HandleFunc("GET "+base, m.user(m.handleGetThread))
	mux.HandleFunc("DELETE "+base, m.user(m.handleClearThread))
	mux.HandleFunc("PUT "+base+"/retention", m.user(m.handlePutThreadRetention))
	const convs = "/api/v0/mobile/household/{household_id}/conversations"
	mux.HandleFunc("GET "+convs, m.user(m.handleListConversations))
	mux.HandleFunc("GET "+convs+"/{conversation_id}", m.user(m.handleGetConversation))
	if m.deps.Queue != nil {
		m.deps.Queue.Register(threadSweepJob, queue.Handler{Run: func(ctx context.Context, _ queue.Job) ([]byte, error) {
			return nil, m.sweepThreads(ctx)
		}, Concurrency: 1})
	}
}

// startThread schedules the daily sweep.
func (m *Module) startThread(ctx context.Context) error {
	if m.deps.Scheduler == nil {
		return nil
	}
	return m.deps.Scheduler.Ensure(ctx, scheduler.Trigger{Name: threadSweepJob, Kind: scheduler.KindCron,
		JobType: threadSweepJob, Spec: scheduler.Spec{Cron: threadSweepCron}})
}

// threadCaller is the member themselves in a household they belong to: a thread is never read
// by anyone else, household admins included.
func (m *Module) threadCaller(w http.ResponseWriter, r *http.Request, u authn.User) (string, bool) {
	hh := r.PathValue("household_id")
	if _, member, err := m.memberRole(r.Context(), u.ID, hh); err != nil || !member {
		detail(w, http.StatusForbidden, "Not a member of this household")
		return "", false
	}
	return hh, true
}

// GET …/thread?before=<id>&limit=<n>: the caller's thread, oldest first, newest page by default.
func (m *Module) handleGetThread(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > threadPageMax {
		limit = 50
	}
	msgs, err := m.threadMessages(r.Context(), hh, u.ID, "", before, time.Time{}, limit)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if msgs == nil {
		msgs = []threadMessage{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"messages": msgs, "retention_days": m.threadRetention(r.Context(), u.ID)})
}

// DELETE …/thread: the caller clears their own thread in this household.
func (m *Module) handleClearThread(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `DELETE FROM cc_thread_messages WHERE household_id = ? AND user_id = ?`,
		hh, u.ID); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"success": true})
}

// PUT …/thread/retention {"days": n}: how long the caller's thread is kept (every household).
func (m *Module) handlePutThreadRetention(w http.ResponseWriter, r *http.Request, u authn.User) {
	if _, ok := m.threadCaller(w, r, u); !ok {
		return
	}
	var body struct {
		Days *int64 `json:"days"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil || body.Days == nil {
		detail(w, http.StatusBadRequest, "days: required")
		return
	}
	if err := m.settings.Set(r.Context(), settingThreadRetention, *body.Days, settings.Scope{UserID: u.ID}); err != nil {
		if errors.Is(err, settings.ErrInvalidValue) {
			detail(w, http.StatusBadRequest, "days: "+strings.TrimPrefix(err.Error(), settings.ErrInvalidValue.Error()+": "))
			return
		}
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"retention_days": *body.Days})
}
