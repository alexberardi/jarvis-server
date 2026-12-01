package cc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/settings"
	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"
)

// The household's TURN server (docs/cc/camera-webrtc.md D3, W8): any TURN server (coturn, a
// cloud relay). Unset, WebRTC live view works on the LAN only and away from home the app falls
// back to HLS. The credential is a secret: write-only, never logged.
const (
	settingTurnURL        = "cameras.turn_url"
	settingTurnUsername   = "cameras.turn_username"
	settingTurnCredential = "cameras.turn_credential"
)

func cameraTurnDefinitions() []settings.Definition {
	return []settings.Definition{
		{Key: settingTurnURL, Category: "cameras", Type: settings.String, Default: "", Validate: validTurnURL,
			Description: "TURN server for live camera view away from home, such as turn:turn.example.com:3478 " +
				"(turn: or turns:). Empty: WebRTC live view works on your network only; away from home the app " +
				"shows the camera through the tunnel with a few seconds' delay."},
		{Key: settingTurnUsername, Category: "cameras", Type: settings.String, Default: "",
			Description: "The TURN server's username."},
		{Key: settingTurnCredential, Category: "cameras", Type: settings.String, Default: "", IsSecret: true,
			Description: "The TURN server's password. Write-only."},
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

// cameraICEServers is the household's TURN server for a WebRTC peer, or none.
func (m *Module) cameraICEServers(ctx context.Context, hh string) []webrtc.ICEServer {
	var vals [3]string
	for i, k := range []string{settingTurnURL, settingTurnUsername, settingTurnCredential} {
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
	return []webrtc.ICEServer{{URLs: []string{vals[0]}, Username: vals[1], Credential: vals[2]}}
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
