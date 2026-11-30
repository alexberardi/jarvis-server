-- +goose Up
-- A node's active LoRA adapter (docs/llm/SPEC-tuned-models.md §5 B.6): a GGUF LoRA file trained
-- on the model file with base_sha256. The LLM engine loads every adapter whose base is its model
-- and applies a node's to that node's conversations. Gone with its node.
CREATE TABLE cc_node_adapters (
    node_id     TEXT NOT NULL PRIMARY KEY REFERENCES cc_nodes (node_id) ON DELETE CASCADE,
    base_sha256 TEXT NOT NULL,
    path        TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX cc_node_adapters_base ON cc_node_adapters (base_sha256);

-- +goose Down
DROP TABLE cc_node_adapters;
