package mdns

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

func TestBrowseCollectsDistinctInstancesPerService(t *testing.T) {
	old := browseOne
	t.Cleanup(func() { browseOne = old })
	browseOne = func(ctx context.Context, svc string, ch chan *zeroconf.ServiceEntry) error {
		if svc == "_hue._tcp" {
			e := &zeroconf.ServiceEntry{HostName: "hue.local.", Port: 443, AddrIPv4: []net.IP{net.IPv4(192, 168, 1, 20)}}
			e.Instance = `Philips Hue\ -\ 1A2B`
			ch <- e
			ch <- e // a repeat announcement is one device
		}
		<-ctx.Done()
		close(ch)
		return nil
	}
	got, err := Browse(context.Background(), []string{"_hue._tcp", "_rtsp._tcp"}, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Instance != "Philips Hue - 1A2B" || got[0].Addrs[0] != "192.168.1.20" || got[0].Port != 443 || got[0].Service != "_hue._tcp" {
		t.Fatalf("got %+v", got)
	}
}

func TestBrowseReportsAFailureOnlyWhenNothingWasFound(t *testing.T) {
	old := browseOne
	t.Cleanup(func() { browseOne = old })
	browseOne = func(context.Context, string, chan *zeroconf.ServiceEntry) error { return errors.New("no multicast") }
	start := time.Now()
	if _, err := Browse(context.Background(), []string{"_hue._tcp"}, 5*time.Second); err == nil {
		t.Fatal("want the browse error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("a failed browse should end at once, not wait out the window")
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{
		`Alexander\226\128\153s\ MacBook\ Pro`: "Alexander’s MacBook Pro",
		`Philips Hue\ -\ 1A2B`:                 "Philips Hue - 1A2B",
		`a\.b\\c`:                              `a.b\c`,
		`trailing\`:                            "trailing",
		`short\12`:                             "short12", // not three digits: a plain escape
		`big\999`:                              "big999",  // over 255: not a byte
	} {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
	if got := found("_airplay._tcp", &zeroconf.ServiceEntry{ServiceRecord: zeroconf.ServiceRecord{Instance: `Jarvis\226\128\153s\ Mac\ mini`}}); got.Instance != "Jarvis’s Mac mini" {
		t.Errorf("found Instance = %q", got.Instance)
	}
}
