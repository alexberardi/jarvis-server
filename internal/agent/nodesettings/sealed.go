package nodesettings

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Sealed secret writes (docs/SETUP-PARITY.md, Q1 b, build item 2): the web and the phone seal a
// package's values with HPKE (RFC 9180 base mode, DHKEM(X25519, HKDF-SHA256), HKDF-SHA256,
// AES-128-GCM) to the node's own key (internal/agent/nodekey). jarvisd relays the ciphertext as
// a config push of type SealedConfigType and never reads it. testdata/hpke_golden.json is the
// vector the web and the phone test their sealing against.

// SealedConfigType is a sealed secret write's config push type.
const SealedConfigType = "settings:sealed"

// SealedInfo is the HPKE info string; the AAD is the node id (UTF-8).
const SealedInfo = "jarvis sealed secrets v1"

// SealedMaxAge bounds how old (by its sealed_at) a write the node still applies is; jarvisd
// drops a pending one after the same time. SealedMaxSkew is how far in the future it may be.
const (
	SealedMaxAge  = 24 * time.Hour
	SealedMaxSkew = 5 * time.Minute
)

func sealedSuite() (hpke.KDF, hpke.AEAD) { return hpke.HKDFSHA256(), hpke.AES128GCM() }

// SealedPlain is a sealed write's plaintext (JSON). UserID is the person the values are for
// (scope user keys), null for the household's; Values null clears a key.
type SealedPlain struct {
	NodeID    string             `json:"node_id"`
	Package   string             `json:"package"`
	UserID    *int64             `json:"user_id"`
	RequestID string             `json:"request_id"`
	SealedAt  int64              `json:"sealed_at"` // unix seconds
	Values    map[string]*string `json:"values"`
	// Provider, when set, makes this a sign-in with the package's own OAuth provider (A15): Values
	// are the authorization code, its PKCE verifier and the redirect URI, which the node exchanges
	// for the person's tokens (ApplySignIn). The tokens never leave the node.
	Provider string `json:"provider,omitempty"`
	// Admin is the envelope's (CheckSealed copies it), never the sender's plaintext.
	Admin bool `json:"-"`
}

// SealedEnvelope is what jarvisd relays in clear beside the ciphertext: what was written and by
// whom. The node refuses a write whose plaintext says otherwise.
type SealedEnvelope struct {
	Package   string   `json:"package"`
	RequestID string   `json:"request_id"`
	Keys      []string `json:"keys"`
	Enc       string   `json:"enc"` // base64, the HPKE encapsulated key
	// UserID is the signed-in user who sent it, attached by jarvisd.
	UserID *int64 `json:"user_id"`
	// Admin, attached by jarvisd, says the sender is a household admin or owner, or a superuser: only
	// they may change a household-wide key (ApplySealed). An older jarvisd sends none, so its writes
	// of household keys are refused (fail closed); a person's own keys and sign-ins still go through.
	Admin bool `json:"admin,omitempty"`
}

// SealSecrets seals p to the node's public key: enc and ciphertext, standard base64. The web and
// the phone do the same (this is the Go side, for tests and tools).
func SealSecrets(pub *ecdh.PublicKey, p SealedPlain) (enc, ct string, err error) {
	pt, err := json.Marshal(p)
	if err != nil {
		return "", "", err
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	kdf, aead := sealedSuite()
	e, s, err := hpke.NewSender(pk, kdf, aead, []byte(SealedInfo))
	if err != nil {
		return "", "", err
	}
	c, err := s.Seal([]byte(p.NodeID), pt)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(e), base64.StdEncoding.EncodeToString(c), nil
}

// OpenSealed opens a sealed write to nodeID with its private key: only the HPKE step, no checks.
func OpenSealed(priv *ecdh.PrivateKey, nodeID, enc, ct string) ([]byte, error) {
	e, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, errors.New("sealed: bad enc")
	}
	c, err := base64.StdEncoding.DecodeString(ct)
	if err != nil {
		return nil, errors.New("sealed: bad ciphertext")
	}
	sk, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	kdf, aead := sealedSuite()
	r, err := hpke.NewRecipient(e, sk, kdf, aead, []byte(SealedInfo))
	if err != nil {
		return nil, errors.New("sealed: can't open")
	}
	pt, err := r.Open([]byte(nodeID), c)
	if err != nil {
		return nil, errors.New("sealed: can't open (not for this node's key)")
	}
	return pt, nil
}

