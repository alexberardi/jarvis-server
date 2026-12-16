# The sensor recorder records a device field, from chart tiles on boards

- **Date:** 2026-12-15 (agent, building [CHART-TILES.md](../CHART-TILES.md) step 2)

A recorded series is a **device and one of its state fields**, not just a device: a sensor's
number is in `state`, but a thermostat reports `current_temperature` and `humidity`, and other
providers use other names. The field defaults to `state`.

The recorder takes its list from **device chart tiles stored on boards**:
`{"type": "chart", "size": "wide", "series": [{"device": "<device id>", "field": "current_temperature"}]}`.
Step 3 (device charts) lets boards save that shape, resolving sensor names to ids on save
(BOARDS.md Q20); until then no board holds one and the recorder records nothing. A device
that a chart names but that no longer exists is skipped.

Readings are taken at the 5-minute tick (`at` is the tick, so a retry never adds a second
point). A failed read (no node, a timeout, an error from the provider, a value that isn't a
number) stores a NULL reading: a gap, never the last value carried forward (C3). The unit is the
last one the provider sent with the state (`<field>_unit`, `unit_of_measurement`, `unit`, or
`temperature_unit` for temperatures); step 3 uses it for C7's one-unit check.

The hourly cleanup recomputes roll-ups from the newest one onwards, so a late reading and a run
missed while jarvisd was down are both caught up. A device's readings, roll-ups and recording
are deleted with it by a foreign key, so every way a device is removed takes its history.
