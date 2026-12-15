-- MCP connectors (ALWAYS-ON.md G7, decision 2026-12-15-mcp-connectors): a member's remote MCP
-- servers, each acting only for that member (Q3). auth is how jarvisd signs in: none or a key
-- sent as a bearer token (Q11; OAuth comes with slice 2); secret_enc is the key, encrypted at
-- rest with cc's token cipher (Q2), never returned. tools is the JSON list of the server's tools
-- as last listed, with the member's switches (Q4). Deleted with the member's account.
-- +goose Up
CREATE TABLE cc_connectors (
    id            TEXT    PRIMARY KEY,           -- cn_<16 hex>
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

-- +goose Down
DROP TABLE cc_connectors;
