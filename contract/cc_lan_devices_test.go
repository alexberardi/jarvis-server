//go:build contract

package contract

import (
	"net/http"
	"testing"
)

// TestCCLANDevices freezes GET /api/v0/households/{household_id}/lan-devices (jarvisd-only,
// docs/SIMPLE-SETUP.md N12): what jarvisd hears over mDNS, and the browse error when it
// can't listen (an empty list, still 200).
func TestCCLANDevices(t *testing.T) {
	if !Jarvisd() {
		t.Skip("contract: LAN discovery is jarvisd-only (no legacy equivalent); set " + EnvImpl + "=jarvisd")
	}
	tg := T(t)
	u := SharedUser(t)
	tg.Get(t, CommandCenter, "/api/v0/households/"+u.HouseholdID+"/lan-devices", u.H()).Expect(http.StatusOK, Obj{
		"devices": ArrayOf(Obj{"kind": NonEmptyString, "name": String, "address": NonEmptyString, "port": Int, "service": NonEmptyString}),
		"error":   Optional(String),
	})

	// Speaker setup (landevices_speaker.go) only talks to a setup speaker jarvisd heard; any
	// other address is a 404, never a request to it.
	hh := "/api/v0/households/" + u.HouseholdID + "/lan-devices/speaker"
	tg.Get(t, CommandCenter, hh+"?address=203.0.113.9&port=8080", u.H()).ExpectStatus(http.StatusNotFound)
	tg.Get(t, CommandCenter, hh+"/status?address=203.0.113.9&port=8080", u.H()).ExpectStatus(http.StatusNotFound)
}
