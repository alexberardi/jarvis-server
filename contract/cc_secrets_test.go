//go:build contract

package contract

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"testing"
)

// TestCCSealedSecrets freezes the sealed secret writes and the secrets status
// (docs/SETUP-PARITY.md, build item 2): the relay's 409 before the node has a key, its 201, the
// pending item's sealed envelope, delete on ack, and the status the node reports and a member
// reads. jarvisd-only: legacy has no node key.
func TestCCSealedSecrets(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: sealed secrets are jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	n := NewCCNode(t, u)
	path := "/api/v0/nodes/" + n.ID + "/secrets/"
	write := map[string]any{"package": "weather", "request_id": "contract-" + randHex(4), "keys": []string{"UNITS"},
		"enc": base64.StdEncoding.EncodeToString(make([]byte, 32)), "ciphertext": "eA=="}

	tg.Post(t, CommandCenter, path+"sealed", write, u.H()).
		ExpectError(http.StatusConflict, "This node has no key to seal to yet; update it and bring it online")
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	tg.Do(t, CommandCenter, http.MethodPut, "/api/v0/node/public-key",
		map[string]any{"public_key": base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())}, n.APIKeyH()).
		Expect(http.StatusOK, Obj{"status": String, "fingerprint": NonEmptyString})

	tg.Post(t, CommandCenter, path+"sealed", map[string]any{"package": "weather"}, u.H()).
		ExpectStatus(http.StatusUnprocessableEntity)
	created := tg.Post(t, CommandCenter, path+"sealed", write, u.H()).
		Expect(http.StatusCreated, Obj{"id": UUID, "node_id": NonEmptyString, "config_type": String, "status": String,
			"created_at": TimestampNaive}).JSON()
	tg.Get(t, CommandCenter, "/api/v0/nodes/"+n.ID+"/config/pending", n.APIKeyH()).
		Expect(http.StatusOK, ArrayOf(Obj{"id": UUID, "config_type": String, "ciphertext": String, "nonce": String,
			"tag": String, "created_at": TimestampNaive, "sealed": Obj{"package": String, "request_id": String,
				"keys": ArrayOf(String), "enc": String, "user_id": Int, "admin": Bool}}))
	tg.Post(t, CommandCenter, "/api/v0/nodes/"+n.ID+"/config/"+created.(map[string]any)["id"].(string)+"/ack", nil, n.APIKeyH()).
		Expect(http.StatusOK, Obj{"status": String})

	tg.Do(t, CommandCenter, http.MethodPut, path+"status", map[string]any{"packages": []any{map[string]any{
		"name": "weather", "secrets": []any{map[string]any{"key": "UNITS", "scope": "integration", "description": "",
			"value_type": "string", "required": false, "is_sensitive": false, "is_set": true, "value": "metric"}}}}},
		n.APIKeyH()).ExpectStatus(http.StatusNoContent)
	tg.Get(t, CommandCenter, path+"status", u.H()).
		Expect(http.StatusOK, Obj{"node_id": NonEmptyString, "has_key": Bool, "updated_at": TimestampNaive,
			"packages": ArrayOf(Open{"name": String, "secrets": ArrayOf(Open{"key": String, "is_set": Bool})})})
}

// TestCCAddonSetup freezes what the add-on's Secrets page gets from jarvisd itself
// (docs/SETUP-PARITY.md, build item 3): who may ask, a bad body, and the answer for a device that is
// off. A live device's answer is its own (internal/agent/nodesettings, internal/modules/cc tests).
func TestCCAddonSetup(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: the add-on's Secrets page is jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	n := NewCCNode(t, u)
	other := NewUser(t)
	for _, op := range []string{"setup", "check"} {
		path := "/api/v0/nodes/" + n.ID + "/packages/email/" + op
		tg.Post(t, CommandCenter, path, map[string]any{}, other.H()).ExpectStatus(http.StatusForbidden)
		tg.Post(t, CommandCenter, path, map[string]any{"draft": 1, "request_id": 1}, u.H()).ExpectStatus(http.StatusUnprocessableEntity)
		tg.Post(t, CommandCenter, path, map[string]any{}, u.H()).
			Expect(http.StatusOK, Obj{"ok": Bool, "code": Eq("no_answer"), "error": NonEmptyString})
	}
}
