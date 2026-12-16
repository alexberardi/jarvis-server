package cc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alexberardi/jarvis-server/internal/platform/authn"
)

// seedChartSensors adds sensors to seedBoardCatalog's household, with the units the recorder
// has seen, and a sensor in another household.
func seedChartSensors(t *testing.T, e *env) {
	t.Helper()
	seedBoardCatalog(t, e)
	for _, q := range []string{
		`INSERT INTO cc_devices (id, household_id, room_id, entity_id, name, domain) VALUES
			('d-temp', 'hh-boards', 'rm-bed', 'sensor.bed_temp', 'Bedroom temperature', 'sensor'),
			('d-hum', 'hh-boards', 'rm-bed', 'sensor.bed_hum', 'Bedroom humidity', 'sensor'),
			('d-therm', 'hh-boards', NULL, 'climate.hall', 'Hall', 'climate'),
			('d-their-temp', 'hh-other', NULL, 'sensor.their_temp', 'Garage', 'sensor')`,
		`INSERT INTO cc_recorded_sensors (device_id, field, unit, last_charted_at) VALUES
			('d-temp', 'state', '°F', '2026-12-15 00:00:00'), ('d-hum', 'state', '%', '2026-12-15 00:00:00'),
			('d-therm', 'current_temperature', '°F', '2026-12-15 00:00:00'),
			('d-their-temp', 'state', '°F', '2026-12-15 00:00:00')`,
	} {
		if _, err := e.d.Write.ExecContext(context.Background(), q); err != nil {
			t.Fatal(q, err)
		}
	}
}

