-- RedDragon Phase 2F (ported from AntiFox, AGPL-3.0): per-task egress override.
-- '' = follow the global capture/upstream configuration | direct = the task's
-- Bash traffic leaves WITHOUT the capture proxy (uncaptured) | proxy = force
-- Bash through the global egress proxy even when capture is off (uncaptured).
-- Scope authorization (target gate, intercept rules) is unaffected: those gate
-- tool calls, not network routes.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS egress TEXT NOT NULL DEFAULT '';
