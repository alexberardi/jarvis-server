-- +goose Up
-- The node's X25519 public key (docs/SETUP-PARITY.md, Q1 b; base64 of the raw 32 bytes), pinned
-- on first sight: PUT /node/public-key stores it once and refuses a different one. Sign-out,
-- factory reset and a re-enrolment delete the row, so only a new enrolment pins a new key.
ALTER TABLE cc_nodes ADD COLUMN public_key TEXT;
ALTER TABLE cc_nodes ADD COLUMN public_key_pinned_at TEXT;

-- +goose Down
ALTER TABLE cc_nodes DROP COLUMN public_key_pinned_at;
ALTER TABLE cc_nodes DROP COLUMN public_key;