// CheckSealed opens env's write and checks it against this node, the envelope jarvisd relayed
// and the time: wrong node, another package, keys or request id than the envelope says, a
// person other than the sender, too old or from the future are refused. Replays are the store's
// (ApplySealed).
func CheckSealed(priv *ecdh.PrivateKey, nodeID string, env SealedEnvelope, ct string, now time.Time) (SealedPlain, error) {
	var p SealedPlain
	pt, err := OpenSealed(priv, nodeID, env.Enc, ct)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(pt, &p); err != nil {
		return p, errors.New("sealed: plaintext is not the expected JSON")
	}
	keys := slices.Sorted(maps.Keys(p.Values))
	envKeys := slices.Sorted(slices.Values(env.Keys))
	at := time.Unix(p.SealedAt, 0)
	switch {
	case p.NodeID != nodeID:
		return p, errors.New("sealed: written for another node")
	case p.Package == "" || p.Package != env.Package:
		return p, errors.New("sealed: package doesn't match the relay's")
	case p.RequestID == "" || p.RequestID != env.RequestID:
		return p, errors.New("sealed: request id doesn't match the relay's")
	case len(keys) == 0 || !slices.Equal(keys, envKeys):
		return p, errors.New("sealed: keys don't match the relay's")
	case p.UserID != nil && (env.UserID == nil || *env.UserID != *p.UserID):
		return p, errors.New("sealed: written for another person than the one who sent it")
	case now.Sub(at) > SealedMaxAge:
		return p, errors.New("sealed: too old")
	case at.Sub(now) > SealedMaxSkew:
		return p, errors.New("sealed: dated in the future")
	}
	p.Admin = env.Admin
	return p, nil
}

// ApplySealed stores p's values for its package: each key must be one the package (cmds grouped
// by service, as the local page) declares, stored under its declared scope; a scope user key
// needs p's user, any other scope an admin sender (p.Admin). Every value is checked before any
// is stored, and a request id already applied is refused (replay). null or "" clears.
func (st *Store) ApplySealed(cmds []Command, p SealedPlain, now time.Time) error {
	specs := map[string]SecretSpec{}
	for _, c := range cmds {
		if groupName(c) != p.Package {
			continue
		}
		for _, s := range c.Secrets {
			if _, ok := specs[s.Key]; !ok {
				specs[s.Key] = s
			}
		}
	}
	if len(specs) == 0 {
		return fmt.Errorf("no package %q with settings on this node", p.Package)
	}
	if err := st.notSeen(p.RequestID); err != nil {
		return err
	}
	vals := map[string]string{}
	for k, v := range p.Values {
		s, ok := specs[k]
		if !ok {
			return fmt.Errorf("package %q has no setting %q", p.Package, k)
		}
		if s.Scope == "user" && p.UserID == nil {
			return fmt.Errorf("%s is per person and the write names no person", k)
		}
		if s.Scope != "user" && !p.Admin {
			return fmt.Errorf("only a household admin can change %s", k)
		}
		if v != nil {
			vals[k] = *v
		}
		if err := checkLocal(s, vals[k]); err != nil {
			return err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(p.Values)) {
		s := specs[k]
		if err := st.SetSecret(k, vals[k], s.Scope, s.ValueType, p.UserID); err != nil {
			return err
		}
	}
	return st.markSeen(p, now)
}

// ApplySignIn finishes a sealed sign-in with store (as the person who signed in), at most once: a
// sign-in names a person and every value, and its request id is kept as used before the code is
// exchanged, so a one-time code is never sent twice (RFC 6749 4.1.2), also after a refusal or a
// restart. Why it was refused is kept with it (SignInRefused).
func (st *Store) ApplySignIn(p SealedPlain, now time.Time, store func(values map[string]string, uid int64) error) error {
	if p.UserID == nil {
		return errors.New("sealed: a sign-in names no person")
	}
	if err := st.notSeen(p.RequestID); err != nil {
		return err
	}
	vals := map[string]string{}
	for k, v := range p.Values {
		if v == nil || *v == "" {
			return fmt.Errorf("sealed: a sign-in has no %s", k)
		}
		vals[k] = *v
	}
	if err := st.markSeen(p, now); err != nil {
		return err
	}
	err := store(vals, *p.UserID)
	if err != nil {
		st.mu.Lock()
		if st.s.SignInRefused == nil {
			st.s.SignInRefused = map[string]string{}
		}
		st.s.SignInRefused[p.RequestID] = err.Error()
		if serr := st.saveLocked(); serr != nil {
			err = errors.Join(err, serr)
		}
		st.mu.Unlock()
	}
	return err
}

// SignInRefused is why a sealed sign-in tried once was refused ("" if it wasn't).
func (st *Store) SignInRefused(requestID string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.SignInRefused[requestID]
}

func (st *Store) notSeen(requestID string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, seen := st.s.SealedSeen[requestID]; seen {
		return errors.New("sealed: request already applied (replay)")
	}
	return nil
}

// markSeen remembers p's request id until CheckSealed refuses it as too old anyway.
func (st *Store) markSeen(p SealedPlain, now time.Time) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.s.SealedSeen == nil {
		st.s.SealedSeen = map[string]int64{}
	}
	for rid, at := range st.s.SealedSeen {
		if now.Sub(time.Unix(at, 0)) > SealedMaxAge+SealedMaxSkew {
			delete(st.s.SealedSeen, rid) // CheckSealed refuses it as too old by now
			delete(st.s.SignInRefused, rid)
		}
	}
	st.s.SealedSeen[p.RequestID] = p.SealedAt
	return st.saveLocked()
}

// keysOf is a write's key names, for logs (never values).
func keysOf(p SealedPlain) string {
	return strings.Join(slices.Sorted(maps.Keys(p.Values)), ",")
}
