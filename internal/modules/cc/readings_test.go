package cc

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// readingsEnv is a household with a node that owns three sensors, and a board charting two of
// them (the thermostat twice: its temperature and its humidity) plus a device that's gone.
func readingsEnv(t *testing.T) (e *env, c *mqttClient, n testNode, ids map[string]string) {
	stateWait = 300 * time.Millisecond
	t.Cleanup(func() { stateWait = 10 * time.Second })
	e = newEnv(t)
	tok := e.auth.addUser(1, "hh1", authn.RoleMember)
	n = e.createNode("n1", "hh1")
	c = e.dialNode(n)
	c.subscribe("jarvis/nodes/n1/#")
	e.importDevices(tok,
		map[string]any{"entity_id": "sensor.bedroom", "name": "Bedroom temperature", "domain": "sensor"},
		map[string]any{"entity_id": "climate.hall", "name": "Hall", "domain": "climate"},
		map[string]any{"entity_id": "sensor.unused", "name": "Unused", "domain": "sensor"},
	)
	c.next() // invalidate
	ids = map[string]string{}
	for _, ent := range []string{"sensor.bedroom", "climate.hall", "sensor.unused"} {
		ids[ent] = e.deviceByEntity(tok, ent)["id"].(string)
	}
	tiles, _ := json.Marshal([]map[string]any{
		{"type": "device", "size": "small", "ref": ids["sensor.unused"]},
		{"type": "chart", "size": "wide", "series": []map[string]any{
			{"device": ids["sensor.bedroom"]},
			{"device": ids["climate.hall"], "field": "current_temperature"},
			{"device": "dev_gone"},
		}},
		{"type": "chart", "size": "large", "series": []map[string]any{
			{"device": ids["climate.hall"], "field": "humidity"},
			{"device": ids["sensor.bedroom"]}, // charted twice: recorded once
		}},
	})
	e.d.Write.Exec(`INSERT INTO cc_boards (id, household_id, owner_user_id, kind, name, visibility, tiles, created_at, updated_at)
		VALUES ('brd_1', 'hh1', 1, 'custom', 'Climate', 'household', ?, ?, ?)`, string(tiles), dbTime(e.now), dbTime(e.now))
	return e, c, n, ids
}

