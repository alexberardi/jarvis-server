package sidecar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/agent/nodesettings"
)

// refreshyFamily is a device family whose OAuth token the node keeps fresh
// (requires_background_refresh), as the Nest package's.
const refreshyFamily = `
import os
from jarvis_command_sdk import IJarvisDeviceProtocol, JarvisSecret, JarvisStorage
from jarvis_command_sdk.authentication import AuthenticationConfig

SCOPE = os.environ.get("REFRESHY_SCOPE", "integration")


class Refreshy(IJarvisDeviceProtocol):
    protocol_name = "refreshy"
    supported_domains = ["camera"]
    connection_type = "cloud"
    authentication = AuthenticationConfig(
        type="oauth", provider="refreshy", friendly_name="Refreshy", client_id="cid", client_secret="csecret",
        keys=["access_token", "refresh_token"], exchange_url=os.environ["REFRESHY_TOKEN_URL"],
        requires_background_refresh=True, refresh_token_secret_key="REFRESHY_REFRESH")

    @property
    def required_secrets(self):
        return [JarvisSecret("REFRESHY_REFRESH", "refresh token", SCOPE, "string")]

    def store_auth_values(self, values):
        JarvisStorage("refreshy").set_secret("REFRESHY_ACCESS", values["access_token"], SCOPE)
        if "refresh_token" in values:
            JarvisStorage("refreshy").set_secret("REFRESHY_REFRESH", values["refresh_token"], SCOPE)

    async def discover(self, timeout=5.0):
        return []

    async def control(self, ip, action, data=None, **kwargs):
        return None

    async def get_state(self, ip, **kwargs):
        return {}
`

// The Python node's token refresh agent, run in the sidecar: an expired (or unknown) token is
// renewed through the family's store_auth_values with a refresh_token grant, the expiry is
// recorded, and a fresh token is left alone.
// startRefreshy starts a sidecar over a package with only the refreshy family, against a fake
// token endpoint; it returns the sidecar, its store and the grants the endpoint received.
func startRefreshy(t *testing.T, scope string) (*Sidecar, *nodesettings.Store, func() []map[string][]string) {
	t.Helper()
	py := python(t)
	var mu sync.Mutex
	var forms []map[string][]string
	n := 0
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		forms = append(forms, r.PostForm)
		n++
		i := n
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("at%d", i+1), "refresh_token": fmt.Sprintf("rt%d", i+1), "expires_in": 3600})
	}))
	t.Cleanup(tokens.Close)
	t.Setenv("REFRESHY_TOKEN_URL", tokens.URL)
	t.Setenv("REFRESHY_SCOPE", scope)
	root := t.TempDir()
	fam := filepath.Join(root, "device_families", "refreshy")
	if err := os.MkdirAll(fam, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fam, "protocol.py"), []byte(refreshyFamily), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"packages": []any{map[string]any{
		"name": "refreshy", "root": root, "families": []string{"device_families/refreshy/protocol.py"}}}})
	listing := filepath.Join(t.TempDir(), "commands.json")
	if err := os.WriteFile(listing, b, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := nodesettings.OpenStore(t.TempDir(), "n1")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := StartWith(context.Background(), py, listing, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Storage: st})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	return sc, st, func() []map[string][]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string][]string(nil), forms...)
	}
}

// The Python node's token refresh agent, run in the sidecar: an expired (or unknown) token is
// renewed through the family's store_auth_values with a refresh_token grant, the expiry is
// recorded, and a fresh token is left alone.
func TestSidecarRefreshesOAuthTokens(t *testing.T) {
	sc, st, grants := startRefreshy(t, "integration")
	if err := st.SetSecret("REFRESHY_REFRESH", "rt1", "integration", "string", nil); err != nil {
		t.Fatal(err)
	}
	res, err := sc.TokenRefresh(context.Background())
	if err != nil || res["refreshy"] != "ok" {
		t.Fatalf("first run = %v, %v (failed: %v)", res, err, sc.Failed())
	}
	forms := grants()
	if len(forms) != 1 || forms[0]["grant_type"][0] != "refresh_token" || forms[0]["refresh_token"][0] != "rt1" ||
		forms[0]["client_id"][0] != "cid" || forms[0]["client_secret"][0] != "csecret" {
		t.Fatalf("grant = %v", forms)
	}
	if st.Secret("REFRESHY_ACCESS", "integration", nil) != "at2" || st.Secret("REFRESHY_REFRESH", "integration", nil) != "rt2" {
		t.Fatal("new tokens not stored")
	}
	exp, err := time.Parse(time.RFC3339Nano, st.Secret("TOKEN_EXPIRES_AT_REFRESHY", "integration", nil))
	if err != nil || time.Until(exp) < 50*time.Minute {
		t.Fatalf("expiry = %v, %v", exp, err)
	}
	// An hour left: nothing to do.
	if res, err := sc.TokenRefresh(context.Background()); err != nil || res["refreshy"] != "fresh" || len(grants()) != 1 {
		t.Fatalf("second run = %v, %v, %d grants", res, err, len(grants()))
	}
}

// A user-scoped refresh token (one per person, e.g. a Google calendar) is refreshed once per user
// who has one, and stored back under that user.
func TestSidecarRefreshesEachUsersToken(t *testing.T) {
	sc, st, grants := startRefreshy(t, "user")
	u7, u9 := int64(7), int64(9)
	for _, u := range []*int64{&u7, &u9} {
		if err := st.SetSecret("REFRESHY_REFRESH", fmt.Sprintf("rt-u%d", *u), "user", "string", u); err != nil {
			t.Fatal(err)
		}
	}
	res, err := sc.TokenRefresh(context.Background())
	if err != nil || res["refreshy"] != "u7:ok, u9:ok" || len(grants()) != 2 {
		t.Fatalf("run = %v, %v, %v", res, err, grants())
	}
	if st.Secret("REFRESHY_ACCESS", "user", &u7) == "" || st.Secret("REFRESHY_ACCESS", "user", &u9) == "" ||
		st.Secret("REFRESHY_ACCESS", "user", &u7) == st.Secret("REFRESHY_ACCESS", "user", &u9) {
		t.Fatal("each user's token not stored as theirs")
	}
	if st.Secret("TOKEN_EXPIRES_AT_REFRESHY", "user", &u7) == "" {
		t.Fatal("user expiry not recorded")
	}
}
