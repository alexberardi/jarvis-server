package netaddr

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/alexberardi/jarvis-server/internal/platform/config"
	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
)

// Node-facing URLs for provisioning. The mobile app hands a new node the server URLs it used
// itself, but a phone can reach the server through a loopback tunnel (USB `adb reverse`), so
// "its" URLs are http://localhost:7703 — which, on the node, is the node. Found live
// 2026-10-09: the node registered against itself, got connection refused and fell back to AP
// mode until it was re-provisioned. POST /provisioning/token therefore also answers with the
// URLs a node on the LAN should use, and the app prefers them (additive: legacy clients ignore
// the fields, and an app talking to the legacy server falls back to its own URLs).

// ServerURLs returns the command-center and config-service base URLs a node or phone on the
// LAN should use, derived from the request the phone made to this server:
//
//   - a non-loopback Host is reachable from the LAN as it is, so the command-center URL is the
//     one the phone used (scheme + Host, plus the mount prefix when it came in under the
//     config port's /cc). The config URL swaps in the config port when Host names a port;
//     without one the phone came through a proxy or tunnel that only it knows, so the config
//     URL is left out.
//   - a loopback Host (localhost, 127.0.0.0/8, ::1, or an unspecified address) is useless to a
//     node, so both URLs use this host's LAN address (lan) and the listeners' ports (in
//     single-port mode, the config port and cc's prefix).
//   - through the admin web app's gateway (in-process, GatewayPrefixHeader set) Host is the
//     admin listener, which serves no node routes (#127: the speaker registered there and got
//     401), so the URLs use the listeners' ports on Host; when Host names no port, cc is on the
//     LAN address and the config URL is left out; a loopback Host is handled as below.
//
// Either is "" when it can't be determined, and the caller omits it.
func ServerURLs(r *http.Request, cfg config.Config, lan func() string) (ccURL, configURL string) {
	host, port := splitHost(r.Host)
	if host == "" {
		return "", ""
	}
	if r.Header.Get(httpx.GatewayPrefixHeader) != "" && !isLoopbackHost(host) {
		if port != "" {
			return listenerURLs(host, cfg)
		}
		// Behind a proxy only the phone knows: cc on the LAN for a node; the config URL stays
		// unknown, as below (sign-in's QR then leaves the phone's own server alone).
		if lan != nil {
			if addr := lan(); addr != "" {
				ccURL, _ = listenerURLs(addr, cfg)
			}
		}
		return ccURL, ""
	}
	if !isLoopbackHost(host) {
		scheme := "http"
		if r.TLS != nil || (loopbackRemote(r) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")) {
			scheme = "https"
		}
		ccURL = scheme + "://" + r.Host + httpx.MountPrefix(r)
		if port != "" {
			configURL = scheme + "://" + net.JoinHostPort(host, strconv.Itoa(listenerPort(cfg, config.ListenerConfig)))
		}
		return ccURL, configURL
	}
	addr := ""
	if lan != nil {
		addr = lan()
	}
	if addr == "" {
		return "", ""
	}
	return listenerURLs(addr, cfg)
}

// listenerURLs is the cc and config listeners' plain-http URLs on addr (in single-port mode,
// the config port and cc's prefix).
func listenerURLs(addr string, cfg config.Config) (ccURL, configURL string) {
	configURL = "http://" + net.JoinHostPort(addr, strconv.Itoa(listenerPort(cfg, config.ListenerConfig)))
	if cfg.SinglePort {
		return configURL + config.Paths[config.ListenerCC], configURL
	}
	return "http://" + net.JoinHostPort(addr, strconv.Itoa(listenerPort(cfg, config.ListenerCC))), configURL
}

// splitHost splits a Host header into its host (lower case, no brackets or trailing dot) and
// port ("" when it names none).
func splitHost(h string) (host, port string) {
	h = strings.TrimSpace(h)
	if hh, p, err := net.SplitHostPort(h); err == nil {
		h, port = hh, p
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.TrimSuffix(strings.ToLower(h), "."), port
}

// isLoopbackHost reports whether a Host names this machine only: localhost (and *.localhost),
// a loopback IP, or an unspecified one.
func isLoopbackHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsUnspecified()
}

// loopbackRemote reports whether the peer is on this machine (a local reverse proxy or tunnel,
// whose X-Forwarded-Proto may be believed).
func loopbackRemote(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// listenerPort is cfg's port for a listener, or its default.
func listenerPort(cfg config.Config, listener string) int {
	if p, ok := cfg.Ports[listener]; ok && p != 0 {
		return p
	}
	return config.DefaultPorts[listener]
}
