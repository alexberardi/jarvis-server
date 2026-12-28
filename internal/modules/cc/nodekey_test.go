package cc

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// The vector the phone and the web test against (computed outside Go: see the file's about).
func TestKeyFingerprintGolden(t *testing.T) {
	b, err := os.ReadFile("testdata/node_key_fingerprint.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Vectors []struct {
			PublicKey   string `json:"public_key"`
			Fingerprint string `json:"fingerprint"`
		} `json:"vectors"`
	}
	if err := json.Unmarshal(b, &v); err != nil || len(v.Vectors) == 0 {
		t.Fatalf("vectors: %v", err)
	}
	if len(fingerprintWords) != 2048 {
		t.Fatalf("%d words, want 2048", len(fingerprintWords))
	}
	for _, c := range v.Vectors {
		pub, _ := base64.StdEncoding.DecodeString(c.PublicKey)
		if got := keyFingerprint(pub); got != c.Fingerprint {
			t.Errorf("%s: %q, want %q", c.PublicKey, got, c.Fingerprint)
		}
	}
}

func testPub(b byte) string {
	k := make([]byte, 32)
	k[0], k[31] = b, 0x40
	return base64.StdEncoding.EncodeToString(k)
}

// Q1 b: the first key a node offers is pinned; the same again is fine, a different one is
// refused until the node is enrolled again; it shows (with its fingerprint) in the node's JSON.
func TestNodeKeyIsPinnedOnFirstSight(t *testing.T) {
	e := newEnv(t)
	owner := e.auth.addUser(1, "hh1", authn.RoleMember)
	n := e.pairDesktop(owner, "hh1")
	got := e.do("GET", "/api/v0/admin/nodes/"+n.id, nil, bearer(owner)).want(200).json()
	if got["public_key"] != nil || got["key_fingerprint"] != nil {
		t.Fatalf("before any key: %v %v", got["public_key"], got["key_fingerprint"])
	}

	k1, k2 := testPub(1), testPub(2)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k1}, nil).want(400)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": "short"}, n.h()).want(422)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": base64.StdEncoding.EncodeToString(make([]byte, 31))}, n.h()).want(422)
	pinned := e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k1}, n.h()).want(200).json()
	raw1, _ := base64.StdEncoding.DecodeString(k1)
	if pinned["fingerprint"] != keyFingerprint(raw1) {
		t.Fatalf("fingerprint %v", pinned["fingerprint"])
	}
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k1}, n.h()).want(200)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k2}, n.h()).want(409)

	got = e.do("GET", "/api/v0/admin/nodes/"+n.id, nil, bearer(owner)).want(200).json()
	if got["public_key"] != k1 || got["key_fingerprint"] != keyFingerprint(raw1) {
		t.Fatalf("after pinning: %v %v", got["public_key"], got["key_fingerprint"])
	}

	// Another node's key is its own: it can't touch n's.
	n2 := e.pairDesktop(owner, "hh1")
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k2}, n2.h()).want(200)
	if got := e.do("GET", "/api/v0/admin/nodes/"+n.id, nil, bearer(owner)).want(200).json(); got["public_key"] != k1 {
		t.Fatalf("n's key changed to %v", got["public_key"])
	}

	// Signed out, the key goes with the node; enrolled again, the new node pins a new key.
	e.do("POST", "/api/v0/node/sign-out", nil, n.h()).want(200)
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k2}, n.h()).want(401)
	n3 := e.pairDesktop(owner, "hh1")
	e.do("PUT", "/api/v0/node/public-key", map[string]any{"public_key": k2}, n3.h()).want(200)
}
