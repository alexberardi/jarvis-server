package auth

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/netaddr"
	"github.com/alexberardi/jarvis-server/internal/platform/qrterm"
)

// QR sign-in (N2, docs/SIMPLE-SETUP.md): a signed-in user's screen shows a code as a QR; the
// phone app scans it and redeems it once for the same session a login gives.

// signInCodeTTL is a code's life: long enough to find the phone and scan, short enough that a
// photo of the screen is useless soon after.
const signInCodeTTL = 5 * time.Minute

const badSignInCode = "Invalid or expired sign-in code"

// handleMintSignInCode is POST /auth/signin-codes. It answers the code, its expiry, the link
// the QR carries (jarvis://signin?server=<config URL>&code=<code>, see signInServer) and that
// QR as an SVG. A new code replaces the user's unused
// ones, so only the QR on screen works.
func (m *Module) handleMintSignInCode(w http.ResponseWriter, r *http.Request, u *user) {
	ctx := r.Context()
	code := tokenURLSafe(32)
	exp := now().Add(signInCodeTTL)
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		// Also sweeps every expired code, so the table stays small.
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_signin_codes WHERE (user_id = ? AND used_at IS NULL) OR expires_at <= ?`,
			u.id, dbTime(now())); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO auth_signin_codes (code_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
			sha256Hex(code), u.id, dbTime(exp), dbTime(now()))
		return err
	})
	if err != nil {
		m.internalError(w, err)
		return
	}
	link, svg, err := m.appLink(r, "signin", code)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"code": code, "expires_at": exp.Format(time.RFC3339), "url": link, "qr_svg": svg,
	})
}

// appLink is the link a QR for the Jarvis app carries, jarvis://<action>?server=<signInServer>&code=<code>
// (server left out when there is none), and that QR as an SVG.
func (m *Module) appLink(r *http.Request, action, code string) (link, svg string, err error) {
	q := url.Values{}
	if server := m.signInServer(r); server != "" {
		q.Set("server", server)
	}
	q.Set("code", code)
	link = "jarvis://" + action + "?" + q.Encode()
	qr, err := qrterm.Encode(link, qrterm.M)
	if err != nil {
		return "", "", err
	}
	return link, qrterm.SVG(qr), nil
}

// signInServer is the config-service URL the phone redeems the code against: the config row's
// public URL when the operator set one (reachable on and off the LAN), else the one the request
// shows (a Host with a port), else the config listener on this host's LAN address. A link
// without one makes the phone redeem on whatever server it already knew, which answers
// "expired" for a code it never minted (#192). "" only when none is known.
func (m *Module) signInServer(r *http.Request) string {
	if m.ConfigPublicURL != nil {
		if u := m.ConfigPublicURL(r.Context()); u != "" {
			return u
		}
	}
	lan := m.lanAddr
	if lan == nil {
		lan = func() string { return netaddr.LANAddr(m.deps.Config.MDNSInterfaces) }
	}
	if _, cfgURL := netaddr.ServerURLs(r, m.deps.Config, lan); cfgURL != "" {
		return cfgURL
	}
	// A tunnel's Host names no port, and the tunnel reaches only the admin app.
	if addr := lan(); addr != "" {
		_, cfgURL := netaddr.ListenerURLs(addr, m.deps.Config)
		return cfgURL
	}
	return ""
}

// handleRedeemSignInCode is POST /auth/signin-codes/redeem {code}: the login response for the
// code's user, once. Unknown, used, expired and inactive all answer the same 401.
func (m *Module) handleRedeemSignInCode(w http.ResponseWriter, r *http.Request) {
	b, ok := readBody(w, r, false)
	if !ok {
		return
	}
	code, _ := b.str("code", true, 0, 0)
	if !b.done(w) {
		return
	}
	ctx := r.Context()
	var u *user
	var refresh string
	err := m.deps.DB.Tx(ctx, func(tx *sql.Tx) error {
		// The conditional UPDATE is the single-use check: a second redeem matches no row.
		var userID int64
		err := tx.QueryRowContext(ctx, `UPDATE auth_signin_codes SET used_at = ?
			WHERE code_hash = ? AND used_at IS NULL AND expires_at > ? RETURNING user_id`,
			dbTime(now()), sha256Hex(code), dbTime(now())).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(http.StatusUnauthorized, badSignInCode)
		}
		if err != nil {
			return err
		}
		u, err = scanUser(tx.QueryRowContext(ctx, `SELECT `+userCols+` FROM auth_users WHERE id = ?`, userID))
		if err != nil {
			return err
		}
		// The same gates as login: a deactivated account or an expired temporary password.
		if !u.isActive || (u.mustChange && u.tempExpired()) {
			return fail(http.StatusUnauthorized, badSignInCode)
		}
		refresh, _, err = m.insertRefresh(ctx, tx, u.id, "", 0)
		return err
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	access, err := m.accessFor(ctx, u)
	if err != nil {
		m.internalError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, tokenResponse(access, refresh, u))
}
