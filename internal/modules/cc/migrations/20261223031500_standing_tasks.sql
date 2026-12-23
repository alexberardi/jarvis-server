-- Standing tasks (docs/decisions/2026-12-23-standing-tasks.md): a member approves a recurring
-- scheduled errand once, and rules scoped to that schedule (scope_kind 'schedule', scope_id =
-- cc_schedules.id) let its later runs go without a tap. SQLite can't change a CHECK in place, so
-- cc_tool_rules is rebuilt with the same columns (ids kept). A plan drafted for a schedule
-- carries its id. Down drops the schedule rules: the old table has no room for them.
-- +goose Up
CREATE TABLE cc_tool_rules_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id TEXT    NOT NULL,
    scope_kind   TEXT    NOT NULL DEFAULT 'household' CHECK (scope_kind IN ('household', 'goal', 'watch', 'schedule')),
    scope_id     TEXT    NOT NULL DEFAULT '',
    tool         TEXT    NOT NULL,
    target       TEXT    NOT NULL DEFAULT '',
    effect       TEXT    NOT NULL CHECK (effect IN ('allow', 'ask', 'block')),
    note         TEXT    NOT NULL DEFAULT '',
    updated_by   INTEGER,
    updated_at   TEXT    NOT NULL,
    UNIQUE (household_id, scope_kind, scope_id, tool, target)
);
INSERT INTO cc_tool_rules_new (id, household_id, scope_kind, scope_id, tool, target, effect, note, updated_by, updated_at)
SELECT id, household_id, scope_kind, scope_id, tool, target, effect, note, updated_by, updated_at
FROM cc_tool_rules;
DROP TABLE cc_tool_rules;
ALTER TABLE cc_tool_rules_new RENAME TO cc_tool_rules;

ALTER TABLE cc_errand_plans ADD COLUMN schedule_id TEXT;

-- +goose Down
ALTER TABLE cc_errand_plans DROP COLUMN schedule_id;
CREATE TABLE cc_tool_rules_old (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id TEXT    NOT NULL,
    scope_kind   TEXT    NOT NULL DEFAULT 'household' CHECK (scope_kind IN ('household', 'goal', 'watch')),
    scope_id     TEXT    NOT NULL DEFAULT '',
    tool         TEXT    NOT NULL,
    target       TEXT    NOT NULL DEFAULT '',
    effect       TEXT    NOT NULL CHECK (effect IN ('allow', 'ask', 'block')),
    note         TEXT    NOT NULL DEFAULT '',
    updated_by   INTEGER,
    updated_at   TEXT    NOT NULL,
    UNIQUE (household_id, scope_kind, scope_id, tool, target)
);
INSERT INTO cc_tool_rules_old (id, household_id, scope_kind, scope_id, tool, target, effect, note, updated_by, updated_at)
SELECT id, household_id, scope_kind, scope_id, tool, target, effect, note, updated_by, updated_at
FROM cc_tool_rules WHERE scope_kind <> 'schedule';
DROP TABLE cc_tool_rules;
ALTER TABLE cc_tool_rules_old RENAME TO cc_tool_rules;
