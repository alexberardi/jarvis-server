-- +goose Up
-- The numbered choices of the last card Jarvis sent a linked account (ALWAYS-ON.md G3): a reply
-- of "2" there presses the card's second button. One card at a time; unlinking drops them.
ALTER TABLE cc_channel_links ADD COLUMN choices_json TEXT;
ALTER TABLE cc_channel_links ADD COLUMN choices_at TEXT;

-- +goose Down
ALTER TABLE cc_channel_links DROP COLUMN choices_at;
ALTER TABLE cc_channel_links DROP COLUMN choices_json;
