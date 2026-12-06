package cc

import (
	"context"
	"testing"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// A scan's camera capabilities are kept per household camera, before any import, and a later
// scan replaces them; devices without them and failed scans store nothing (porch-feed D3).
func TestScanStoresCameraCapabilities(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(1, "hh1", authn.RoleMember)
	n := e.createNode("n1", "hh1")
	ctx := context.Background()

	scan := func(devices []any, errMsg string) {
		t.Helper()
		rid := e.do("POST", "/api/v0/nodes/n1/device-scan/request", nil, bearer(tok)).want(201).json()["id"].(string)
		body := map[string]any{"devices": devices}
		if errMsg != "" {
			body["error"] = errMsg
		}
		e.do("POST", "/api/v0/nodes/n1/device-scan/"+rid+"/results", body, n.h()).want(200)
	}
	door := func(events ...any) map[string]any {
		return map[string]any{"entity_id": "camera.door", "domain": "camera",
			"camera_capabilities": map[string]any{"doorbell": true, "talk": true, "events": events}}
	}

	scan([]any{door("ring", "person", "package"), map[string]any{"entity_id": "light.a", "domain": "light"}}, "")
	caps, err := e.m.cameraCapabilities(ctx, "hh1", "camera.door")
	if err != nil || caps["doorbell"] != true || len(caps["events"].([]any)) != 3 {
		t.Fatal(caps, err)
	}
	if caps, err := e.m.cameraCapabilities(ctx, "hh1", "light.a"); caps != nil || err != nil {
		t.Fatal("a light has camera capabilities:", caps, err)
	}
	if caps, _ := e.m.cameraCapabilities(ctx, "hh9", "camera.door"); caps != nil {
		t.Fatal("another household sees the camera:", caps)
	}

	scan([]any{door("ring")}, "")
	if caps, _ := e.m.cameraCapabilities(ctx, "hh1", "camera.door"); len(caps["events"].([]any)) != 1 {
		t.Fatal("a rescan didn't replace them:", caps)
	}
	scan([]any{door("ring", "person")}, "scan failed")
	if caps, _ := e.m.cameraCapabilities(ctx, "hh1", "camera.door"); len(caps["events"].([]any)) != 1 {
		t.Fatal("a failed scan changed them:", caps)
	}
}
