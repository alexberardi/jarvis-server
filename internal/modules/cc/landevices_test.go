package cc

import (
	"context"
	"errors"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
	"github.com/alexberardi/jarvis-server/internal/platform/mdns"
)

func TestLANDevices(t *testing.T) {
	found := []mdns.Found{
		{Service: "_home-assistant._tcp", Instance: "Home", Addrs: []string{"192.168.1.10"}, Port: 8123},
		{Service: "_hue._tcp", Instance: "Philips Hue - 1A2B", Addrs: []string{"192.168.1.20"}, Port: 443},
		// One TV announcing Cast and AirPlay is one row, named by its friendly name.
		{Service: "_googlecast._tcp", Instance: "Chromecast-abc", Addrs: []string{"192.168.1.30"}, Port: 8009, TXT: []string{"id=abc", "fn=Living room TV"}},
		{Service: "_airplay._tcp", Instance: "Living room TV", Addrs: []string{"192.168.1.30"}, Port: 7000},
		{Service: "_rtsp._tcp", Instance: "Doorbell", Addrs: []string{"192.168.1.40"}, Port: 554},
		{Service: "_jarvis-setup._tcp", Instance: "Jarvis setup", Addrs: []string{"192.168.1.50"}, Port: 8080},
		{Service: "_rtsp._tcp", Instance: "no address"},
		// AirPlay and Cast also announce Macs, HomePods, Apple TVs and speakers: only the TVs are rows.
		{Service: "_airplay._tcp", Instance: "Alexander’s MacBook Pro", Addrs: []string{"192.168.1.60"}, Port: 7000, TXT: []string{"model=MacBookPro18,3"}},
		{Service: "_airplay._tcp", Instance: "Jarvis’s Mac mini", Addrs: []string{"192.168.1.61"}, Port: 7000, TXT: []string{"model=Macmini9,1"}},
		{Service: "_airplay._tcp", Instance: "Kitchen", Addrs: []string{"192.168.1.62"}, Port: 7000, TXT: []string{"model=AudioAccessory5,1"}},
		{Service: "_airplay._tcp", Instance: "Den", Addrs: []string{"192.168.1.63"}, Port: 7000, TXT: []string{"model=AppleTV11,1"}},
		{Service: "_googlecast._tcp", Instance: "Google-Cast-Group-x", Addrs: []string{"192.168.1.64"}, Port: 32187, TXT: []string{"md=Google Cast Group", "fn=Downstairs"}},
		{Service: "_googlecast._tcp", Instance: "Nest-Audio-x", Addrs: []string{"192.168.1.65"}, Port: 8009, TXT: []string{"md=Nest Audio", "fn=Bedroom speaker"}},
		{Service: "_googlecast._tcp", Instance: "Google-Home-Mini-x", Addrs: []string{"192.168.1.66"}, Port: 8009, TXT: []string{"md=Google Home Mini", "fn=Office"}},
	}
	var browseErr error
	e := newEnv(t, envOpts{configure: func(m *Module) {
		m.smart = &smartHome{browse: func(context.Context) ([]mdns.Found, error) { return found, browseErr }}
	}})
	tok := e.auth.addUser(1, "hh1", authn.RoleMember)
	stranger := e.auth.addUser(2, "hh2", authn.RoleOwner)

	got := e.do("GET", hhPath+"/lan-devices", nil, bearer(tok)).want(200).json()
	devs := got["devices"].([]any)
	want := []string{"home_assistant Home 192.168.1.10", "hue Philips Hue - 1A2B 192.168.1.20",
		"tv Living room TV 192.168.1.30", "camera Doorbell 192.168.1.40", "speaker Jarvis setup 192.168.1.50",
		"tv Den 192.168.1.63"}
	if len(devs) != len(want) || got["error"] != nil {
		t.Fatalf("got %v", got)
	}
	for i, d := range devs {
		d := d.(map[string]any)
		if s := d["kind"].(string) + " " + d["name"].(string) + " " + d["address"].(string); s != want[i] {
			t.Errorf("row %d = %q, want %q", i, s, want[i])
		}
	}

	e.do("GET", hhPath+"/lan-devices", nil, bearer(stranger)).want(403)

	// A browse that can't start is an empty list with the reason, not a failure.
	found, browseErr = nil, errors.New("no multicast interface")
	got = e.do("GET", hhPath+"/lan-devices", nil, bearer(tok)).want(200).json()
	if len(got["devices"].([]any)) != 0 || got["error"] != "no multicast interface" {
		t.Fatalf("got %v", got)
	}
}
