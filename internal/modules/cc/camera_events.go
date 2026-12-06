package cc

import (
	"bytes"
	"context"
	"encoding/base64"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
)

// Camera events (docs/cc/camera-link.md D7, D8): a camera package's watch_events() reaches
// jarvisd as camera.<kind> Signals from the node that runs it. jarvisd reacts to the kind, never
// to a vendor.

const (
	cameraRingKind = "camera.ring"
	// doorbellCategory is the inbox category (and push type) of a doorbell press.
	doorbellCategory = "doorbell"
	// cameraAttachmentOwner owns the snapshots attached to doorbell cards.
	cameraAttachmentOwner = "camera"
)

// cameraSnapshotWait is how long a press waits for the camera's picture before the push goes
// without one: the person is at the door now. A variable so tests can shorten it.
var cameraSnapshotWait = 3 * time.Second

func (m *Module) registerCameraReactions() {
	m.registerReaction(cameraRingKind, reaction{name: "doorbell_push", run: m.reactDoorbellRing, dedup: func(rc reactionCtx) string {
		f := rc.facts()
		return "doorbell:" + rc.HouseholdID + ":" + factString(f, "entity_id") + ":" + factString(f, "at")
	}})
}

// reactDoorbellRing tells every member of the household that someone rang: an inbox card with
// the camera's snapshot when the node sends one in time, and a high-priority push linking to it.
func (m *Module) reactDoorbellRing(ctx context.Context, rc reactionCtx) string {
	entity := factString(rc.facts(), "entity_id")
	if entity == "" {
		return "skipped: no entity_id"
	}
	name, devID := "The doorbell", ""
	var dev *deviceRow
	if devs, err := m.queryDevices(ctx, `d.household_id = ? AND d.entity_id = ?`, rc.HouseholdID, entity); err == nil && len(devs) > 0 {
		dev = devs[0]
		name, devID = dev.name, dev.id
	}
	in := notifications.NewInboxItem{
		HouseholdID: rc.HouseholdID, Title: "Someone's at the door", Summary: name + " rang.", Body: name + " rang.", Category: doorbellCategory,
		Metadata: map[string]any{"entity_id": entity, "device_id": devID},
	}
	if dev != nil && rc.NodeID != "" {
		if id := m.cameraSnapshotAttachment(ctx, rc.NodeID, dev); id != "" {
			in.AttachmentIDs, in.AttachmentOwner = []string{id}, cameraAttachmentOwner
		}
	}
	id, err := m.postInboxItemWith(ctx, in, true, "household")
	if err != nil || id == "" {
		return "failed"
	}
	if len(in.AttachmentIDs) == 0 {
		return "sent without a snapshot"
	}
	return "sent"
}

// cameraSnapshotAttachment asks the camera's node for a picture (camera-snapshot; the answer
// is {"snapshot": base64 JPEG | null}) and stores it as an inbox attachment: its id, or "" when
// there is none in time.
func (m *Module) cameraSnapshotAttachment(ctx context.Context, nodeID string, d *deviceRow) string {
	up, ok := m.Notify.(inboxAttacher)
	if !ok || !m.bus.Available() {
		return ""
	}
	rid := uuid4()
	req := map[string]any{
		"request_id": rid, "entity_id": d.entityID, "domain": "camera", "name": d.name,
		"protocol": nullable(d.protocol), "source": d.sourceOr(), "cloud_id": nullable(d.cloudID),
		"model": nullable(d.model), "local_ip": nullable(d.localIP), "mac_address": nullable(d.mac),
	}
	res, ok := m.awaitNode(ctx, nodeID, rid, cameraSnapshotWait, func() error {
		return m.bus.Publish(nodeID, "camera-snapshot", req)
	})
	if !ok {
		m.deps.Log.Info("camera: no snapshot in time", "device", d.id, "node", nodeID)
		return ""
	}
	b64, _ := res["snapshot"].(string)
	if b64 == "" {
		return ""
	}
	jpeg, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		m.deps.Log.Warn("camera: snapshot not base64", "device", d.id)
		return ""
	}
	a, err := up.UploadInboxAttachment(ctx, cameraAttachmentOwner, d.householdID, "image/jpeg", bytes.NewReader(jpeg))
	if err != nil {
		m.deps.Log.Warn("camera: snapshot not stored", "device", d.id, "err", err)
		return ""
	}
	return a.ID
}