func TestBoardChartDocument(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedChartSensors(t, e)
	chart := map[string]any{"chart": "line", "range": "7d", "size": "large", "title": "Temperatures",
		"series": []any{map[string]any{"sensor": "bedroom temperature"}, map[string]any{"sensor": "Hall"}}}
	r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "Climate", "tiles": []any{chart}}, bearer(tok)).want(200).json()
	if r["ok"] != true {
		t.Fatalf("check: %v", r["errors"])
	}
	// A thermostat charts its room temperature unless a field is named.
	want := `[{"chart":"line","range":"7d","series":[{"device":"d-temp","field":"state"},{"device":"d-therm","field":"current_temperature"}],"size":"large","title":"Temperatures","type":"chart"}]`
	if got := asJSON(t, r["board"].(map[string]any)["tiles"]); got != want {
		t.Fatalf("tiles:\n got %s\nwant %s", got, want)
	}
	if got := asJSON(t, r["resolved"].([]any)[1]); got != `{"id":"d-therm","name":"Hall","path":["tiles",0,"series",1,"sensor"],"type":"device"}` {
		t.Fatalf("resolved: %s", got)
	}
	id := e.do("POST", boardsBase(boardHH), r["board"], bearer(tok)).want(201).json()["id"].(string)
	doc := e.do("GET", boardsBase(boardHH)+"/"+id+"/document", nil, bearer(tok)).want(200).json()
	if got := asJSON(t, doc["tiles"]); got != `[{"chart":"line","range":"7d","series":[{"sensor":"Bedroom temperature"},{"sensor":"Hall"}],"size":"large","title":"Temperatures"}]` {
		t.Fatalf("document: %s", got)
	}

	// Each problem at its path.
	problems := []struct {
		tile map[string]any
		path string
		msg  string
	}{
		{map[string]any{"chart": "line", "series": []any{map[string]any{"sensor": "Bedroom temperature"}, map[string]any{"sensor": "Bedroom humidity"}}},
			`["tiles",0,"series"]`, "Bedroom humidity is in %, the others in °F: put it on its own chart"},
		{map[string]any{"chart": "pie", "series": []any{map[string]any{"sensor": "Hall"}}}, `["tiles",0,"chart"]`, `"line"`},
		{map[string]any{"chart": "line", "range": "1y", "series": []any{map[string]any{"sensor": "Hall"}}}, `["tiles",0,"range"]`, "6h, 24h, 7d or 30d"},
		{map[string]any{"chart": "line", "series": []any{}}, `["tiles",0,"series"]`, "1 to 4 series"},
		{map[string]any{"chart": "line", "series": []any{map[string]any{"sensor": "Bedroom temprature"}}}, `["tiles",0,"series",0,"sensor"]`, `no sensor called "Bedroom temprature" (did you mean Bedroom temperature?)`},
		{map[string]any{"chart": "line", "series": []any{map[string]any{"sensor": "Garage"}}}, `["tiles",0,"series",0,"sensor"]`, `no sensor called "Garage"`}, // another household's
		{map[string]any{"chart": "line", "series": []any{map[string]any{"sensor": "Hall", "field": "Hum-idity"}}}, `["tiles",0,"series",0,"field"]`, `"field"`},
		{map[string]any{"chart": "line", "colour": "red", "series": []any{map[string]any{"sensor": "Hall"}}}, `["tiles",0,"colour"]`, "unknown key"},
	}
	for _, p := range problems {
		r := e.do("POST", boardsBase(boardHH)+"/check", map[string]any{"name": "B", "tiles": []any{p.tile}}, bearer(tok)).want(200).json()
		errs := r["errors"].([]any)
		if r["ok"] != false || len(errs) == 0 {
			t.Fatalf("%v: accepted", p.tile)
		}
		first := errs[0].(map[string]any)
		if asJSON(t, first["path"]) != p.path || !strings.Contains(first["message"].(string), p.msg) {
			t.Errorf("%v: %v", p.tile, first)
		}
	}

	// The boards API checks a stored chart's form.
	for _, tile := range []map[string]any{
		{"type": "chart", "size": "small", "series": []any{map[string]any{"device": "d-temp"}}},
		{"type": "chart", "size": "wide"},
		{"type": "chart", "size": "wide", "range": "1y", "series": []any{map[string]any{"device": "d-temp"}}},
		{"type": "chart", "size": "wide", "series": []any{map[string]any{"device": "d-temp", "field": "Bad-Field"}}},
		{"type": "chart", "size": "wide", "series": []any{map[string]any{"device": "a"}, map[string]any{"device": "b"},
			map[string]any{"device": "c"}, map[string]any{"device": "d"}, map[string]any{"device": "e"}}},
	} {
		e.do("POST", boardsBase(boardHH), map[string]any{"name": "B", "tiles": []any{tile}}, bearer(tok)).want(400)
	}
}

