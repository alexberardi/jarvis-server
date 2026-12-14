-- Goals act (docs/autonomy/ALWAYS-ON.md G4, slice 2): the errands and watches a goal starts
-- carry its id, so their results reach it and Tasks can group them under it. No FK, as the
-- other cc links: a goal's children outlive it.
-- +goose Up
ALTER TABLE cc_errand_plans ADD COLUMN goal_id TEXT;
ALTER TABLE cc_watches ADD COLUMN goal_id TEXT;
CREATE INDEX cc_errand_plans_goal ON cc_errand_plans (goal_id) WHERE goal_id IS NOT NULL;
CREATE INDEX cc_watches_goal ON cc_watches (goal_id) WHERE goal_id IS NOT NULL;

-- +goose Down
DROP INDEX cc_watches_goal;
DROP INDEX cc_errand_plans_goal;
ALTER TABLE cc_watches DROP COLUMN goal_id;
ALTER TABLE cc_errand_plans DROP COLUMN goal_id;
