package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/queue"
)

// The sensor recorder (docs/CHART-TILES.md C2-C4): every 5 minutes jarvisd reads the sensors a
// chart tile shows through the device's node, and keeps the readings; the hourly cleanup rolls
// them up and ages them out.
const (
	readingsJob   = "cc.readings"
	readingEvery  = 5 * time.Minute
	readingsKeep  = 30 * 24 * time.Hour  // 5-minute readings, and recording after the last chart goes (C3)
	hourlyKeep    = 365 * 24 * time.Hour // hourly roll-ups (C4)
	readingsLease = 4 * time.Minute      // a slow sample must not overlap the next
	// A node's "device state changed" (C3): at most this many devices a POST, each read at most
	// once a changeReadEvery.
	devicesChangedMax = 50
	changeReadEvery   = time.Minute
)

// sensorField is a numeric field of a device: a sensor's "state", a thermostat's
// "current_temperature".
type sensorField struct{ household, device, field string }

// chartedSensors lists the fields a chart tile shows on any board. A device chart tile is
// {"type": "chart", "series": [{"device": <id>, "field": <name>}]}; boards gain them in step 3
// (device charts), so until then this finds none.
func (m *Module) chartedSensors(ctx context.Context) ([]sensorField, error) {
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT household_id, tiles FROM cc_boards WHERE tiles LIKE '%"chart"%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sensorField
	seen := map[sensorField]bool{}
	for rows.Next() {
		var hh, raw string
		if err := rows.Scan(&hh, &raw); err != nil {
			return nil, err
		}
		var tiles []struct {
			Type   string `json:"type"`
			Series []struct {
				Device string `json:"device"`
				Field  string `json:"field"`
			} `json:"series"`
		}
		if json.Unmarshal([]byte(raw), &tiles) != nil {
			continue
		}
		for _, t := range tiles {
			if t.Type != "chart" {
				continue
			}
			for _, s := range t.Series {
				f := sensorField{hh, s.Device, s.Field}
				if f.field == "" {
					f.field = "state"
				}
				if f.device != "" && !seen[f] {
					seen[f] = true
					out = append(out, f)
				}
			}
		}
	}
	return out, rows.Err()
}

func (m *Module) runReadings(ctx context.Context, _ queue.Job) ([]byte, error) {
	return nil, m.sampleReadings(ctx, m.now())
}

