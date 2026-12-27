package cc

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"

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
		pc, err := cameratest.NewPeerConnection(webrtc.Configuration{})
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

// With a shared secret (2026-12-03), each peer gets its own TURN login that expires: the app and
// browser fetch theirs before offering, jarvisd mints its own, and the secret never leaves.
func TestCameraTURNSharedSecret(t *testing.T) {
	e := newEnv(t)
	admin := e.auth.addUser(1, "hh1", authn.RoleAdmin)
	member := e.auth.addUser(2, "hh1", authn.RoleMember)
	const secret = "s3cret-shared"
	url := cameratest.TURNWithSecret(t, secret)
	for k, v := range map[string]string{settingTurnURL: url, settingTurnUsername: "unused", settingTurnSecret: secret} {
		e.do("PUT", "/api/v0/mobile/household/hh1/settings/"+k, `{"value":"`+v+`"}`, bearer(admin)).want(200)
	}
	s := e.do("GET", "/api/v0/mobile/household/hh1/settings", nil, bearer(member)).want(200).json()["settings"].(map[string]any)
	if s[settingTurnSecret] != masked {
		t.Fatalf("secret not masked: %v", s[settingTurnSecret])
	}

	r := e.do("GET", "/api/v0/households/hh1/cameras/ice-servers", nil, bearer(member)).want(200)
	if r.header.Get("Cache-Control") != "no-store" || strings.Contains(string(r.body), secret) {
		t.Fatalf("headers %v body %s", r.header, r.body)
	}
	servers := r.json()["ice_servers"].([]any)
	got := servers[0].(map[string]any)
	user, _ := got["username"].(string)
	exp, who, _ := strings.Cut(user, ":")
	ts, err := strconv.ParseInt(exp, 10, 64)
	if len(servers) != 1 || who != "user2" || err != nil || time.Until(time.Unix(ts, 0)) > turnLoginTTL ||
		time.Until(time.Unix(ts, 0)) < turnLoginTTL-time.Minute || got["urls"].([]any)[0] != url {
		t.Fatalf("ice servers: %v", servers)
	}
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(user))
	if got["credential"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("credential is not the TURN REST HMAC: %v", got)
	}

	// The login works: a client peer with it gathers a relayed candidate from the TURN server.
	pc, err := cameratest.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{url}, Username: user, Credential: got["credential"]}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	offer, _ := pc.CreateOffer(nil)
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-done
	if !strings.Contains(pc.LocalDescription().SDP, "typ relay") {
		t.Fatalf("the minted login got no relay:\n%s", pc.LocalDescription().SDP)
	}
	// And jarvisd's own peer mints one too: its answer carries a relayed candidate.
	id, err := addCamera(context.Background(), e.d, e.m.smart.cipher, "hh1", "Porch", cameratest.Serve(t))
	if err != nil {
		t.Fatal(err)
	}
	a := e.do("POST", "/api/v0/households/hh1/cameras/"+id+"/webrtc", pc.LocalDescription().SDP,
		hdr{"Content-Type": "application/sdp", "Authorization": "Bearer " + member}).want(201)
	if !bytes.Contains(a.body, []byte("typ relay")) || strings.Contains(a.header.Get("Link"), "unused") {
		t.Fatalf("Link %q, answer:\n%s", a.header.Get("Link"), a.body)
	}

	stranger := e.auth.addUser(3, "hh2", authn.RoleMember)
	e.do("GET", "/api/v0/households/hh1/cameras/ice-servers", nil, bearer(stranger)).want(403)
	if got := e.do("GET", "/api/v0/households/hh2/cameras/ice-servers", nil, bearer(stranger)).want(200).json()["ice_servers"].([]any); len(got) != 0 {
		t.Fatalf("hh2 has no TURN server: %v", got)
	}
}
