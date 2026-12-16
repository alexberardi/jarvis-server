# Chart tiles

Status: **spec decided** (C1-C12, 2026-12-15). Step 0's spike passed (ECharts on the web and Android). Step 1 is
built: package charts in the SDK (0.30.0), on the web, the phone and Pantry, and meteo's demo chart. Step 2, the
recorder, is built: sampling, gaps, roll-up and retention
([decision](decisions/2026-12-15-chart-recorder.md)), and the SDK's `device_state_changed` (0.31.0), which the
node batches to `POST /node/device-state-changed` so a charted device is read at once (at most once a minute).
Step 3, device charts, is in progress: the server stores and checks them, resolves sensors by name in the board's
JSON, and serves their data from the board's `tile-data` (see **Device charts** below); the web and the phone draw
them next. See **Build order**. The
questions below are kept for their context; **Decided** supersedes them where they differ.

## Summary

A board tile that draws a line or bar chart: "Bedroom temperature, last 24 h", "Power used per
day this week", "Tomorrow's temperature" from a weather package. BOARDS.md Q17 already settled the
*form*: a chart tile describes **what** to chart, never a chart library's config, so the web and
the phone each draw it themselves and a library change never breaks a saved board:

```json
{"chart": "line", "title": "Bedroom temperature", "range": "24h",
 "series": [{"sensor": "Bedroom temperature"}, {"sensor": "Outside temperature"}]}
```

