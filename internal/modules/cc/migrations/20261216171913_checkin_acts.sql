-- The check-in's own acts (decision 2026-12-16-checkin-drafts-and-reminders): a reply draft asked
-- of the email command, and a silent reminder for a deadline, sent by the server.
-- +goose Up
ALTER TABLE cc_checkin_items ADD COLUMN drafted_at TEXT;
ALTER TABLE cc_checkin_items ADD COLUMN remind_at TEXT;
ALTER TABLE cc_checkin_items ADD COLUMN reminded_at TEXT;
CREATE INDEX cc_checkin_items_remind ON cc_checkin_items (remind_at) WHERE reminded_at IS NULL;

-- +goose Down
DROP INDEX cc_checkin_items_remind;
ALTER TABLE cc_checkin_items DROP COLUMN reminded_at;
ALTER TABLE cc_checkin_items DROP COLUMN remind_at;
ALTER TABLE cc_checkin_items DROP COLUMN drafted_at;
