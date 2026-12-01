package cc

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/pion/webrtc/v4"
)

// W8: a household admin sets the household's TURN server (the credential write-only); a WHEP
// answer then carries a relayed candidate and the server in RFC 9725 Link headers, and a
// household without one gets neither.
func TestCameraTURNSetting(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(1, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(2, "hh1", authn.RoleMember)
	url, user, pass := cameratest.TURN(t)
	put := func(tok, key, v string) *resp {
		return e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+key, `{"value":"`+v+`"}`, bearer(tok))
	}
	put(member, settingTurnURL, url).want(403)
	put(admin, settingTurnURL, "https://turn.example.com").want(400)
	put(admin, settingTurnURL, url).want(200)
	put(admin, settingTurnUsername, user).want(200)
	r := put(admin, settingTurnCredential, pass).want(200)
	if strings.Contains(string(r.body), pass) {
		t.Fatalf("credential echoed: %s", r.body)
	}
	s := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200).json()["settings"].(map[string]any)
	if s[settingTurnCredential] != masked || s[settingTurnURL] != url {
		t.Fatalf("settings: %v", s)
	}

	whep := func(hh, tok string) *resp {
		id, err := addCamera(context.Background(), e.d, e.m.smart.cipher, hh, "Porch", cameratest.Serve(t))
		if err != nil {
			t.Fatal(err)
		}
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pc.Close() })
		if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			t.Fatal(err)
		}
		offer, _ := pc.CreateOffer(nil)
		return e.do("POST", "/api/v0/households/"+hh+"/cameras/"+id+"/webrtc", offer.SDP,
			hdr{"Content-Type": "application/sdp", "Authorization": "Bearer " + tok}).want(201)
	}
	r = whep("hh1", member)
	link := r.header.Get("Link")
	if !bytes.Contains(r.body, []byte("typ relay")) || !strings.Contains(link, "<"+url+`>; rel="ice-server"`) ||
		!strings.Contains(link, `username="`+user+`"`) {
		t.Fatalf("Link %q, answer:\n%s", link, r.body)
	}
	other := e.auth.addUser(3, "hh2", authn.RoleMember)
	if r := whep("hh2", other); r.header.Get("Link") != "" || bytes.Contains(r.body, []byte("typ relay")) {
		t.Fatalf("hh2 got hh1's TURN: %v", r.header)
	}
}
