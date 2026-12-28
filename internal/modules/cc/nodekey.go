package cc

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// The node key (docs/SETUP-PARITY.md, Q1 b): each node's X25519 public key, which the web and
// the phone seal secrets to. jarvisd pins it on first sight and refuses a different one for that
// node id; only a new enrolment (a new node id; sign-out, factory reset and re-enrolment delete
// the row) brings a new key. The four-word fingerprint lets a person compare it across screens.

//go:embed bip39_english.txt
var bip39English string

// fingerprintWords is the BIP-39 English list (2048 words, 11 bits each).
var fingerprintWords = strings.Fields(bip39English)

// keyFingerprint is the four words of a public key: the first 44 bits of SHA-256(the raw key),
// 11 bits a word, most significant first, joined by spaces. The phone and the web compute the
// same (testdata/node_key_fingerprint.json is the vector).
func keyFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	bits := uint64(0)
	for _, b := range sum[:6] {
		bits = bits<<8 | uint64(b)
	}
	w := make([]string, 4)
	for i := range w {
		w[i] = fingerprintWords[(bits>>(48-11*(i+1)))&0x7ff]
	}
	return strings.Join(w, " ")
}

// handlePutPublicKey is PUT /node/public-key (the node's own key): it pins the node's X25519
// public key on first sight. The same key again is 200; a different one is 409.
func (m *Module) handlePutPublicKey(w http.ResponseWriter, r *http.Request, nc *nodeCtx) {
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	raw, _ := b.str("public_key", true)
	if !b.done(w) {
		return
	}
	pub, err := base64.StdEncoding.DecodeString(raw)
	if err == nil {
		_, err = ecdh.X25519().NewPublicKey(pub)
	}
	if err != nil || len(pub) != 32 {
		detail(w, http.StatusUnprocessableEntity, "public_key must be base64 of a 32-byte X25519 public key")
		return
	}
	ctx := r.Context()
	enc := base64.StdEncoding.EncodeToString(pub)
	res, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_nodes SET public_key = ?, public_key_pinned_at = ?
		WHERE node_id = ? AND public_key IS NULL`, enc, dbTime(m.now()), nc.ID)
	if err != nil {
		m.internalError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		m.deps.Log.Info("cc: node key pinned", "node", nc.ID, "fingerprint", keyFingerprint(pub))
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "pinned", "fingerprint": keyFingerprint(pub)})
		return
	}
	var have sql.NullString
	err = m.deps.DB.Read.QueryRowContext(ctx, `SELECT public_key FROM cc_nodes WHERE node_id = ?`, nc.ID).Scan(&have)
	if errors.Is(err, sql.ErrNoRows) {
		detail(w, http.StatusUnauthorized, "Node not configured locally") // signed out meanwhile
		return
	}
	if err != nil {
		m.internalError(w, err)
		return
	}
	if old, _ := base64.StdEncoding.DecodeString(have.String); !bytes.Equal(old, pub) {
		m.deps.Log.Warn("cc: node offered a different key than the pinned one; refused", "node", nc.ID)
		detail(w, http.StatusConflict, "This node already has a different key; sign it out and enrol it again to replace it")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "pinned", "fingerprint": keyFingerprint(pub)})
}

// keyJSON is a node row's public_key and key_fingerprint for its JSON (null when none is pinned).
func (n *nodeRow) keyJSON() (any, any) {
	if !n.publicKey.Valid {
		return nil, nil
	}
	pub, err := base64.StdEncoding.DecodeString(n.publicKey.String)
	if err != nil {
		return nil, nil
	}
	return n.publicKey.String, keyFingerprint(pub)
}
