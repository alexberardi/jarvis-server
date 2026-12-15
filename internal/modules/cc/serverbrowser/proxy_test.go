package serverbrowser

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// guardedDial lets only allowed through, as the ssrf dialer does for public addresses.
func guardedDial(allowed string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != allowed {
			return nil, errors.New("URL points to a private or disallowed host")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

func TestProxyForwardsOnlyWhatTheGuardAllows(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "public page") }))
	defer ok.Close()
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the guard let a request reach a blocked address")
	}))
	defer internal.Close()
	okURL, _ := url.Parse(ok.URL)

	p, err := startProxy(guardedDial(okURL.Host), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	proxyURL, _ := url.Parse("http://" + p.addr())
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	res, err := c.Get(ok.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(body) != "public page" {
		t.Fatalf("allowed: %d %q", res.StatusCode, body)
	}

	res, err = c.Get(internal.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked plain request: status %d, want 403", res.StatusCode)
	}

	// HTTPS goes through CONNECT: a blocked address never gets a tunnel.
	for _, target := range []string{strings.TrimPrefix(internal.URL, "http://"), okURL.Host} {
		conn, err := net.Dial("tcp", p.addr())
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := http.StatusOK
		if target != okURL.Host {
			want = http.StatusForbidden
		}
		if res.StatusCode != want {
			t.Fatalf("CONNECT %s: status %d, want %d", target, res.StatusCode, want)
		}
	}
}

func TestProxyListensOnLoopbackOnly(t *testing.T) {
	p, err := startProxy(guardedDial(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	host, _, _ := net.SplitHostPort(p.addr())
	if host != "127.0.0.1" {
		t.Fatalf("proxy listens on %s", p.addr())
	}
}
