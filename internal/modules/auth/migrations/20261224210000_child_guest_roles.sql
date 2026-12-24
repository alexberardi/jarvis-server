-- Child and Guest roles (N10, docs/SIMPLE-SETUP.md): a membership may be 'child' or 'guest', and
-- a guest's has an end date and the capability tags it covers (a JSON list). SQLite can't change
-- a CHECK, so both tables are rebuilt. Invites accept 'child' (the handler refuses 'guest': a
-- guest needs an end date).
-- +goose Up
CREATE TABLE auth_household_memberships_new (
    id           INTEGER PRIMARY KEY,
    household_id TEXT    NOT NULL REFERENCES auth_households (id) ON DELETE CASCADE,
    user_id      INTEGER NOT NULL REFERENCES auth_users (id) ON DELETE CASCADE,
    role         TEXT    NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'power_user', 'admin', 'child', 'guest')),
    expires_at   TEXT,
    scopes       TEXT    NOT NULL DEFAULT '[]',
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (household_id, user_id)
);
INSERT INTO auth_household_memberships_new (id, household_id, user_id, role, created_at, updated_at)
    SELECT id, household_id, user_id, role, created_at, updated_at FROM auth_household_memberships;
DROP TABLE auth_household_memberships;
ALTER TABLE auth_household_memberships_new RENAME TO auth_household_memberships;
CREATE INDEX auth_household_memberships_user_id ON auth_household_memberships (user_id);

CREATE TABLE auth_household_invites_new (
    id                 INTEGER PRIMARY KEY,
    household_id       TEXT    NOT NULL REFERENCES auth_households (id) ON DELETE CASCADE,
    code               TEXT    NOT NULL,
    created_by_user_id INTEGER REFERENCES auth_users (id) ON DELETE SET NULL,
    default_role       TEXT    NOT NULL DEFAULT 'member' CHECK (default_role IN ('member', 'power_user', 'admin', 'child', 'guest')),
    max_uses           INTEGER,
    use_count          INTEGER NOT NULL DEFAULT 0,
    expires_at         TEXT    NOT NULL,
    revoked            INTEGER NOT NULL DEFAULT 0,
    created_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO auth_household_invites_new SELECT id, household_id, code, created_by_user_id, default_role, max_uses,
    use_count, expires_at, revoked, created_at FROM auth_household_invites;
DROP TABLE auth_household_invites;
ALTER TABLE auth_household_invites_new RENAME TO auth_household_invites;
CREATE UNIQUE INDEX auth_household_invites_code ON auth_household_invites (code);
CREATE INDEX auth_household_invites_household_id ON auth_household_invites (household_id);
CREATE INDEX auth_household_invites_created_by_user_id ON auth_household_invites (created_by_user_id);

-- +goose Down
-- A child or guest has no older role: they go (the safe side), rather than becoming members.
CREATE TABLE auth_household_memberships_old (
    id           INTEGER PRIMARY KEY,
    household_id TEXT    NOT NULL REFERENCES auth_households (id) ON DELETE CASCADE,
    user_id      INTEGER NOT NULL REFERENCES auth_users (id) ON DELETE CASCADE,
    role         TEXT    NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'power_user', 'admin')),
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (household_id, user_id)
);
INSERT INTO auth_household_memberships_old SELECT id, household_id, user_id, role, created_at, updated_at
    FROM auth_household_memberships WHERE role IN ('member', 'power_user', 'admin');
DROP TABLE auth_household_memberships;
ALTER TABLE auth_household_memberships_old RENAME TO auth_household_memberships;
CREATE INDEX auth_household_memberships_user_id ON auth_household_memberships (user_id);

CREATE TABLE auth_household_invites_old (
    id                 INTEGER PRIMARY KEY,
    household_id       TEXT    NOT NULL REFERENCES auth_households (id) ON DELETE CASCADE,
    code               TEXT    NOT NULL,
    created_by_user_id INTEGER REFERENCES auth_users (id) ON DELETE SET NULL,
    default_role       TEXT    NOT NULL DEFAULT 'member' CHECK (default_role IN ('member', 'power_user', 'admin')),
    max_uses           INTEGER,
    use_count          INTEGER NOT NULL DEFAULT 0,
    expires_at         TEXT    NOT NULL,
    revoked            INTEGER NOT NULL DEFAULT 0,
    created_at         TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO auth_household_invites_old SELECT id, household_id, code, created_by_user_id, default_role, max_uses,
    use_count, expires_at, revoked, created_at FROM auth_household_invites WHERE default_role IN ('member', 'power_user', 'admin');
DROP TABLE auth_household_invites;
ALTER TABLE auth_household_invites_old RENAME TO auth_household_invites;
CREATE UNIQUE INDEX auth_household_invites_code ON auth_household_invites (code);
CREATE INDEX auth_household_invites_household_id ON auth_household_invites (household_id);
CREATE INDEX auth_household_invites_created_by_user_id ON auth_household_invites (created_by_user_id);
