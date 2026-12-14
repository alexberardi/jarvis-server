-- Goals (docs/autonomy/PLAN.md §3, ALWAYS-ON.md G4, decision 2026-12-14-goals): long work that
-- wakes itself. The member owns it (A8); next_wake_at is when its KindOnce trigger fires (the
-- model sets it, 1 hour to 1 week). renew_at is the 30-day check of a goal with no deadline,
-- asked_at when that check was asked. progress is the goal's own JSON log (its timeline). The
-- member's goals are deleted on account deletion.
-- +goose Up
CREATE TABLE cc_goals (
    id                TEXT    PRIMARY KEY,           -- gl_<16 hex>
    household_id      TEXT    NOT NULL,
    user_id           INTEGER NOT NULL,
    title             TEXT    NOT NULL,
    objective         TEXT    NOT NULL,
    deadline          TEXT,
    state             TEXT    NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'paused', 'done')),
    errands_per_week  INTEGER NOT NULL DEFAULT 5,
    calls_allowed     INTEGER NOT NULL DEFAULT 0,
    next_wake_at      TEXT,
    renew_at          TEXT,
    asked_at          TEXT,
    progress          TEXT    NOT NULL DEFAULT '[]',
    outcome           TEXT    NOT NULL DEFAULT '',
    created_at        TEXT    NOT NULL,
    updated_at        TEXT    NOT NULL
);
CREATE INDEX cc_goals_household ON cc_goals (household_id, user_id, state);

-- +goose Down
DROP INDEX cc_goals_household;
DROP TABLE cc_goals;
