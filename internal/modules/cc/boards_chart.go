package cc

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Device charts on boards (docs/CHART-TILES.md step 3): a chart tile names device fields, the
// recorder (readings.go) keeps their readings, and the board's tile data draws them in the
// shape package charts use ({kind, unit, series}), so the apps draw both with one renderer.
//
//	stored:   {"type": "chart", "size": "wide", "chart": "line", "range": "24h",
//	           "series": [{"device": "<id>", "field": "state"}]}
//	document: {"chart": "line", "range": "24h", "series": [{"sensor": "Bedroom temperature"}]}

const chartMaxSeries = 4

// chartRanges are the spans a device chart shows (C6); the first is the default. Up to a day is
// drawn from the 5-minute readings, longer from hourly averages.
var chartRanges = map[string]time.Duration{"6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

const chartDefaultRange = "24h"

// chartKinds a device chart may be. Bars over device history need buckets (build order 4).
var chartKinds = []string{"line"}

var chartFieldRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// defaultChartField is the field a series charts when it names none: a thermostat's room
// temperature, any other device's state.
func defaultChartField(domain string) string {
	if domain == "climate" {
		return "current_temperature"
	}
	return "state"
}

func checkChartTile(t *boardTile) string {
	if t.Chart == "" {
		t.Chart = chartKinds[0]
	}
	if t.Range == "" {
		t.Range = chartDefaultRange
	}
	switch {
	case !slices.Contains(chartKinds, t.Chart):
		return `a device chart is "line"`
	case chartRanges[t.Range] == 0:
		return "a chart's range is 6h, 24h, 7d or 30d"
	case len(t.Series) == 0 || len(t.Series) > chartMaxSeries:
		return "a chart shows 1 to 4 series"
	}
	for i := range t.Series {
		s := &t.Series[i]
		if s.Field == "" {
			s.Field = "state"
		}
		if s.Device == "" || len(s.Device) > boardMaxRefLen || !chartFieldRE.MatchString(s.Field) {
			return "a chart series is a device id and a state field"
		}
	}
	return ""
}

// checkChartDoc reads a document's chart tile: sensors by name, as device tiles are named.
func (c *boardCatalog) checkChartDoc(t map[string]any, i int, bad func(string, ...any), resolved *[]BoardResolved) (boardTile, bool) {
	tile := boardTile{Type: "chart", Size: boardTileSizes["chart"][0], Chart: chartKinds[0], Range: chartDefaultRange}
	ok := true
	for k := range t {
		if k != "chart" && k != "range" && k != "series" && k != "size" {
			bad(fmt.Sprintf("unknown key %q: a chart has chart, range, series, size and title", k), "tiles", i, k)
			ok = false
		}
	}
	if s, _ := t["chart"].(string); !slices.Contains(chartKinds, s) {
		bad(`a device chart is {"chart": "line", "series": [{"sensor": "…"}]}`, "tiles", i, "chart")
		ok = false
	}
	if v, present := t["range"]; present {
		s, _ := v.(string)
		if chartRanges[s] == 0 {
			bad("a chart's range is 6h, 24h, 7d or 30d", "tiles", i, "range")
			ok = false
		}
		tile.Range = s
	}
	if v, present := t["size"]; present {
		s, _ := v.(string)
		if !slices.Contains(boardTileSizes["chart"], s) {
			bad("chart tiles are wide or large", "tiles", i, "size")
			ok = false
		}
		tile.Size = s
	}
	series, _ := t["series"].([]any)
	if len(series) == 0 || len(series) > chartMaxSeries {
		bad(`a chart shows 1 to 4 series, like [{"sensor": "Bedroom temperature"}]`, "tiles", i, "series")
		return tile, false
	}
	for j, raw := range series {
		s, _ := raw.(map[string]any)
		if s == nil {
			bad(`a series is {"sensor": "…"}`, "tiles", i, "series", j)
			ok = false
			continue
		}
		for k := range s {
			if k != "sensor" && k != "room" && k != "field" && k != "removed" {
				bad(fmt.Sprintf("unknown key %q: a series has sensor, room and field", k), "tiles", i, "series", j, k)
				ok = false
			}
		}
		name, _ := s["sensor"].(string)
		if name = strings.TrimSpace(name); name == "" {
			bad(`name the sensor, like {"sensor": "…"}`, "tiles", i, "series", j, "sensor")
			ok = false
			continue
		}
		field := ""
		if v, present := s["field"]; present {
			field, _ = v.(string)
			if !chartFieldRE.MatchString(field) {
				bad(`"field" is a state field, like "humidity"`, "tiles", i, "series", j, "field")
				ok = false
				continue
			}
		}
		if removed, present := s["removed"]; present {
			if removed != true {
				bad(`"removed" is only ever true; delete the key otherwise`, "tiles", i, "series", j, "removed")
				ok = false
				continue
			}
			if field == "" {
				field = "state"
			}
			tile.Series = append(tile.Series, chartSeries{Device: name, Field: field})
			continue
		}
		room, _ := s["room"].(string)
		it, msg := c.resolve("device", name, strings.TrimSpace(room))
		if msg != "" {
			bad(strings.Replace(msg, "device", "sensor", 1), "tiles", i, "series", j, "sensor")
			ok = false
			continue
		}
		if field == "" {
			field = defaultChartField(it.domain)
		}
		tile.Series = append(tile.Series, chartSeries{Device: it.id, Field: field})
		*resolved = append(*resolved, BoardResolved{Path: []any{"tiles", i, "series", j, "sensor"}, Type: "device", ID: it.id, Name: it.name, Room: it.room})
	}
	if ok && c.units != nil {
		if msg := c.mixedUnits(tile.Series); msg != "" {
			bad(msg, "tiles", i, "series")
			ok = false
		}
	}
	return tile, ok
}

// mixedUnits names the series whose unit isn't the chart's (C7): the most common known unit, the
// first series' on a tie. A unit not yet known (never read) doesn't count.
func (c *boardCatalog) mixedUnits(series []chartSeries) string {
	units := make([]string, len(series))
	count := map[string]int{}
	main := ""
	for i, s := range series {
		if units[i] = c.units(s); units[i] != "" {
			count[units[i]]++
			if main == "" || count[units[i]] > count[main] {
				main = units[i]
			}
		}
	}
	for i, u := range units {
		if u != "" && u != main {
			return fmt.Sprintf("%s is in %s, the others in %s: put it on its own chart", c.deviceName(series[i].Device), u, main)
		}
	}
	return ""
}

func (c *boardCatalog) deviceName(id string) string {
	if i := slices.IndexFunc(c.devices, func(d boardItem) bool { return d.id == id }); i >= 0 {
		return c.devices[i].name
	}
	return id
}

// chartDocument is a stored chart as text, with today's sensor names.
func (c *boardCatalog) chartDocument(t boardTile) map[string]any {
	out := map[string]any{"chart": t.Chart}
	if t.Range != chartDefaultRange {
		out["range"] = t.Range
	}
	series := make([]map[string]any, 0, len(t.Series))
	for _, s := range t.Series {
		doc := c.tileDocument(boardTile{Type: "device", Size: "small", Ref: s.Device})
		d := map[string]any{"sensor": doc["device"]}
		if r, ok := doc["room"]; ok {
			d["room"] = r
		}
		if doc["removed"] == true {
			d["removed"] = true
		}
		i := slices.IndexFunc(c.devices, func(x boardItem) bool { return x.id == s.Device })
		if i < 0 || s.Field != defaultChartField(c.devices[i].domain) {
			d["field"] = s.Field
		}
		series = append(series, d)
	}
	out["series"] = series
	if t.Size != boardTileSizes["chart"][0] {
		out["size"] = t.Size
	}
	return out
}

// unitsFor is the units the recorder last saw for chart series, read live for a field it hasn't
// recorded yet, for C7's one-unit check when a board is saved.
func (m *Module) unitsFor(ctx context.Context, hh string) func(chartSeries) string {
	states := map[string]map[string]any{}
	return func(s chartSeries) string {
		var unit string
		err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT COALESCE(unit, '') FROM cc_recorded_sensors r
			JOIN cc_devices d ON d.id = r.device_id WHERE r.device_id = ? AND r.field = ? AND d.household_id = ?`,
			s.Device, s.Field, hh).Scan(&unit)
		if err == nil && unit != "" {
			return unit
		}
		st, seen := states[s.Device]
		if !seen {
			st = m.sensorState(ctx, hh, s.Device)
			states[s.Device] = st
		}
		return readingUnit(st, s.Field)
	}
}

// chartData is a device chart's data over its range ending at now: {kind, unit, series}, plus
// when recording began. Only devices of household hh are read (C11).
func (m *Module) chartData(ctx context.Context, hh string, t boardTile, rng string, now time.Time, names func(string) string) (map[string]any, error) {
	span := chartRanges[rng]
	from := now.Add(-span).UnixMilli()
	bucket := readingEvery.Milliseconds()
	if span > 24*time.Hour {
		bucket = time.Hour.Milliseconds()
	}
	unit := ""
	var since int64
	series := []map[string]any{}
	for _, s := range t.Series {
		rows, err := m.deps.DB.Read.QueryContext(ctx, `SELECT (r.at / ?) * ?, AVG(r.value) FROM cc_readings r
			JOIN cc_devices d ON d.id = r.device_id
			WHERE r.device_id = ? AND r.field = ? AND d.household_id = ? AND r.at >= ?
			GROUP BY 1 ORDER BY 1`, bucket, bucket, s.Device, s.Field, hh, from)
		if err != nil {
			return nil, err
		}
		points := [][2]any{}
		var last int64
		for rows.Next() {
			var at int64
			var v *float64
			if err := rows.Scan(&at, &v); err != nil {
				rows.Close()
				return nil, err
			}
			// Missing readings (jarvisd was down) are a gap too, never a line across them.
			if last != 0 && at-last > 2*bucket {
				points = append(points, [2]any{last + bucket, nil})
			}
			if v != nil {
				points = append(points, [2]any{at, math.Round(*v*100) / 100})
			} else {
				points = append(points, [2]any{at, nil})
			}
			last = at
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		var first *int64
		var u string
		if err := m.deps.DB.Read.QueryRowContext(ctx, `SELECT (SELECT MIN(at) FROM ( -- hourly roll-ups outlive the 5-minute readings (30 days)
				SELECT at FROM cc_readings WHERE device_id = r.device_id AND field = r.field
				UNION ALL SELECT hour FROM cc_readings_hourly WHERE device_id = r.device_id AND field = r.field)),
			COALESCE(r.unit, '') FROM cc_recorded_sensors r JOIN cc_devices d ON d.id = r.device_id
			WHERE r.device_id = ? AND r.field = ? AND d.household_id = ?`, s.Device, s.Field, hh).Scan(&first, &u); err == nil {
			if first != nil && (since == 0 || *first < since) {
				since = *first
			}
			if unit == "" {
				unit = u
			}
		}
		series = append(series, map[string]any{"label": names(s.Device), "points": points})
	}
	out := map[string]any{"shape": "chart", "kind": t.Chart, "unit": unit, "series": series, "range": rng}
	if since > 0 {
		out["collecting_since"] = since
	}
	return out, nil
}

// chartTileData is the board's device charts for its tile data, each over its own range. With
// ?index=N&range=R (the larger view's range chips, C6) it is that one chart over R, and the
// saved board is unchanged.
func (m *Module) chartTileData(w http.ResponseWriter, r *http.Request, hh string, b *boardRow) ([]map[string]any, bool) {
	out := []map[string]any{}
	only, rng := -1, ""
	if q := r.URL.Query(); q.Has("index") {
		i, err := strconv.Atoi(q.Get("index"))
		if err != nil || i < 0 || i >= len(b.tiles) || b.tiles[i].Type != "chart" {
			validationError(w, "query -> index: a chart tile on this board")
			return nil, false
		}
		only, rng = i, q.Get("range")
		if rng != "" && chartRanges[rng] == 0 {
			validationError(w, "query -> range: 6h, 24h, 7d or 30d")
			return nil, false
		}
	}
	if !slices.ContainsFunc(b.tiles, func(t boardTile) bool { return t.Type == "chart" }) {
		return out, true
	}
	names := map[string]string{}
	rows, err := m.deps.DB.Read.QueryContext(r.Context(), `SELECT id, name FROM cc_devices WHERE household_id = ?`, hh)
	if err != nil {
		m.internalError(w, err)
		return nil, false
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			m.internalError(w, err)
			return nil, false
		}
		names[id] = name
	}
	rows.Close()
	name := func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return "Removed"
	}
	now := m.now()
	for i, t := range b.tiles {
		if t.Type != "chart" || (only >= 0 && i != only) {
			continue
		}
		tr := t.Range
		if i == only && rng != "" {
			tr = rng
		}
		data, err := m.chartData(r.Context(), hh, t, tr, now, name)
		if err != nil {
			m.internalError(w, err)
			return nil, false
		}
		out = append(out, map[string]any{"index": i, "ref": "", "state": tileReady, "command": "", "shape": "chart",
			"sizes": boardTileSizes["chart"], "data": data, "as_of": dbTime(now)})
	}
	return out, true
}
