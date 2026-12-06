package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// storeCameraCapabilities keeps the camera_capabilities of every camera in a device-scan
// result for the scan's household (porch-feed D3). Devices without them are left alone.
func (m *Module) storeCameraCapabilities(ctx context.Context, scanID string, devices []any) error {
	var hh string
	if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT household_id FROM cc_device_scan_requests WHERE id = ?`, scanID).Scan(&hh); err != nil {
		return err
	}
	now := dbTime(m.now())
	for _, e := range devices {
		d, _ := e.(map[string]any)
		eid, _ := d["entity_id"].(string)
		caps, ok := d["camera_capabilities"].(map[string]any)
		if eid == "" || !ok {
			continue
		}
		raw, err := json.Marshal(caps)
		if err != nil {
			return err
		}
		if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_camera_capabilities (household_id, entity_id, capabilities, updated_at)
			VALUES (?, ?, ?, ?) ON CONFLICT (household_id, entity_id) DO UPDATE SET capabilities = excluded.capabilities,
			updated_at = excluded.updated_at`, hh, eid, string(raw), now); err != nil {
			return err
		}
	}
	return nil
}

// cameraCapabilities is what the household's camera entityID last reported it can do, or nil
// when no scan has reported it (not a camera, or a package without IJarvisCamera).
func (m *Module) cameraCapabilities(ctx context.Context, hh, entityID string) (map[string]any, error) {
	var raw string
	err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT capabilities FROM cc_camera_capabilities
		WHERE household_id = ? AND entity_id = ?`, hh, entityID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var caps map[string]any
	return caps, json.Unmarshal([]byte(raw), &caps)
}
