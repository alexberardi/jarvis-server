-- Skills (docs/autonomy/SKILLS-AND-MCP-SERVER.md S1, S2, S4, S5; build order slice 1): a member's
-- plain-language instructions with a name and when to use them, run through the errand planner.
-- visibility 'household' is "Share with the household" (as boards). saved 0 is the generator's
-- draft (the preview card): never matched or listed as a skill until Save. embedding is the
-- skill's "when to use it" and examples (float32 LE, L2-normalised, as memories), NULL until
-- embedded; embedding_model tags it so a model change re-embeds.
-- +goose Up
CREATE TABLE cc_skills (
    id               TEXT    PRIMARY KEY,
    household_id     TEXT    NOT NULL,
    user_id          INTEGER NOT NULL,
    name             TEXT    NOT NULL,
    aliases          TEXT    NOT NULL DEFAULT '[]',
    when_to_use      TEXT    NOT NULL DEFAULT '',
    examples         TEXT    NOT NULL DEFAULT '[]',
    instructions     TEXT    NOT NULL,
    missing          TEXT    NOT NULL DEFAULT '[]',
    visibility       TEXT    NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'household')),
    saved            INTEGER NOT NULL DEFAULT 0,
    -- may_send: the member ticked "may send to others" (S6): its runs' sends to other people
    -- don't ask.
    may_send         INTEGER NOT NULL DEFAULT 0,
    node_id          TEXT    NOT NULL DEFAULT '',
    inbox_item_id    TEXT    NOT NULL DEFAULT '',
    embedding        BLOB,
    embedding_model  TEXT,
    created_at       TEXT    NOT NULL,
    updated_at       TEXT    NOT NULL
);
CREATE INDEX idx_cc_skills_household ON cc_skills (household_id, saved);

-- +goose Down
DROP TABLE cc_skills;