PACKAGE-TILES.md left `chart` as a later tile shape ("the series format from BOARDS.md Q17 and a
chart library in both apps"). This spec decides the rest: where the numbers come from, how long
they are kept, which charts exist, and how the apps draw them.

## What exists today

- **No history.** jarvisd reads a device's state on demand: the node that owns the device answers
  `get_state` (`{entity_id, domain, state, ui_hints}`, docs/cc/07-smart-home.md §3.2), and nothing
  is stored. There is no table of past readings, so a 24-hour chart has nothing to draw yet.
- **Devices** have `domain` and `device_class` (`sensor`, `temperature`, …) in the registry. Units
  come with the state from the provider (Home Assistant's `unit_of_measurement`, a package's own).
- **Package tiles** (PACKAGE-TILES.md): a command returns a tile's data from `tile_data` in a shape
  core owns (`value`, `list`, `status`); P9 lets a node say a tile changed, and an open board
  refetches.
- **Boards** poll tiles while open (`TILE_POLL_MS`) and resolve names to ids on save (Q20).
- **Libraries.** Neither app has a chart library. The phone has `react-native-svg`; the web draws
  SVG natively. web/admin's rules forbid adding component libraries as part of design work.
- **Core stays provider-agnostic**: nothing in core may be Home Assistant-specific.

## Decided (user, 2026-12-15)

- **C1: both sources, package series first.** A chart shows a series a package returns, and later a
  device sensor's history. Both use one series format and one renderer, so the second step adds a
  data source, not a chart.
- **C2: jarvisd records history itself**, in SQLite, by reading charted sensors through the existing
  device `get_state`; recording needs no SDK change. Back-fill is a later, optional SDK method,
  `history(entity, since)`, for providers that keep history (Home Assistant), never core code.
- **C3: only sensors on a chart tile (any board) are recorded, every 5 minutes, and at once on a
  change.** The change report is a **new SDK device-state notice**, modelled on P9's "tile changed",
  built in the recorder step. Recording continues for 30 days after the last chart showing a sensor
  is removed. An unreadable sensor leaves a gap (a break in the line), never a made-up value.
- **C4: retention:** 5-minute readings for 30 days, then hourly average, min and max for a year,
  rolled up by the existing scheduler; older is deleted, and so is a device's history with the device.
- **C5: `line` and `bar` in v1, and adding kinds must stay cheap.** `chart` is a kind name in the
  tile JSON; the data is kind-agnostic (series of `[time, value]` points), so a new kind is a
  renderer entry, not a server or package change. An app that doesn't know a kind shows "This
  chart needs a newer app" (like a broken tile), never a crash. On/off states are not charted in v1.
- **C6: ranges `6h`, `24h`, `7d`, `30d`;** `bar` adds `bucket` (`hour`, `day`) and a function
  (`avg`, `min`, `max`, `sum`). Tapping a tile opens a larger view with range chips that never
  change the saved board. A package series brings its own span and ignores `range`.
- **C7: one unit per chart,** up to 4 series. Mixed units are refused when the board is saved, with
  a message naming the odd one out. Colours come from a fixed palette that reads in both themes; a
  legend appears at 2 or more series.
- **C8: sizes `wide` and `large`.** A small sparkline is a later `value` tile option.
- **C9: one chart library, the same on web and phone, for the same look, feel and behaviour:
  Apache ECharts** (`echarts` on the web, `@wuba/react-native-echarts` on `react-native-svg` in the
  app). One shared, tested function turns a chart tile into ECharts options, and one shared theme
  (tokens, light and dark) styles both, so a new kind is added once for both apps. The user chose a
  library over hand-written SVG because more kinds will follow. **A spike comes first:** the phone
  renderer on the emulator, both themes, and the bundle-size cost in each app; if it fails, v1 is
  hand-written SVG (Q17's library-free tile JSON makes either swappable later). The text summary as
  the chart's accessible label, and the readings table in the larger view, stay (Q9).
- **C10: packages return a `ChartTile` from the existing `tile_data()`**, not a separate method:
  `kind`, `unit`, up to 4 `series` of `{label, points: [[time, value], …]}`, at most 500 points each
  (the SDK refuses more at load and at `tile_data`; jarvisd downsamples as a safety net). Declared
  in `board_tiles` with `shape: "chart"`, so the builder, polling and P9 work unchanged. **Pantry**
  shows a `preview=ChartTile(...)` on the listing, drawn by the same shared options builder and
  theme, so authors and users see what charts can do. The first real one is a demo in the meteo
  package (tomorrow's hourly temperature).
- **C11: whoever may see the board may see the chart's history;** history never crosses households
  (self-hosted security stance: members aren't restricted on their own install).
- **C12: no history tool for Jarvis in v1.** A read-only tool over the readings is the natural next
  step after charts, with its own pipeline tests.

## Decided (user, 2026-12-16): what comes after line charts

- **C13: on/off timelines record every change** (Q26). Doors, lights and motion are charted as
  timelines from the device-state change notices packages send (`device_state_changed`), with the
  5-minute sample as a backstop. A sensor whose package only reports by sampling says so on the
  chart, since short changes can be missed.
- **C17: packages hear changes through an SDK watch hook** (Q30). An optional hook on device
  protocols, like cameras' `watch_events()`, that the node runs for the package's lifetime and
  that yields each changed `entity_id`; the node forwards it as `device_state_changed`. No package
  keeps a live state connection today, so Zigbee2MQTT and Home Assistant adopt it first (both have
  event streams), HomeKit later.

  Built: SDK 0.32.0's `watch_states()` on `IJarvisDeviceProtocol` and `IJarvisDeviceManager`
  (an async generator of entity ids; `watches_states()` tells the node). The jarvis-agent sidecar
  describes such a family or manager as a `state_watcher`, and the node runs it as it runs a
  camera's watcher: in a process of its own (`--state-watcher`), restarted when it ends, each id
  sent as `devices.changed`. Zigbee2MQTT and Home Assistant adopting it is next.
- **C14: back-fill through an optional SDK `history(entity, since)`** (Q27). A package that can
  (Home Assistant first) fills in a chart's history once, when the chart is created; one that can't
  starts at the first recorded reading as today. Provider code stays in the package (core stays
  provider-agnostic).
- **C15: Jarvis gets a read-only history tool over recorded sensors only** (Q28; supersedes C12's
  "not in v1"). "What was the low last night?" is answered from the readings of sensors already
  being recorded; for any other sensor Jarvis says it isn't tracking it. Asking never starts
  recording. It gets its own pipeline tests.
- **C16: four kinds: line, bar, area and pie, plus a gauge** (Q29). Bar charts device history in
  C6's buckets and functions; area is a filled line; pie shows each series' share of the sum over
  the range (energy per device, say), so its series must sum meaningfully; the gauge is a `value`
  tile option (today's reading against a range), not a chart.

## Questions

Ask in order; each is one decision.

1. **What can a chart show?**
   (a) a device sensor's history (temperature, humidity, power, battery);
   (b) a series a package returns (a weather forecast, a utility's daily energy use, a stock);
   (c) both.
   Recommendation: **(c), built as two steps, package series first.** A package series needs no
   history store: the package already has the numbers, so step 1 is a new `chart` tile shape plus
   the two renderers. Device history (step 2) needs the recorder in Q2. Both draw through the same
   renderer and the same series format, so the second step adds a data source, not a chart.

2. **Where does a sensor's history come from?**
   (a) jarvisd records it: it samples the sensors that are on a chart tile and keeps the readings
   in SQLite; (b) jarvisd asks the device's source for its history (Home Assistant keeps one; most
   other sources don't); (c) both, (b) to fill in the past.
   Recommendation: **(a).** It works for every provider, keeps core provider-agnostic, and keeps
   the data on the household's own server. A new chart starts empty ("Collecting since 9:40 PM")
   and fills in; (b) could later back-fill as a provider package's optional `history()` method, not
   as core code.

3. **Which sensors are recorded, and how often?**
   Recommendation: **only sensors on a chart tile (any board), sampled every 5 minutes** through
   the existing state read, plus at once whenever a node reports a change. Recording stops 30 days
   after the last chart showing it was removed (so undoing a removal keeps the history). Not "all
   sensors": most would never be shown, and each read wakes a node. A sensor that can't be read
   (node offline) leaves a gap, drawn as a break in the line, never a made-up value.

4. **How long is history kept?**
   Recommendation: **5-minute readings for 30 days, then hourly averages (with min and max) for a
   year**, rolled up by the existing scheduler. A sensor at 5 minutes is 8,640 rows a month; 20
   charted sensors stay well under 10 MB a year. The ranges in Q6 never need more.

5. **Which chart kinds in v1?**
   Recommendation: **`line` (values over time, 1–4 series) and `bar` (one value per bucket: per hour,
   per day).** Area, pie, gauge and on/off timelines later. On/off states (a door, a light) are not
   charted in v1; a "how long was it on" bar is a later bucket function.

6. **Which time ranges?**
   Recommendation: **`6h`, `24h`, `7d`, `30d`** in the tile's JSON, with `bar` adding a `bucket`
   (`hour` or `day`) and a function (`avg`, `min`, `max`, `sum`). The tile shows its range; tapping
   the tile opens a larger view with range chips, which never changes the saved board. A package
   series brings its own time span (a forecast's next 24 h) and ignores `range`.

7. **How are units and several series handled?**
   Recommendation: **one unit per chart.** Series with different units ("°F" and "%") are refused
   when the board is saved ("Bedroom humidity is in %, the others in °F: put it on its own chart"),
   so a chart never needs two y-axes. Up to 4 series; each gets a colour from a fixed palette
   readable in both themes, and a legend whenever there are 2 or more.

8. **What sizes may a chart tile be?**
   Recommendation: **`wide` and `large`.** A small tile is too small for an axis; a small
   "sparkline" with today's value is a later `value` tile option, not a chart.

9. **How do the apps draw it?**
   (a) a chart library in each app; (b) a small chart component written for each app, in SVG.
   Recommendation: **(b).** Line and bar charts with a time axis, a y-axis with 3–4 ticks, a
   legend and a tap-to-read value are a few hundred lines on each side; the phone already has
   `react-native-svg`. No new dependency, the design system's tokens and both themes apply
   directly, and the two renderers can share one tested layout function (ticks, scaling, gaps) as
   plain TypeScript. Accessibility: each chart has a text summary ("Bedroom temperature, last 24
   hours: 64 to 71 °F, now 68 °F") as its label, and the larger view offers the readings as a table.

10. **What does a package return for a chart?**
    Recommendation: **a `ChartTile` in jarvis-command-sdk**: `kind` (`line` or `bar`), `unit`, and up
    to 4 `series`, each `{label, points: [[time, value], …]}` with at most 500 points (the SDK
    refuses more when the package loads its declaration and at `tile_data`; jarvisd downsamples
    anything larger as a safety net). Declared in `board_tiles` with `shape: "chart"` like any
    other package tile, so the board builder and P9's live updates work unchanged.

11. **Who may see a sensor's history?**
    Recommendation: **whoever may see the board** (household boards: household members; personal
    boards: their owner), served only through the board's tile data route, never a general history
    API in v1. History is the household's, deleted with the device, and never leaves the server.

12. **Can Jarvis answer from history?** ("What was the bedroom temperature at 3 AM?")
    Recommendation: **not in v1.** It is a natural follow-up once recording exists (a read-only
    tool over the same table), but it changes prompts and tool routing and needs its own pipeline
    tests. Keep this spec to charts.

## Device charts (step 3, built on the server)

- **Stored:** `{"type": "chart", "size": "wide", "chart": "line", "range": "24h", "series": [{"device": "<id>",
  "field": "state"}]}`, sizes `wide` and `large`, 1 to 4 series, ranges `6h`, `24h` (default), `7d`, `30d`. Only
  `line` for now: bars over device history need buckets (build order 4).
- **In the board's JSON:** `{"chart": "line", "range": "7d", "series": [{"sensor": "Bedroom temperature"},
  {"sensor": "Hall", "field": "humidity"}]}`. A sensor is any device, named as a device tile names one (with
  `room` when the name alone is ambiguous). `field` defaults to `current_temperature` for a thermostat, else
  `state`. A gone device reads `{"sensor": "<id>", "removed": true}`.
- **One unit (C7):** checking the JSON refuses a series whose unit isn't the others' ("Bedroom humidity is in
  %, the others in °F: put it on its own chart"). The unit is the recorder's, or read live from a sensor not
  recorded yet; one that can't be read isn't counted.
- **Data:** `GET …/boards/{id}/tile-data` returns each chart as an entry like a package chart's (`shape: "chart"`,
  `data: {kind, unit, series: [{label, points}], range, collecting_since}`), so the apps draw both the same way.
  Up to 24 h comes from the 5-minute readings, 7 and 30 days from hourly averages. A missing stretch is a `null`
  point (a break), and `collecting_since` is the first reading (epoch ms), counting the hourly roll-ups that outlive the 5-minute readings. `?index=N&range=R` is that one chart
  over another range, for the larger view's chips; the saved board is unchanged.
- **Households (C11):** only the board's household's devices are read or recorded, so a hand-written board
  naming another household's device id shows "Removed" with no points.

## Build order

0. **Spike (C9):** ECharts on the web and in the app (emulator), both themes, bundle size. Decide
   library or hand-written SVG before step 1.
1. **Chart shape and renderers:** the shared options builder and theme, the web and phone
   components, the `chart` tile shape on boards and in the builder's JSON checks (one unit, 4
   series, unknown kinds); the SDK's `ChartTile` and `preview` (SDK release; node passes it
   through); Pantry's listing preview; the meteo demo chart. Verified in both apps with meteo.
2. **Recorder:** the readings table (migration), 5-minute sampling of charted sensors on the
   scheduler, the SDK device-state change notice, gaps, the hourly roll-up, retention, and deletion
   with the device. A recorded series is a device and a state field; the list comes from
   `{"type": "chart", "series": [{"device", "field"}]}` tiles on boards
   ([decision](decisions/2026-12-15-chart-recorder.md)).
3. **Device charts:** `{"chart": …, "series": [{"sensor": …}]}` resolved on save (Q20), tile data
   from the recorder, the "collecting since" empty state, the larger view with range chips and the
   readings table. Jarvis's board builder (`boards/draft`) writes chart tiles too: its prompt
   teaches the shape and the one-unit rule, and its fix rounds run the same unit check as the
   editor (2026-12-16).
4. **Next (decided 2026-12-16, C13–C16):** bar, area and pie over device history, the gauge
   value option, on/off timelines from change notices, back-fill through an SDK `history()`, and
   Jarvis's history tool.
