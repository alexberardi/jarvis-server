-- An inbox item's priority: "high" once a high-priority push has backed it (its data carried
-- inbox_item_id), else "default". Boards' inbox tile can show only the high ones (BOARDS.md Q24).

-- +goose Up
ALTER TABLE notifications_inbox_items ADD COLUMN priority TEXT NOT NULL DEFAULT 'default';

-- +goose Down
ALTER TABLE notifications_inbox_items DROP COLUMN priority;
