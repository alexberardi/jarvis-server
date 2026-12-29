-- +goose Up
-- Sealed secret writes (docs/SETUP-PARITY.md, build item 2): a settings:sealed config push keeps
-- its clear envelope here (package, request id, key names, HPKE enc, the sender's user id); the
-- HPKE ciphertext is in ciphertext. jarvisd never has the key to open it.
ALTER TABLE cc_config_pushes ADD COLUMN sealed TEXT;

-- Which of a node's package secrets are set, and the non-sensitive values (Q2), as the node last
-- reported them (PUT /nodes/{id}/secrets/status). Never a sensitive value.
CREATE TABLE cc_node_secrets_status (
    node_id    TEXT PRIMARY KEY REFERENCES cc_nodes (node_id) ON DELETE CASCADE,
    packages   TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE cc_node_secrets_status;
ALTER TABLE cc_config_pushes DROP COLUMN sealed;
