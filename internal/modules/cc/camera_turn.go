package cc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
	"github.com/pion/stun/v3"
	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"
)

// The household's TURN server (docs/cc/camera-webrtc.md D3, W8): any TURN server (coturn, a
// cloud relay). Unset, WebRTC live view works on the LAN only and away from home the app falls
// back to HLS. The credential and the shared secret are secrets: write-only, never logged.
//
// With a shared secret (TURN REST: coturn's use-auth-secret, Cloudflare, Twilio), every peer gets
// its own login that expires (2026-12-03 decision), so no device holds a long-term password; the
// saved username and password are for TURN servers without one.
const (
	settingTurnURL        = "cameras.turn_url"
	settingTurnUsername   = "cameras.turn_username"
	settingTurnCredential = "cameras.turn_credential"
	settingTurnSecret     = "cameras.turn_secret"
)

// turnLoginTTL is how long a minted TURN login lasts. TURN servers check it on every refresh, so
// it bounds a live view's length too.
const turnLoginTTL = 24 * time.Hour

func cameraTurnDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingTurnURL, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String, Default: "", Validate: validTurnURL,
			Description: "TURN server for live camera view away from home, such as turn:turn.example.com:3478 " +
				"(turn: or turns:). Empty: WebRTC live view works on your network only; away from home the app " +
				"shows the camera through the tunnel with a few seconds' delay."},
		{Key: settingTurnUsername, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String, Default: "",
			Description: "The TURN server's username. Not used with a shared secret."},
		{Key: settingTurnCredential, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String, Default: "", IsSecret: true,
			Description: "The TURN server's password. Write-only. Not used with a shared secret."},
		{Key: settingTurnSecret, Category: "cameras", Screen: settings.ScreenCameras, Type: settings.String, Default: "", IsSecret: true,
			Description: "The TURN server's shared secret (coturn's static-auth-secret): each live view then gets " +
				"its own login that expires in a day. Write-only. Recommended over a username and password."},
	}
}

func validTurnURL(v any) error {
	s, _ := v.(string)
	if s == "" {
		return nil
	}
	u, err := stun.ParseURI(s)
	if err != nil || (u.Scheme != stun.SchemeTypeTURN && u.Scheme != stun.SchemeTypeTURNS) {
		return errors.New("expected a turn: or turns: URL, such as turn:turn.example.com:3478")
	}
	return nil
}

// cameraICEServers is the household's TURN server for a WebRTC peer, or none; who names the peer
// in a minted login (TURN REST's "<expiry>:<who>"), which shows in the TURN server's logs.
func (m *Module) cameraICEServers(ctx context.Context, hh, who string) []webrtc.ICEServer {
	var vals [4]string
	for i, k := range []string{settingTurnURL, settingTurnUsername, settingTurnCredential, settingTurnSecret} {
		v, ok, err := m.settings.GetExact(ctx, k, settings.Scope{HouseholdID: hh})
		if err != nil {
			m.deps.Log.Warn("cameras: reading the TURN setting", "key", k, "err", err)
			return nil
		}
		if s, isStr := v.(string); ok && isStr {
			vals[i] = strings.TrimSpace(s)
		}
	}
	if vals[0] == "" {
		return nil
	}
	if vals[3] != "" {
		user, pass, err := turn.GenerateLongTermTURNRESTCredentials(vals[3], who, turnLoginTTL)
		if err != nil {
			m.deps.Log.Warn("cameras: minting a TURN login", "err", err)
			return nil
		}
		vals[1], vals[2] = user, pass
	}
	return []webrtc.ICEServer{{URLs: []string{vals[0]}, Username: vals[1], Credential: vals[2]}}
}

// handleCameraICEServers gives a household member's app or browser the TURN server for its own
// peer before it offers: without it the phone, away from home, offers only private addresses and
// the TURN server drops its packets (no permission for its public address).
func (m *Module) handleCameraICEServers(w http.ResponseWriter, r *http.Request, a provAuth) {
	hh := r.PathValue("household_id")
	if err := m.householdAccess(r.Context(), a, hh); err != nil {
		m.writeErr(w, err)
		return
	}
	who := "admin"
	if !a.admin {
		who = "user" + strconv.FormatInt(a.user.ID, 10)
	}
	out := []map[string]any{}
	for _, s := range m.cameraICEServers(r.Context(), hh, who) {
		out = append(out, map[string]any{"urls": s.URLs, "username": s.Username, "credential": s.Credential})
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ice_servers": out})
}

// setICELinks advertises the ICE servers to a WHEP client (RFC 9725 §4.6), for ICE restarts.
func setICELinks(h http.Header, servers []webrtc.ICEServer) {
	for _, s := range servers {
		cred, _ := s.Credential.(string)
		for _, u := range s.URLs {
			h.Add("Link", fmt.Sprintf(`<%s>; rel="ice-server"; username=%q; credential=%q; credential-type="password"`,
				u, s.Username, cred))
		}
	}
}
