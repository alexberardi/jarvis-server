package cc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Personal access tokens for Jarvis as an MCP server (docs/autonomy/SKILLS-AND-MCP-SERVER.md
// M3): a token is one member in one household and acts as that member. Only its SHA-256 is
// stored; the token is shown once, when it is made, and never logged. Revoking deletes the row,
// so the next request with it fails. Every request re-checks that the member still belongs to
// the household.

const (
	mcpTokenPrefix  = "jat_" // a recognisable prefix, for secret scanners
	mcpTokenMaxName = 60
	// mcpLastUsedEvery: last_used_at is written at most this often per token.
	mcpLastUsedEvery = time.Minute
	// mcpAuthFailLimit failed authentications per mcpAuthFailWindow from one address, then 429.
	// shortcut: keyed by the socket peer, so everyone behind one tunnel shares a bucket; the
	// tokens are 256-bit, so this only sheds load. Key it per client once OAuth brings clients.
	mcpAuthFailLimit  = 20
	mcpAuthFailWindow = time.Minute
)

// mcpExpiryDays are the expiries a member may pick (M3): none, 30 or 90 days.
var mcpExpiryDays = map[int]bool{0: true, 30: true, 90: true}

// mcpToken is a stored token (never the token itself).
type mcpToken struct {
	ID, HouseholdID, Name string
	UserID                int64
	CreatedAt             time.Time
	ExpiresAt, LastUsedAt *time.Time
}

func mcpTokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func newMCPToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return mcpTokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func optTime(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t := parseTS(s.String)
	return &t
}

const mcpTokenCols = `id, household_id, user_id, name, created_at, expires_at, last_used_at`

func scanMCPToken(sc interface{ Scan(...any) error }) (mcpToken, error) {
	var t mcpToken
	var created string
	var exp, used sql.NullString
	if err := sc.Scan(&t.ID, &t.HouseholdID, &t.UserID, &t.Name, &created, &exp, &used); err != nil {
		return t, err
	}
	t.CreatedAt, t.ExpiresAt, t.LastUsedAt = parseTS(created), optTime(exp), optTime(used)
	return t, nil
}

func mcpTokenJSON(t mcpToken) map[string]any {
	ts := func(p *time.Time) any {
		if p == nil {
			return nil
		}
		return p.UTC().Format(time.RFC3339)
	}
	return map[string]any{"id": t.ID, "name": t.Name, "created_at": t.CreatedAt.UTC().Format(time.RFC3339),
		"expires_at": ts(t.ExpiresAt), "last_used_at": ts(t.LastUsedAt)}
}

// --- routes (member: each sees and revokes only their own, in that household) ---

func (m *Module) registerMCPTokenRoutes(mux *http.ServeMux) {
	const path = "/api/v0/mobile/household/{household_id}/mcp-tokens"
	mux.HandleFunc("GET "+path, m.user(m.handleListMCPTokens))
	mux.HandleFunc("POST "+path, m.user(m.handleCreateMCPToken))
	mux.HandleFunc("DELETE "+path+"/{id}", m.user(m.handleRevokeMCPToken))
}

func (m *Module) handleListMCPTokens(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	rows, err := m.deps.DB.Read.QueryContext(r.Context(), `SELECT `+mcpTokenCols+` FROM cc_mcp_tokens
		WHERE household_id = ? AND user_id = ? ORDER BY created_at DESC, id`, hh, u.ID)
	if err != nil {
		m.internalError(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		t, err := scanMCPToken(rows)
		if err != nil {
			m.internalError(w, err)
			return
		}
		out = append(out, mcpTokenJSON(t))
	}
	if err := rows.Err(); err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

// POST …/mcp-tokens {"name", "expires_in_days"?: 0|30|90}: the token, shown this once.
func (m *Module) handleCreateMCPToken(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
		Days int    `json:"expires_in_days"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
		detail(w, http.StatusBadRequest, "invalid body")
		return
	}
	body.Name = cleanLabel(body.Name, 1000)
	if body.Name == "" || len([]rune(body.Name)) > mcpTokenMaxName {
		detail(w, http.StatusBadRequest, "name: 1 to 60 characters")
		return
	}
	if !mcpExpiryDays[body.Days] {
		detail(w, http.StatusBadRequest, "expires_in_days: 0, 30 or 90")
		return
	}
	now := m.now().UTC()
	t := mcpToken{ID: "mt_" + randHex(8), HouseholdID: hh, UserID: u.ID, Name: body.Name, CreatedAt: now}
	var exp any
	if body.Days > 0 {
		e := now.Add(time.Duration(body.Days) * 24 * time.Hour)
		t.ExpiresAt, exp = &e, dbTime(e)
	}
	tok := newMCPToken()
	if _, err := m.deps.DB.Write.ExecContext(r.Context(), `INSERT INTO cc_mcp_tokens
		(id, household_id, user_id, name, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, hh, u.ID, t.Name, mcpTokenHash(tok), dbTime(now), exp); err != nil {
		m.internalError(w, err)
		return
	}
	m.deps.Log.Info("cc: mcp token created", "token_id", t.ID, "user_id", u.ID, "household_id", hh)
	out := mcpTokenJSON(t)
	out["token"] = tok
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (m *Module) handleRevokeMCPToken(w http.ResponseWriter, r *http.Request, u authn.User) {
	hh, ok := m.threadCaller(w, r, u)
	if !ok {
		return
	}
	id := r.PathValue("id")
	res, err := m.deps.DB.Write.ExecContext(r.Context(), `DELETE FROM cc_mcp_tokens WHERE id = ? AND household_id = ? AND user_id = ?`,
		id, hh, u.ID)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		detail(w, http.StatusNotFound, "token not found")
		return
	}
	m.mcpSessions.Delete(id)
	m.deps.Log.Info("cc: mcp token revoked", "token_id", id, "user_id", u.ID, "household_id", hh)
	w.WriteHeader(http.StatusNoContent)
}

// --- authentication of MCP requests ---

var errMCPAuth = errors.New("invalid or expired token")

// mcpAuthenticate resolves a bearer token to its stored row: unknown, expired, or whose member
// has left the household is errMCPAuth. It notes the use.
func (m *Module) mcpAuthenticate(ctx context.Context, tok string) (mcpToken, error) {
	if !strings.HasPrefix(tok, mcpTokenPrefix) {
		return mcpToken{}, errMCPAuth
	}
	hash := mcpTokenHash(tok)
	var stored string
	row := m.deps.DB.Read.QueryRowContext(ctx, `SELECT token_hash, `+mcpTokenCols+` FROM cc_mcp_tokens WHERE token_hash = ?`, hash)
	t, err := scanMCPToken(scanPrefix{row, &stored})
	if errors.Is(err, sql.ErrNoRows) {
		return mcpToken{}, errMCPAuth
	}
	if err != nil {
		return mcpToken{}, err
	}
	now := m.now()
	if !authn.Equal(stored, hash) || t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) {
		return mcpToken{}, errMCPAuth
	}
	if _, member, err := m.Auth.HouseholdRole(ctx, t.UserID, t.HouseholdID); err != nil {
		return mcpToken{}, err
	} else if !member {
		return mcpToken{}, errMCPAuth
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= mcpLastUsedEvery {
		if _, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_mcp_tokens SET last_used_at = ? WHERE id = ?`, dbTime(now), t.ID); err != nil {
			m.deps.Log.Warn("cc: mcp token last use not saved", "token_id", t.ID, "err", err)
		}
	}
	return t, nil
}

// scanPrefix scans one extra leading column into first, then the rest with the caller's dests.
type scanPrefix struct {
	row   *sql.Row
	first *string
}

func (s scanPrefix) Scan(dest ...any) error { return s.row.Scan(append([]any{s.first}, dest...)...) }

// mcpFailures counts failed authentications per peer address (mcpAuthFailLimit).
type mcpFailures struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

// blocked reports whether from has used up its failures in the window ending at now.
func (f *mcpFailures) blocked(from string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	ts := recent(f.fails[from], now, mcpAuthFailWindow)
	if len(ts) == 0 {
		delete(f.fails, from)
	} else {
		f.fails[from] = ts
	}
	return len(ts) >= mcpAuthFailLimit
}

func (f *mcpFailures) fail(from string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails == nil {
		f.fails = map[string][]time.Time{}
	}
	for k, ts := range f.fails { // sweep addresses whose failures have all aged out
		if len(recent(ts, now, mcpAuthFailWindow)) == 0 {
			delete(f.fails, k)
		}
	}
	f.fails[from] = append(recent(f.fails[from], now, mcpAuthFailWindow), now)
}