// sample runs one sampling pass, answering each state request the node gets with answer
// (keyed by entity id); an entity missing from answer is left unanswered (a timeout).
func sample(t *testing.T, e *env, c *mqttClient, n testNode, now time.Time, answer map[string]map[string]any) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- e.m.sampleReadings(context.Background(), now) }()
	for range 2 { // two devices are recorded: the bedroom sensor and the thermostat
		pk := c.next()
		p := payload(t, pk)
		if pk.TopicName != "jarvis/nodes/n1/device-state" {
			t.Fatalf("topic %s", pk.TopicName)
		}
		if a, ok := answer[p["entity_id"].(string)]; ok {
			e.do("POST", "/api/v0/device-state-results/"+p["request_id"].(string), a, n.h()).want(200)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// readingsAt is every recorded value at one tick, keyed "entity/field"; a gap reads as nil.
func readingsAt(t *testing.T, e *env, ids map[string]string, at time.Time) map[string]any {
	t.Helper()
	entity := map[string]string{}
	for ent, id := range ids {
		entity[id] = ent
	}
	rows, err := e.d.Read.Query(`SELECT device_id, field, value FROM cc_readings WHERE at = ?`, at.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var id, field string
		var v sql.NullFloat64
		if err := rows.Scan(&id, &field, &v); err != nil {
			t.Fatal(err)
		}
		if v.Valid {
			out[entity[id]+"/"+field] = v.Float64
		} else {
			out[entity[id]+"/"+field] = nil
		}
	}
	return out
}

func TestReadingsSampleChartedSensors(t *testing.T) {
	e, c, n, ids := readingsEnv(t)
	now := time.Date(2026, 12, 15, 21, 42, 17, 0, time.UTC)
	tick := time.Date(2026, 12, 15, 21, 40, 0, 0, time.UTC)

	sample(t, e, c, n, now, map[string]map[string]any{
		"sensor.bedroom": {"state": map[string]any{"state": "21.5", "unit_of_measurement": "°C"}},
		"climate.hall":   {"state": map[string]any{"current_temperature": 68, "humidity": "unknown", "temperature_unit": "F"}},
	})
	got := readingsAt(t, e, ids, tick)
	want := map[string]any{"sensor.bedroom/state": 21.5, "climate.hall/current_temperature": 68.0, "climate.hall/humidity": nil}
	if len(got) != len(want) {
		t.Fatalf("readings = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v, want %v (all: %v)", k, got[k], v, got)
		}
	}
	units := map[string]string{}
	rows, _ := e.d.Read.Query(`SELECT field, COALESCE(unit, '') FROM cc_recorded_sensors`)
	for rows.Next() {
		var f, u string
		rows.Scan(&f, &u)
		units[f] = u
	}
	rows.Close()
	if units["state"] != "°C" || units["current_temperature"] != "F" || units["humidity"] != "" || len(units) != 3 {
		t.Fatalf("recorded = %v (the unused sensor and the gone device are not recorded)", units)
	}

	// Next tick: the bedroom sensor's node reports an error and the thermostat doesn't answer.
	// Both are gaps, never the last value carried forward.
	sample(t, e, c, n, now.Add(readingEvery), map[string]map[string]any{
		"sensor.bedroom": {"error": "Sensor unavailable"},
	})
	got = readingsAt(t, e, ids, tick.Add(readingEvery))
	if len(got) != 3 || got["sensor.bedroom/state"] != nil || got["climate.hall/current_temperature"] != nil || got["climate.hall/humidity"] != nil {
		t.Fatalf("gaps = %v", got)
	}
	// The unit seen earlier stays.
	var unit string
	e.d.Read.QueryRow(`SELECT unit FROM cc_recorded_sensors WHERE field = 'state'`).Scan(&unit)
	if unit != "°C" {
		t.Fatalf("unit = %q", unit)
	}
}

func TestReadingsRollupRetentionAndDelete(t *testing.T) {
	e, _, _, ids := readingsEnv(t)
	bed := ids["sensor.bedroom"]
	now := time.Date(2026, 12, 15, 21, 42, 0, 0, time.UTC)
	ins := func(at time.Time, v any) {
		t.Helper()
		if _, err := e.d.Write.Exec(`INSERT INTO cc_readings (device_id, field, at, value) VALUES (?, 'state', ?, ?)`, bed, at.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	e.d.Write.Exec(`INSERT INTO cc_recorded_sensors (device_id, field, last_charted_at) VALUES (?, 'state', ?)`, bed, dbTime(now))
	h20 := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	ins(h20, 20.0)
	ins(h20.Add(5*time.Minute), 22.0)
	ins(h20.Add(10*time.Minute), nil) // a gap counts for nothing
	ins(h20.Add(15*time.Minute), 24.0)
	ins(now.Truncate(time.Hour).Add(5*time.Minute), 30.0) // this hour isn't finished: not rolled up
	old := now.Add(-readingsKeep - 2*time.Hour)
	ins(old, 10.0) // past 30 days: deleted
	e.d.Write.Exec(`INSERT INTO cc_readings_hourly (device_id, field, hour, avg, min, max) VALUES (?, 'state', ?, 1, 1, 1), (?, 'state', ?, 2, 2, 2)`,
		bed, now.Add(-hourlyKeep-2*time.Hour).Truncate(time.Hour).UnixMilli(), // past a year: deleted
		bed, now.Add(-200*24*time.Hour).Truncate(time.Hour).UnixMilli()) // kept
	// The thermostat's chart went 31 days ago: it stops being recorded.
	e.d.Write.Exec(`INSERT INTO cc_recorded_sensors (device_id, field, last_charted_at) VALUES (?, 'humidity', ?)`,
		ids["climate.hall"], dbTime(now.Add(-31*24*time.Hour)))

	if err := e.m.cleanupReadings(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	var avg, lo, hi float64
	if err := e.d.Read.QueryRow(`SELECT avg, min, max FROM cc_readings_hourly WHERE device_id = ? AND hour = ?`, bed, h20.UnixMilli()).Scan(&avg, &lo, &hi); err != nil {
		t.Fatal(err)
	}
	if avg != 22 || lo != 20 || hi != 24 {
		t.Fatalf("20:00 = avg %v min %v max %v", avg, lo, hi)
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := e.d.Read.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT COUNT(*) FROM cc_readings_hourly WHERE hour = ?`, now.Truncate(time.Hour).UnixMilli()); n != 0 {
		t.Fatal("the unfinished hour was rolled up")
	}
	if n := count(`SELECT COUNT(*) FROM cc_readings_hourly`); n != 2 {
		t.Fatalf("hourly rows = %d, want 20:00 and the 200-day-old one", n)
	}
	if n := count(`SELECT COUNT(*) FROM cc_readings WHERE at = ?`, old.UnixMilli()); n != 0 {
		t.Fatal("a 30-day-old reading was kept")
	}
	if n := count(`SELECT COUNT(*) FROM cc_recorded_sensors`); n != 1 {
		t.Fatalf("recorded = %d, want only the bedroom sensor", n)
	}

	// A reading that arrives late for a rolled-up hour is counted on the next run.
	ins(h20.Add(20*time.Minute), 34.0)
	if err := e.m.cleanupReadings(context.Background(), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.d.Read.QueryRow(`SELECT avg, max FROM cc_readings_hourly WHERE device_id = ? AND hour = ?`, bed, h20.UnixMilli()).Scan(&avg, &hi)
	if avg != 25 || hi != 34 {
		t.Fatalf("20:00 redone = avg %v max %v", avg, hi)
	}

	// The device's history goes with the device.
	if _, err := e.d.Write.Exec(`DELETE FROM cc_devices WHERE id = ?`, bed); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"cc_readings", "cc_readings_hourly", "cc_recorded_sensors"} {
		if n := count(`SELECT COUNT(*) FROM `+table+` WHERE device_id = ?`, bed); n != 0 {
			t.Fatalf("%s kept %d rows of a deleted device", table, n)
		}
	}
}

func TestReadingsOnDeviceStateChanged(t *testing.T) {
	e, c, n, ids := readingsEnv(t)
	bed := ids["sensor.bedroom"]
	now := time.Date(2026, 12, 15, 21, 42, 17, 0, time.UTC)
	e.d.Write.Exec(`INSERT INTO cc_recorded_sensors (device_id, field, last_charted_at) VALUES (?, 'state', ?)`, bed, dbTime(now))
	changed := func(at time.Time, hh string, entities ...string) chan error {
		done := make(chan error, 1)
		go func() { done <- e.m.recordChanged(context.Background(), hh, entities, at) }()
		return done
	}
	value := func(at time.Time) (float64, bool) {
		var v sql.NullFloat64
		err := e.d.Read.QueryRow(`SELECT value FROM cc_readings WHERE device_id = ? AND at = ?`, bed, at.UnixMilli()).Scan(&v)
		return v.Float64, err == nil
	}

	// Recorded: read at once and stored at the moment of the change. Not recorded (the unused
	// sensor) or unknown: nothing asked.
	done := changed(now, "hh1", "sensor.unused", "sensor.bedroom", "sensor.nope")
	p := payload(t, c.next())
	if p["entity_id"] != "sensor.bedroom" {
		t.Fatalf("asked %v", p)
	}
	e.do("POST", "/api/v0/device-state-results/"+p["request_id"].(string), map[string]any{"state": map[string]any{"state": 23.25}}, n.h()).want(200)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if v, ok := value(now); !ok || v != 23.25 {
		t.Fatalf("reading = %v %v", v, ok)
	}

	// Within a minute: not read again (an unanswered read would store a gap at that time).
	if err := <-changed(now.Add(30*time.Second), "hh1", "sensor.bedroom"); err != nil {
		t.Fatal(err)
	}
	if _, ok := value(now.Add(30 * time.Second)); ok {
		t.Fatal("read again within a minute")
	}
	// Another household's node naming the same entity: nothing.
	if err := <-changed(now.Add(2*time.Minute), "hh2", "sensor.bedroom"); err != nil {
		t.Fatal(err)
	}
	if _, ok := value(now.Add(2 * time.Minute)); ok {
		t.Fatal("another household's change was recorded")
	}
	// A minute on: read again.
	done = changed(now.Add(61*time.Second), "hh1", "sensor.bedroom")
	p = payload(t, c.next())
	e.do("POST", "/api/v0/device-state-results/"+p["request_id"].(string), map[string]any{"state": map[string]any{"state": "23.5"}}, n.h()).want(200)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if v, ok := value(now.Add(61 * time.Second)); !ok || v != 23.5 {
		t.Fatalf("second reading = %v %v", v, ok)
	}

	// The route: the node key, a list of at most 50.
	e.do("POST", "/api/v0/node/device-state-changed", map[string]any{"entity_ids": []any{}}, n.h()).want(204)
	e.do("POST", "/api/v0/node/device-state-changed", map[string]any{"entity_ids": "sensor.bedroom"}, n.h()).want(400)
	many := make([]any, 51)
	for i := range many {
		many[i] = "sensor.x"
	}
	e.do("POST", "/api/v0/node/device-state-changed", map[string]any{"entity_ids": many}, n.h()).want(400)
	e.do("POST", "/api/v0/node/device-state-changed", map[string]any{"entity_ids": []any{"sensor.bedroom"}}, nil).want(400) // no node key, as every /node route
}
