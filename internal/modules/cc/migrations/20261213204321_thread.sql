-- +goose Up
-- One thread per member (docs/autonomy/ALWAYS-ON.md G3; decision 2026-12-13-one-thread): their
-- chat and voice turns and Jarvis's messages addressed to them, in order. Only the member reads it.
CREATE TABLE cc_thread_messages (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    role          TEXT    NOT NULL,              -- user | assistant
    source        TEXT    NOT NULL,              -- chat | channel | voice | inbox
    text          TEXT    NOT NULL,
    inbox_item_id TEXT,                          -- Jarvis's card, for its buttons
    category      TEXT    NOT NULL DEFAULT '',
    created_at    TEXT    NOT NULL
);
CREATE INDEX idx_cc_thread_messages_member ON cc_thread_messages (household_id, user_id, id);
CREATE INDEX idx_cc_thread_messages_created ON cc_thread_messages (created_at);

-- +goose Down
DROP TABLE cc_thread_messages;