func TestBoardChartTileData(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedChartSensors(t, e)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	e.now = now
	at := func(d time.Duration) int64 { return now.Add(d).UnixMilli() }
	for _, r := range []struct {
		dev string
		d   time.Duration
		v   any
	}{
		{"d-temp", -25 * time.Hour, 60.0}, // outside the day, inside the week
		{"d-temp", -30 * time.Minute, 70.0}, {"d-temp", -25 * time.Minute, 71.0},
		{"d-temp", -20 * time.Minute, nil}, // a failed read
		// -15m and -10m missing: jarvisd was down
		{"d-temp", -5 * time.Minute, 72.0},
		{"d-their-temp", -5 * time.Minute, 99.0},
	} {
		e.d.Write.Exec(`INSERT INTO cc_readings (device_id, field, at, value) VALUES (?, 'state', ?, ?)`, r.dev, at(r.d), r.v)
	}
	// A board written by hand may name another household's sensor: it never shows its readings.
	board := map[string]any{"name": "Climate", "tiles": []any{
		map[string]any{"type": "device", "size": "small", "ref": "d-fan"},
		map[string]any{"type": "chart", "size": "wide", "series": []any{map[string]any{"device": "d-temp"}, map[string]any{"device": "d-their-temp"}}},
	}}
	id := e.do("POST", boardsBase(boardHH), board, bearer(tok)).want(201).json()["id"].(string)
	url := boardsBase(boardHH) + "/" + id + "/tile-data"
	tiles := e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"].([]any)
	if len(tiles) != 1 {
		t.Fatalf("tiles: %v", tiles)
	}
	entry := tiles[0].(map[string]any)
	data := entry["data"].(map[string]any)
	if entry["index"] != 1.0 || entry["state"] != "ready" || entry["shape"] != "chart" || data["kind"] != "line" || data["unit"] != "°F" || data["range"] != "24h" {
		t.Fatalf("entry: %v", entry)
	}
	if data["collecting_since"] != float64(at(-25*time.Hour)) {
		t.Fatalf("collecting since: %v", data["collecting_since"])
	}
	series := data["series"].([]any)
	wantPoints, _ := json.Marshal([][2]any{{at(-30 * time.Minute), 70}, {at(-25 * time.Minute), 71}, {at(-20 * time.Minute), nil},
		{at(-15 * time.Minute), nil}, {at(-5 * time.Minute), 72}})
	first := series[0].(map[string]any)
	if first["label"] != "Bedroom temperature" || asJSON(t, first["points"]) != asJSON(t, json.RawMessage(wantPoints)) {
		t.Fatalf("series 0: %v", first)
	}
	if theirs := series[1].(map[string]any); theirs["label"] != "Removed" || len(theirs["points"].([]any)) != 0 {
		t.Fatalf("another household's sensor: %v", theirs)
	}

	// The larger view's range chip: that chart over a week, from hourly averages; the board is unchanged.
	week := e.do("GET", url+"?index=1&range=7d", nil, bearer(tok)).want(200).json()["tiles"].([]any)
	wantPoints, _ = json.Marshal([][2]any{{at(-25 * time.Hour), 60}, {at(-24 * time.Hour), nil}, {at(-time.Hour), 71}})
	if pts := week[0].(map[string]any)["data"].(map[string]any)["series"].([]any)[0].(map[string]any)["points"]; len(week) != 1 || asJSON(t, pts) != asJSON(t, json.RawMessage(wantPoints)) {
		t.Fatalf("week: %v", pts)
	}
	if again := e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"].([]any)[0].(map[string]any)["data"].(map[string]any); again["range"] != "24h" {
		t.Fatalf("saved range changed: %v", again["range"])
	}
	// Older history lives on as hourly roll-ups (5-minute readings go after 30 days): recording
	// began then, so a 30-day chart doesn't say "Collecting since" forever.
	e.d.Write.Exec(`INSERT INTO cc_readings_hourly (device_id, field, hour, avg, min, max) VALUES ('d-temp', 'state', ?, 61, 60, 62)`, at(-40*24*time.Hour))
	if since := e.do("GET", url, nil, bearer(tok)).want(200).json()["tiles"].([]any)[0].(map[string]any)["data"].(map[string]any)["collecting_since"]; since != float64(at(-40*24*time.Hour)) {
		t.Fatalf("collecting since with hourly history: %v", since)
	}
	e.do("GET", url+"?index=0", nil, bearer(tok)).want(400) // not a chart
	e.do("GET", url+"?index=1&range=1y", nil, bearer(tok)).want(400)
}

// The recorder records only the board's own household's sensors.
func TestReadingsOnlyTheBoardsHousehold(t *testing.T) {
	e := newEnv(t)
	tok := e.auth.addUser(5, boardHH, authn.RoleMember)
	seedChartSensors(t, e)
	e.d.Write.Exec(`DELETE FROM cc_recorded_sensors`)
	board := map[string]any{"name": "Theirs", "tiles": []any{
		map[string]any{"type": "chart", "size": "wide", "series": []any{map[string]any{"device": "d-their-temp"}}},
	}}
	e.do("POST", boardsBase(boardHH), board, bearer(tok)).want(201)
	if err := e.m.sampleReadings(context.Background(), e.now); err != nil {
		t.Fatal(err)
	}
	var n int
	e.d.Read.QueryRow(`SELECT COUNT(*) FROM cc_recorded_sensors`).Scan(&n)
	if n != 0 {
		t.Fatalf("recorded %d sensors of another household", n)
	}
}
