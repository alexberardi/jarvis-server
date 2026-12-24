package cc

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/httpx"
	"github.com/alexberardi/jarvis-server/internal/platform/mdns"
)

// LAN discovery (docs/SIMPLE-SETUP.md N12): "Add to your home" lists what jarvisd hears on its
// own network over mDNS, to tick. jarvisd only listens; it connects to nothing it finds.

// lanKinds maps the DNS-SD types browsed to the kind the page shows.
// shortcut: _googlecast and _airplay also announce speakers and Macs as "tv"; read their TXT
// model fields if people tick the wrong thing.
var lanKinds = map[string]string{
	"_home-assistant._tcp": "home_assistant",
	"_hue._tcp":            "hue",
	"_googlecast._tcp":     "tv",
	"_airplay._tcp":        "tv",
	"_rtsp._tcp":           "camera",
	mdns.SetupServiceType:  "speaker", // a Jarvis Pi in setup mode
}

const lanBrowseWait = 4 * time.Second

func defaultLANBrowse(ctx context.Context) ([]mdns.Found, error) {
	services := make([]string, 0, len(lanKinds))
	for s := range lanKinds {
		services = append(services, s)
	}
	return mdns.Browse(ctx, services, lanBrowseWait)
}

// lanDevice is one row of GET .../lan-devices.
type lanDevice struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Service string `json:"service"`
}

// lanDevices turns announcements into rows: one per kind and address (a TV announcing both
// Cast and AirPlay is one TV), named by the TXT friendly name when there is one.
func lanDevices(found []mdns.Found) []lanDevice {
	out := []lanDevice{}
	seen := map[string]bool{}
	for _, f := range found {
		kind, ok := lanKinds[f.Service]
		if !ok || len(f.Addrs) == 0 {
			continue
		}
		if seen[kind+" "+f.Addrs[0]] {
			continue
		}
		seen[kind+" "+f.Addrs[0]] = true
		name := f.Instance
		for _, t := range f.TXT {
			if fn, ok := strings.CutPrefix(t, "fn="); ok && fn != "" {
				name = fn
			}
		}
		out = append(out, lanDevice{Kind: kind, Name: name, Address: f.Addrs[0], Port: f.Port, Service: f.Service})
	}
	return out
}

// handleLANDevices is GET /api/v0/households/{household_id}/lan-devices: members of the
// household. It takes about lanBrowseWait. A browse that can't start (no multicast, e.g.
// Docker without host networking) is an empty list with its error, not a failure.
func (m *Module) handleLANDevices(w http.ResponseWriter, r *http.Request, a provAuth) {
	if err := m.householdAccess(r.Context(), a, r.PathValue("household_id")); err != nil {
		m.writeErr(w, err)
		return
	}
	browse := m.smart.browse
	if browse == nil {
		browse = defaultLANBrowse
	}
	found, err := browse(r.Context())
	out := map[string]any{"devices": lanDevices(found)}
	if err != nil {
		out["error"] = err.Error()
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
