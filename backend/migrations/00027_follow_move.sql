-- +goose Up
-- Agents follow the master to its new address after a move.
--
-- announced_at is set once the admin of the old master confirmed the new
-- URL (instance.moved_to) and the new server proved it is this instance:
-- from then on the agent API answers every agent with a signed message
-- naming the new URL. Cancelling the move clears it.
ALTER TABLE instance ADD COLUMN announced_at timestamptz;
-- A restore now takes over the id the export names (unlike what 00024
-- says): the restored server is the same instance, which agents check
-- before they follow a move to it.
--
-- restored_at is when an export was restored on this server, so the agents
-- page can show which agents reconnected since.
ALTER TABLE instance ADD COLUMN restored_at timestamptz;

-- moved_told_at is when the old master first told the agent the new URL.
-- It never leaves with an export.
ALTER TABLE agents ADD COLUMN moved_told_at timestamptz;

-- +goose Down
ALTER TABLE agents DROP COLUMN moved_told_at;
ALTER TABLE instance DROP COLUMN restored_at;
ALTER TABLE instance DROP COLUMN announced_at;
