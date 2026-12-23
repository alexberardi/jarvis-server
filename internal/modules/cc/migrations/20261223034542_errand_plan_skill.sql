-- +goose Up
-- The skill a plan runs (S6, docs/autonomy/SKILLS-AND-MCP-SERVER.md): its steps carry the
-- skill's inline policy scope; skill_may_send is the skill's "may send to others" at the run.
ALTER TABLE cc_errand_plans ADD COLUMN skill_id TEXT;
ALTER TABLE cc_errand_plans ADD COLUMN skill_may_send INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cc_errand_plans DROP COLUMN skill_may_send;
ALTER TABLE cc_errand_plans DROP COLUMN skill_id;
