-- +goose Up
-- Sensor history for chart tiles (docs/CHART-TILES.md C2-C4). Only sensors a chart shows are
-- recorded; a device's history goes with the device.

-- What is recorded: a device's numeric field (a sensor's "state", a thermostat's
-- "current_temperature"), kept while a chart shows it and 30 days after (C3).
CREATE TABLE cc_recorded_sensors (
    device_id        TEXT NOT NULL REFERENCES cc_devices (id) ON DELETE CASCADE,
    field            TEXT NOT NULL,
    unit             TEXT,
    last_charted_at  TEXT NOT NULL,
    PRIMARY KEY (device_id, field)
);

-- 5-minute readings, kept 30 days (C4). A NULL value is a gap: the sensor couldn't be read.
CREATE TABLE cc_readings (
    device_id  TEXT    NOT NULL REFERENCES cc_devices (id) ON DELETE CASCADE,
    field      TEXT    NOT NULL,
    at         INTEGER NOT NULL, -- unix ms
    value      REAL,
    PRIMARY KEY (device_id, field, at)
) WITHOUT ROWID;

-- Hourly average, min and max, kept a year (C4). hour is the hour's start, unix ms.
CREATE TABLE cc_readings_hourly (
    device_id  TEXT    NOT NULL REFERENCES cc_devices (id) ON DELETE CASCADE,
    field      TEXT    NOT NULL,
    hour       INTEGER NOT NULL,
    avg        REAL    NOT NULL,
    min        REAL    NOT NULL,
    max        REAL    NOT NULL,
    PRIMARY KEY (device_id, field, hour)
) WITHOUT ROWID;

-- +goose Down
DROP TABLE cc_readings_hourly;
DROP TABLE cc_readings;
DROP TABLE cc_recorded_sensors;