// sampleReadings records one reading for every recorded field at the 5-minute tick now falls in.
// A field that can't be read gets a NULL reading: a gap, never a made-up value (C3).
func (m *Module) sampleReadings(ctx context.Context, now time.Time) error {
	charted, err := m.chartedSensors(ctx)
	if err != nil {
		return err
	}
	for _, f := range charted {
		// A chart can name a device that has since gone, or (a hand-written board) another
		// household's: only the board's household's existing devices are recorded.
		if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT INTO cc_recorded_sensors (device_id, field, last_charted_at)
			SELECT id, ?, ? FROM cc_devices WHERE id = ? AND household_id = ?
			ON CONFLICT (device_id, field) DO UPDATE SET last_charted_at = excluded.last_charted_at`,
			f.field, dbTime(now), f.device, f.household); err != nil {
			return err
		}
	}

	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT r.device_id, r.field, d.household_id
		FROM cc_recorded_sensors r JOIN cc_devices d ON d.id = r.device_id
		WHERE r.last_charted_at >= ? ORDER BY r.device_id, r.field`, dbTime(now.Add(-readingsKeep)))
	if err != nil {
		return err
	}
	byDevice := map[string][]string{}
	household := map[string]string{}
	var order []string
	for rows.Next() {
		var id, field, hh string
		if err := rows.Scan(&id, &field, &hh); err != nil {
			rows.Close()
			return err
		}
		if _, ok := byDevice[id]; !ok {
			order = append(order, id)
		}
		byDevice[id] = append(byDevice[id], field)
		household[id] = hh
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	at := now.Truncate(readingEvery).UnixMilli()
	for _, id := range order {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		state := m.sensorState(ctx, household[id], id) // one read per device, however many fields
		for _, field := range byDevice[id] {
			if err := m.recordReading(ctx, id, field, at, state); err != nil {
				return err
			}
		}
	}
	return nil
}

// sensorState is a device's current state, or nil when it can't be read (node offline, an
// error from the provider).
func (m *Module) sensorState(ctx context.Context, hh, id string) map[string]any {
	d, err := m.device(ctx, hh, id)
	if err != nil {
		return nil
	}
	res, _, ok, err := m.readDeviceState(ctx, hh, d)
	if err != nil || !ok || res["error"] != nil {
		return nil
	}
	state, _ := res["state"].(map[string]any)
	return state
}

func (m *Module) recordReading(ctx context.Context, id, field string, at int64, state map[string]any) error {
	var value any // NULL: a gap
	if v, ok := readingValue(state[field]); ok {
		value = v
	}
	if _, err := m.deps.DB.Write.ExecContext(ctx, `INSERT OR REPLACE INTO cc_readings (device_id, field, at, value) VALUES (?, ?, ?, ?)`,
		id, field, at, value); err != nil {
		return err
	}
	if unit := readingUnit(state, field); unit != "" {
		_, err := m.deps.DB.Write.ExecContext(ctx, `UPDATE cc_recorded_sensors SET unit = ? WHERE device_id = ? AND field = ?`, unit, id, field)
		return err
	}
	return nil
}

// readingValue is a field's number: a JSON number or a numeric string ("21.5"). Anything else
// ("unavailable", "on", missing) isn't a reading.
func readingValue(v any) (float64, bool) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case int64:
		f = float64(x)
	case json.Number:
		var err error
		if f, err = x.Float64(); err != nil {
			return 0, false
		}
	case string:
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(x), 64); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// readingUnit is the unit a provider gives with the state, under the names providers use.
func readingUnit(state map[string]any, field string) string {
	keys := []string{field + "_unit", "unit_of_measurement", "unit"}
	if strings.Contains(field, "temperature") {
		keys = append(keys, "temperature_unit")
	}
	for _, k := range keys {
		if s, ok := state[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// cleanupReadings rolls finished hours up into hourly average, min and max, then ages out
// 5-minute readings after 30 days, roll-ups after a year, and stops recording a field 30 days
// after the last chart showing it went (C3, C4). It runs on the hourly cleanup trigger.
func (m *Module) cleanupReadings(ctx context.Context, now time.Time) error {
	const hour = int64(time.Hour / time.Millisecond)
	floor := func(t time.Time) int64 { return t.UnixMilli() / hour * hour }
	keepFrom := floor(now.Add(-readingsKeep)) + hour // the oldest hour whose readings are all still kept
	done := floor(now)                               // hours before this one are finished

	// Recompute from the newest roll-up on, so an hour that was rolled up is redone when a
	// reading arrives late, and a run missed while jarvisd was down is caught up.
	var last sql.NullInt64
	if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT MAX(hour) FROM cc_readings_hourly`).Scan(&last); err != nil {
		return err
	}
	from := keepFrom
	if last.Valid && last.Int64 > from {
		from = last.Int64
	}
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`INSERT OR REPLACE INTO cc_readings_hourly (device_id, field, hour, avg, min, max)
			SELECT device_id, field, at / ? * ? AS h, AVG(value), MIN(value), MAX(value)
			FROM cc_readings WHERE value IS NOT NULL AND at >= ? AND at < ?
			GROUP BY device_id, field, h`, []any{hour, hour, from, done}},
		{`DELETE FROM cc_readings WHERE at < ?`, []any{keepFrom}},
		{`DELETE FROM cc_readings_hourly WHERE hour < ?`, []any{floor(now.Add(-hourlyKeep))}},
		{`DELETE FROM cc_recorded_sensors WHERE last_charted_at < ?`, []any{dbTime(now.Add(-readingsKeep))}},
	} {
		if _, err := m.deps.DB.Write.ExecContext(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	return nil
}

// handleNodeDeviceStateChanged is POST /node/device-state-changed {entity_ids}: 204. A package
// on the node said these devices changed (the SDK's device_state_changed); the ones a chart
// records, in the node's own household, are read and recorded at once.
func (m *Module) handleNodeDeviceStateChanged(w http.ResponseWriter, r *http.Request, n *nodeCtx) {
	b, _, ok := readBody(w, r, false)
	if !ok {
		return
	}
	ids, _ := b.strList("entity_ids")
	if len(ids) > devicesChangedMax {
		b.fail("entity_ids", "List should have at most 50 items")
	}
	if !b.done(w) {
		return
	}
	if n.HouseholdID != "" && len(ids) > 0 {
		hh := n.HouseholdID
		m.background("device state changed", func() {
			ctx, cancel := context.WithTimeout(context.Background(), readingsLease)
			defer cancel()
			if err := m.recordChanged(ctx, hh, ids, m.now()); err != nil {
				m.deps.Log.Warn("cc: recording a changed device", "err", err)
			}
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// recordChanged reads and records, at now, the changed devices of household hh that a chart
// records. Readings land at the moment of the change, between the 5-minute ticks.
func (m *Module) recordChanged(ctx context.Context, hh string, entityIDs []string, now time.Time) error {
	args := []any{hh, dbTime(now.Add(-readingsKeep))}
	for _, e := range entityIDs {
		args = append(args, e)
	}
	rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT r.device_id, r.field
		FROM cc_recorded_sensors r JOIN cc_devices d ON d.id = r.device_id
		WHERE d.household_id = ? AND r.last_charted_at >= ? AND d.entity_id IN (?`+strings.Repeat(", ?", len(entityIDs)-1)+`)
		ORDER BY r.device_id, r.field`, args...)
	if err != nil {
		return err
	}
	byDevice := map[string][]string{}
	var order []string
	for rows.Next() {
		var id, field string
		if err := rows.Scan(&id, &field); err != nil {
			rows.Close()
			return err
		}
		if _, ok := byDevice[id]; !ok {
			order = append(order, id)
		}
		byDevice[id] = append(byDevice[id], field)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range order {
		if last, ok := m.changeReads.Load(id); ok && now.Sub(last.(time.Time)) < changeReadEvery {
			continue
		}
		m.changeReads.Store(id, now)
		state := m.sensorState(ctx, hh, id)
		for _, field := range byDevice[id] {
			if err := m.recordReading(ctx, id, field, now.UnixMilli(), state); err != nil {
				return err
			}
		}
	}
	return nil
}
