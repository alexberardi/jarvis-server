# Boards and charts, round 2: inbox and doorbell tiles, timelines, back-fill, history, more kinds

- **Date:** 2026-12-16 (user)

The user asked for the rest of boards after charts step 3: Jarvis's builder writing chart tiles,
renamed value tiles showing their name, the tiles BOARDS.md left for "later versions", the chart
kinds CHART-TILES.md left for later, and packages sending device-state changes. The questions were
answered one at a time:

- Q23–Q25 ([BOARDS.md](../BOARDS.md)): an inbox tile of the viewer's own unread items; no separate
  alerts tile, the inbox tile filters to high priority instead; a doorbell tile per camera showing
  its last event with a snapshot.
- Q26–Q29 ([CHART-TILES.md](../CHART-TILES.md), C13–C16): on/off timelines from change notices
  with the sample as backstop; back-fill through an optional SDK `history()`; a read-only history
  tool over recorded sensors only (supersedes C12); line, bar, area and pie, plus a gauge value
  option. On pie the user picked all four kinds; its meaning for device data (each series' share of
  the sum over the range) is the agent's reading, written into C16.
- Q30 (C17): packages report changes through an optional SDK watch hook the node runs, as
  cameras' `watch_events()` does, rather than each package starting its own listener; Zigbee2MQTT
  and Home Assistant first.
