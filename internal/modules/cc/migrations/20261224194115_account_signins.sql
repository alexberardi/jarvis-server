-- Shared sign-in with Google and Microsoft (docs/SIMPLE-SETUP.md S6, N1; decision
-- 2026-12-24-shared-sign-in). cc_account_signins: a member's sign-in with a provider in one
-- household. secret_enc is the client it signed in with and its tokens, encrypted with cc's
-- token cipher, never returned; scopes is what the provider granted, space-separated.
-- cc_provider_scopes: what each node's installed packages ask of a provider, per package, as the
-- node last reported it ('' when the node didn't say which package); a member's sign-in asks for
-- what the household's shared nodes and their own desktop agents report. Deleted with the node.
-- +goose Up
CREATE TABLE cc_account_signins (
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    provider      TEXT    NOT NULL CHECK (provider IN ('google', 'microsoft')),
    email         TEXT    NOT NULL DEFAULT '',
    scopes        TEXT    NOT NULL DEFAULT '',
    secret_enc    TEXT    NOT NULL,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    PRIMARY KEY (household_id, user_id, provider)
);
CREATE TABLE cc_provider_scopes (
    household_id  TEXT NOT NULL,
    node_id       TEXT NOT NULL REFERENCES cc_nodes (node_id) ON DELETE CASCADE,
    package       TEXT NOT NULL DEFAULT '',
    provider      TEXT NOT NULL,
    scopes        TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    PRIMARY KEY (node_id, package, provider)
);

-- +goose Down
DROP TABLE cc_provider_scopes;
DROP TABLE cc_account_signins;
