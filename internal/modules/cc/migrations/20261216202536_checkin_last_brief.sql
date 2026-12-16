-- +goose Up
-- The member's latest morning brief, read back by my_checkin_brief when they ask for it (Q7).
ALTER TABLE cc_checkin_members ADD COLUMN last_brief TEXT;
ALTER TABLE cc_checkin_members ADD COLUMN last_brief_at TEXT;

-- +goose Down
ALTER TABLE cc_checkin_members DROP COLUMN last_brief_at;
ALTER TABLE cc_checkin_members DROP COLUMN last_brief;
