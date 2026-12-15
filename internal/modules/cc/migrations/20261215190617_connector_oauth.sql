-- MCP connectors sign in with OAuth too (ALWAYS-ON.md G7 slice 2, Q11): auth gains 'oauth',
-- whose secret_enc is the encrypted sign-in (client, endpoints, tokens). SQLite can't change a
-- CHECK, so the table is rebuilt.
-- +goose Up
CREATE TABLE cc_connectors_new (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    name          TEXT    NOT NULL,
    slug          TEXT    NOT NULL,
    url           TEXT    NOT NULL,
    auth          TEXT    NOT NULL DEFAULT 'none' CHECK (auth IN ('none', 'key', 'oauth')),
    secret_enc    TEXT    NOT NULL DEFAULT '',
    tools         TEXT    NOT NULL DEFAULT '[]',
    last_error    TEXT    NOT NULL DEFAULT '',
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    UNIQUE (household_id, user_id, slug)
);
INSERT INTO cc_connectors_new SELECT id, household_id, user_id, name, slug, url, auth, secret_enc, tools, last_error,
    created_at, updated_at FROM cc_connectors;
DROP TABLE cc_connectors;
ALTER TABLE cc_connectors_new RENAME TO cc_connectors;

-- +goose Down
CREATE TABLE cc_connectors_old (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    name          TEXT    NOT NULL,
    slug          TEXT    NOT NULL,
    url           TEXT    NOT NULL,
    auth          TEXT    NOT NULL DEFAULT 'none' CHECK (auth IN ('none', 'key')),
    secret_enc    TEXT    NOT NULL DEFAULT '',
    tools         TEXT    NOT NULL DEFAULT '[]',
    last_error    TEXT    NOT NULL DEFAULT '',
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    UNIQUE (household_id, user_id, slug)
);
INSERT INTO cc_connectors_old SELECT id, household_id, user_id, name, slug, url, auth, secret_enc, tools, last_error,
    created_at, updated_at FROM cc_connectors WHERE auth != 'oauth';
DROP TABLE cc_connectors;
ALTER TABLE cc_connectors_old RENAME TO cc_connectors;
