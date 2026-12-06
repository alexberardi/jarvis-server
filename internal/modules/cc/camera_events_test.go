package cc

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// A doorbell press (camera.ring from the camera's node, camera-link D7) tells every member:
// a household doorbell card with the camera's snapshot, which jarvisd asks the node for, and a
// high-priority household push. Without a snapshot in time the push still goes, without one.
func TestDoorbellRingPushesEveryMemberWithASnapshot(t *testing.T) {
	defer func(w time.Duration) { cameraSnapshotWait = w }(cameraSnapshotWait)
	cameraSnapshotWait = 5 * time.Second
	se := newSigEnv(t)
	tok := se.auth.addUser(5, "hh1", authn.RoleMember)
	n := se.createNode("n1", "hh1")
	se.do("POST", "/api/v0/admin/nodes/heartbeat", map[string]any{"protocols": []string{"reolink"}}, n.h()).want(200)
	c := se.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")
	se.importDevices(tok, map[string]any{"entity_id": "camera.door", "name": "Front door", "domain": "camera",
		"source": "direct", "protocol": "reolink", "cloud_id": "10.0.0.64#0"})
	c.next() // invalidate

	ring := func(at string) {
		b := signal(cameraRingKind, "camera:camera.door:ring", nil)
		delete(b["signal"].(map[string]any), "summary")
		b["data"] = map[string]any{"entity_id": "camera.door", "protocol": "reolink", "at": at, "detail": map[string]any{}}
		se.do("POST", "/api/v0/signals", b, n.h()).want(200)
	}

	ring("2026-12-06T18:00:00+00:00")
	p := payload(t, c.next())
	if p["entity_id"] != "camera.door" || p["cloud_id"] != "10.0.0.64#0" || p["protocol"] != "reolink" {
		t.Fatal("snapshot request", p)
	}
	jpeg := "\xff\xd8 a picture"
	se.do("POST", "/api/v0/camera-stream-results/"+p["request_id"].(string),
		map[string]any{"snapshot": base64.StdEncoding.EncodeToString([]byte(jpeg))}, n.h()).want(200)
	se.wait()
	items := se.items()
	if len(items) != 1 {
		t.Fatal("items", items)
	}
	it := items[0]
	if it.Category != doorbellCategory || it.Title != "Someone's at the door" || it.Summary != "Front door rang." || it.Body != "Front door rang." ||
		it.UserID != nil || it.HouseholdID != "hh1" {
		t.Fatalf("card %+v", it)
	}
	if len(it.AttachmentIDs) != 1 || it.AttachmentOwner != cameraAttachmentOwner {
		t.Fatalf("snapshot not attached: %+v", it)
	}
	se.notify.mu.Lock()
	up, push := se.notify.uploads[0], se.notify.pushes[0]
	se.notify.mu.Unlock()
	if up.body != jpeg || up.contentType != "image/jpeg" || up.household != "hh1" {
		t.Fatalf("upload %+v", up)
	}
	if push.TargetType != "household" || push.TargetID != "hh1" || push.Priority != "high" || push.Data["type"] != doorbellCategory {
		t.Fatalf("push %+v", push)
	}

	// The node doesn't answer in time: the push goes without a picture.
	cameraSnapshotWait = 100 * time.Millisecond
	ring("2026-12-06T18:01:00+00:00")
	c.next()
	se.wait()
	if items = se.items(); len(items) != 2 || len(items[1].AttachmentIDs) != 0 {
		t.Fatal("second press", items)
	}
}

// A press is never refused by the Signal rate limit (camera-link D8): the node sends one per
// press already, and the door screener needs it.
func TestDoorbellRingSkipsTheRateLimit(t *testing.T) {
	se := newSigEnv(t)
	n := se.createNode("n1", sigHH)
	for i := 0; i < signalRatePerMin; i++ {
		se.do("POST", "/api/v0/signals", signal("camera.motion", "camera:camera.door:motion", nil), n.h()).want(200)
	}
	se.do("POST", "/api/v0/signals", signal("camera.motion", "camera:camera.door:motion", nil), n.h()).want(429)
	se.do("POST", "/api/v0/signals", signal(cameraRingKind, "camera:camera.door:ring", nil), n.h()).want(200)
	se.wait()
}
