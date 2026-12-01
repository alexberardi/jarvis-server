-- +goose Up
-- A camera's local stream (docs/cc/camera-link.md): the RTSP URL, credentials included,
-- encrypted with the cc at-rest key (smarthome_oauth.go tokenCipher). One row per camera device.
CREATE TABLE cc_camera_streams (
    device_id    TEXT PRIMARY KEY REFERENCES cc_devices(id) ON DELETE CASCADE,
    rtsp_url_enc TEXT NOT NULL
);

-- +goose Down
DROP TABLE cc_camera_streams;
