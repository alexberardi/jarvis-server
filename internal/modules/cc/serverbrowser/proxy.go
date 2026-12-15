package serverbrowser

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"time"
)

// The server's browser reaches the web only through this proxy (--proxy-server): every
// connection any of its pages, frames, popups or service workers makes is dialled here with the
// pool's Dial (jarvisd's SSRF guard), so a page can't reach the household's network or the
// server's own loopback services. Chromium's own DNS and direct connections are never used.

// shortcut: the proxy has no credentials; it is on 127.0.0.1 and reaches only what the guard
// allows (public addresses), so another local user could use it as such a proxy. Add a per-launch
// password (Fetch.authRequired) if a server ever has untrusted local users.
type proxy struct {
	ln  net.Listener
	srv *http.Server
}

// startProxy listens on a loopback port and forwards through dial.
func startProxy(dial func(ctx context.Context, network, addr string) (net.Conn, error), log *slog.Logger) (*proxy, error) {
	if log == nil {
		log = slog.Default()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	fwd := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = pr.In.URL // a forward proxy: the request names its absolute URL
			pr.Out.Host = pr.In.Host
		},
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dial,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			IdleConnTimeout:       time.Minute,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Debug("serverbrowser: proxy refused", "host", r.URL.Host, "err", err)
			http.Error(w, "blocked or unreachable", http.StatusForbidden)
		},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnel(w, r, dial, log)
			return
		}
		if !r.URL.IsAbs() || (r.URL.Scheme != "http" && r.URL.Scheme != "ws") {
			http.Error(w, "not a proxy request", http.StatusBadRequest)
			return
		}
		fwd.ServeHTTP(w, r)
	})
	p := &proxy{ln: ln, srv: &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second}}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

func (p *proxy) addr() string { return p.ln.Addr().String() }

func (p *proxy) close() { _ = p.srv.Close() }

// tunnel answers CONNECT host:port: the guarded connection, then bytes both ways.
func tunnel(w http.ResponseWriter, r *http.Request, dial func(ctx context.Context, network, addr string) (net.Conn, error), log *slog.Logger) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	up, err := dial(ctx, "tcp", r.Host)
	cancel()
	if err != nil {
		log.Debug("serverbrowser: proxy refused", "host", r.Host, "err", err)
		http.Error(w, "blocked or unreachable", http.StatusForbidden)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "no tunnel", http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		up.Close()
		down.Close()
		return
	}
	var once sync.Once
	done := func() { once.Do(func() { up.Close(); down.Close() }) }
	go func() { _, _ = io.Copy(up, buf); done() }() // buf: anything the client sent after CONNECT
	go func() { _, _ = io.Copy(down, up); done() }()
}
