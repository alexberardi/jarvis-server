-- Loop item #125 (decision 2026-12-24-shared-sign-in, rule A): a node serves every member's
-- sign-in (and its packages' scopes count for every member) only when an admin or the admin
-- key set it up. cc_provisioning_tokens.shared is decided when the token is minted; register
-- copies it to cc_nodes.shared. Nothing a node reports (heartbeat, /nodes/register) writes it.
-- Existing nodes (and legacy imports) stay NULL, owner-only, until Start decides (backfillShared):
-- it needs the owner's role, and a migration can't read auth's tables.
-- +goose Up
ALTER TABLE cc_provisioning_tokens ADD COLUMN shared INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cc_nodes ADD COLUMN shared INTEGER;

-- +goose Down
ALTER TABLE cc_nodes DROP COLUMN shared;
ALTER TABLE cc_provisioning_tokens DROP COLUMN shared;
