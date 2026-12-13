-- +goose Up
-- The built-in agent runs next to the master, from the master's own compose
-- file, so the master's server can be monitored without installing an agent
-- on it. The master makes it and enrolls it itself (internal/agents
-- builtin.go). At most one agent is built in.
ALTER TABLE agents ADD COLUMN builtin boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX agents_builtin ON agents (builtin) WHERE builtin;

-- The row is there once an admin revoked the built-in agent, so the master
-- doesn't make it again until an admin adds it back. It leaves with an
-- export, so a moved master keeps the choice.
CREATE TABLE builtin_agent_removed (
    singleton  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    removed_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE builtin_agent_removed;
DROP INDEX agents_builtin;
ALTER TABLE agents DROP COLUMN builtin;
