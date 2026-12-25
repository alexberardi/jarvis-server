-- Spotify sign-in (docs/SIMPLE-SETUP.md N11; decision 2026-12-24-shared-sign-in). SQLite can't
-- change a CHECK, so cc_account_signins is rebuilt to take 'spotify'. home = 1 marks the sign-in
-- a household's shared nodes fall back to for a member who hasn't signed in themselves (at most
-- one per household and provider). It lives on the row, so a sign-out or a purge clears it.
-- +goose Up
CREATE TABLE cc_account_signins_new (
    household_id  TEXT    NOT NULL,
    user_id       INTEGER NOT NULL,
    provider      TEXT    NOT NULL CHECK (provider IN ('google', 'microsoft', 'spotify')),
    email         TEXT    NOT NULL DEFAULT '',
    scopes        TEXT    NOT NULL DEFAULT '',
    secret_enc    TEXT    NOT NULL,
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    home          INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (household_id, user_id, provider)
);
INSERT INTO cc_account_signins_new (household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at)
    SELECT household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at FROM cc_account_signins;
DROP TABLE cc_account_signins;
ALTER TABLE cc_account_signins_new RENAME TO cc_account_signins;
CREATE UNIQUE INDEX cc_account_signins_home ON cc_account_signins (household_id, provider) WHERE home = 1;

-- +goose Down
DELETE FROM cc_account_signins WHERE provider NOT IN ('google', 'microsoft');
CREATE TABLE cc_account_signins_old (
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
INSERT INTO cc_account_signins_old SELECT household_id, user_id, provider, email, scopes, secret_enc, created_at, updated_at FROM cc_account_signins;
DROP TABLE cc_account_signins;
ALTER TABLE cc_account_signins_old RENAME TO cc_account_signins;
