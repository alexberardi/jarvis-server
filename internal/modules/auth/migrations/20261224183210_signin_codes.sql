-- QR sign-in codes (N2, docs/SIMPLE-SETUP.md): a signed-in user shows a short-lived code as a QR
-- and the phone app redeems it once to sign in as them. Only the sha256 of the code is stored.

-- +goose Up
CREATE TABLE auth_signin_codes (
    code_hash  TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES auth_users (id) ON DELETE CASCADE,
    expires_at TEXT    NOT NULL,
    used_at    TEXT,
    created_at TEXT    NOT NULL
);
CREATE INDEX auth_signin_codes_user_id ON auth_signin_codes (user_id);

-- +goose Down
DROP TABLE auth_signin_codes;
