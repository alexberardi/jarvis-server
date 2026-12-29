-- +goose Up
-- An add-on's real check that passed for a person (docs/SETUP-PARITY.md, build item 3): the home
-- checklist ticks an inbox or calendar set up with an app password, which leaves no sign-in here.
CREATE TABLE cc_addon_checks (
    node_id   TEXT NOT NULL REFERENCES cc_nodes (node_id) ON DELETE CASCADE,
    package   TEXT NOT NULL,
    user_id   INTEGER NOT NULL,
    passed_at TEXT NOT NULL,
    PRIMARY KEY (node_id, package, user_id)
);
CREATE INDEX ix_cc_addon_checks_user ON cc_addon_checks (user_id);

-- +goose Down
DROP TABLE cc_addon_checks;
