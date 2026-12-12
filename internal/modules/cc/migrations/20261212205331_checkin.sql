-- The check-in (docs/autonomy/ALWAYS-ON.md G1, G2): who has it on, for which sources and hours
-- (Q1, Q2: per member, each source switched on, off by default), and the ledger of what it has
-- seen, so an item is sorted once and briefed once.
-- +goose Up
CREATE TABLE cc_checkin_members (
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    sources       TEXT    NOT NULL DEFAULT '[]',
    start_hour    INTEGER NOT NULL DEFAULT 7,
    end_hour      INTEGER NOT NULL DEFAULT 22,
    last_run_at   TEXT,
    last_brief_on TEXT,
    PRIMARY KEY (household_id, user_id)
);

CREATE TABLE cc_checkin_items (
    id           INTEGER PRIMARY KEY,
    household_id TEXT    NOT NULL,
    user_id      INTEGER NOT NULL,
    kind         TEXT    NOT NULL,
    item_id      TEXT    NOT NULL,
    source       TEXT    NOT NULL DEFAULT '',
    title        TEXT    NOT NULL DEFAULT '',
    sender       TEXT    NOT NULL DEFAULT '',
    snippet      TEXT    NOT NULL DEFAULT '',
    item_when    TEXT    NOT NULL DEFAULT '',
    seen_at      TEXT    NOT NULL,
    decision     TEXT    NOT NULL DEFAULT '',
    why          TEXT    NOT NULL DEFAULT '',
    briefed_at   TEXT,
    UNIQUE (household_id, user_id, kind, item_id)
);
CREATE INDEX cc_checkin_items_brief ON cc_checkin_items (household_id, user_id, briefed_at);

-- +goose Down
DROP TABLE cc_checkin_items;
DROP TABLE cc_checkin_members;
