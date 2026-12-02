-- +goose Up
-- A household admin's node adapter training job (docs/llm/SPEC-tuned-models.md §5 B): a RunPod pod
-- trains a LoRA on the node's tools for the live model (catalog_id, base_sha256), then jarvisd
-- downloads the adapter and its held-out report. tools_json is what the node reported, the job's
-- only input (TM1). status: starting | running | done | failed | cancelled. pod_token is the secret jarvisd and the pod's agent share; it is cleared once the
-- pod is gone. Gone with its node.
CREATE TABLE cc_adapter_jobs (
    id           TEXT NOT NULL PRIMARY KEY,
    household_id TEXT NOT NULL,
    node_id      TEXT NOT NULL REFERENCES cc_nodes (node_id) ON DELETE CASCADE,
    catalog_id   TEXT NOT NULL,
    base_sha256  TEXT NOT NULL,
    tools_json   TEXT NOT NULL,
    cap_usd      REAL NOT NULL,
    pod_id       TEXT NOT NULL DEFAULT '',
    pod_token    TEXT NOT NULL DEFAULT '',
    usd_per_hour REAL NOT NULL DEFAULT 0,
    status       TEXT NOT NULL DEFAULT 'starting',
    step         TEXT NOT NULL DEFAULT '',
    error        TEXT NOT NULL DEFAULT '',
    report       TEXT NOT NULL DEFAULT '',
    adapter_path TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    finished_at  TEXT
);
CREATE INDEX cc_adapter_jobs_node ON cc_adapter_jobs (node_id, created_at);

-- +goose Down
DROP TABLE cc_adapter_jobs;
