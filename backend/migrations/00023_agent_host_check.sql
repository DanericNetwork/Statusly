-- +goose Up
-- An agent can be "publicly reachable": a linked monitor checks its host
-- from outside (ping, TCP or HTTP, from the master and other agents), so
-- that when the agent stops calling, Statusly can tell a server that is
-- down from an agent (or its connection) that stopped. The monitor points
-- at its agent and goes when the agent goes; an agent has at most one.
ALTER TABLE monitors ADD COLUMN host_of_agent bigint UNIQUE REFERENCES agents (id) ON DELETE CASCADE;

-- offline_since is when the agent was last marked offline, NULL while it
-- is online. host_probe is what the check of its host said for that
-- offline spell: '' (no check: it is online, or has no host monitor),
-- 'pending' (the offline alert waits for the answer), 'reachable',
-- 'unreachable' or 'unknown' (no location could say in time).
ALTER TABLE agents
    ADD COLUMN offline_since timestamptz,
    ADD COLUMN host_probe text NOT NULL DEFAULT ''
        CHECK (host_probe IN ('', 'pending', 'reachable', 'unreachable', 'unknown'));

-- Every change of an agent's status, and each answer of the check of its
-- host when it went offline, for the agent's timeline.
CREATE TABLE agent_events (
    id       bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id bigint      NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    kind     text        NOT NULL CHECK (kind IN ('online', 'offline', 'host_reachable', 'host_unreachable', 'host_unknown')),
    at       timestamptz NOT NULL,
    message  text        NOT NULL DEFAULT ''
);
CREATE INDEX agent_events_agent_at ON agent_events (agent_id, at DESC);

-- +goose Down
DROP TABLE agent_events;
ALTER TABLE agents DROP COLUMN host_probe, DROP COLUMN offline_since;
ALTER TABLE monitors DROP COLUMN host_of_agent;
