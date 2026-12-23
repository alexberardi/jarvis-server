-- Jarvis as an MCP server (docs/autonomy/SKILLS-AND-MCP-SERVER.md M3): a member's personal
-- access tokens. A token is one member in one household; only its SHA-256 is kept (token_hash),
-- the token itself is shown once. expires_at NULL: never expires. A revoked token's row is
-- deleted. last_used_at is updated at most once a minute.
-- +goose Up
CREATE TABLE cc_mcp_tokens (
    id            TEXT    PRIMARY KEY,           -- mt_<16 hex>
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    name          TEXT    NOT NULL,
    token_hash    TEXT    NOT NULL UNIQUE,
    created_at    TEXT    NOT NULL,
    expires_at    TEXT,
    last_used_at  TEXT
);
CREATE INDEX cc_mcp_tokens_member ON cc_mcp_tokens (household_id, user_id);

-- +goose Down
DROP TABLE cc_mcp_tokens;
