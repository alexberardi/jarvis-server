# Chart tiles

Status: **draft, nothing decided.** Written 2026-12-15 for the user's review. Each question below
has context and a recommendation; they are asked one at a time, in order, and answers become
decisions (C1, C2, …) in this file.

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

## Build order (proposed)

1. **Chart shape and renderers:** the shared layout code, the web and phone components, the
   `chart` tile shape on boards and in the builder's JSON checks; package `ChartTile` (SDK release,
   node passes it through). Verified with a test package that returns a forecast.
2. **Recorder:** the readings table (migration), sampling of charted sensors on the scheduler,
   change reports, gaps, the hourly roll-up, retention, and deletion with the device.
3. **Device charts:** `{"chart": …, "series": [{"sensor": …}]}` resolved on save (Q20), tile data
   from the recorder, the "collecting since" empty state, the larger view with range chips and the
   readings table.
4. **Later:** bar buckets over device history, on/off timelines, back-fill from a provider package,
   a history tool for Jarvis (Q12).
