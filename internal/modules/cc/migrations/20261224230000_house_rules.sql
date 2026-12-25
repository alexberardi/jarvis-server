-- Per-person house rules (N15, docs/SIMPLE-SETUP.md): one plain sentence per row, optionally for
-- one person (person_id NULL: everyone). On save the model reads the sentence into a limit that
-- is checked before a tool runs (limit_json: {"tools": [...], "actions": [...], "device": ""});
-- limit_json NULL: Jarvis couldn't read it as a limit, so it is guidance for the model only.
-- reading is the plain sentence of how Jarvis read the rule, shown under it.
-- +goose Up
CREATE TABLE cc_house_rules (
    id            TEXT    PRIMARY KEY,           -- hr_<16 hex>
    household_id  TEXT    NOT NULL,
    text          TEXT    NOT NULL,
    person_id     INTEGER,
    limit_json    TEXT,
    reading       TEXT    NOT NULL,
    created_by    INTEGER NOT NULL,
    created_at    TEXT    NOT NULL
);
CREATE INDEX cc_house_rules_household ON cc_house_rules (household_id);

-- +goose Down
DROP TABLE cc_house_rules;
