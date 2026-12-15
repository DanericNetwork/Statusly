-- +goose Up
-- A test of a monitor draft that an agent runs once, for the monitor
-- editor's Test from an agent's location. The request that queued it waits
-- for the result and deletes the row; a row left behind by a backend that
-- stopped meanwhile is deleted by the next test queued. config is sealed
-- like monitors.config. expires_at is when an agent may no longer claim it;
-- claimed_at is when the agent took it, and the result columns are set
-- once it answered (finished_at).
CREATE TABLE agent_tests (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    agent_id        bigint      NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    type            text        NOT NULL CHECK (type <> ''),
    config          jsonb       NOT NULL CHECK (jsonb_typeof(config) = 'object'),
    timeout_seconds integer     NOT NULL CHECK (timeout_seconds > 0),
    created_at      timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    claimed_at      timestamptz,
    finished_at     timestamptz,
    status          text        CHECK (status IN ('up', 'down')),
    latency_ms      integer,
    message         text        NOT NULL DEFAULT ''
);

CREATE INDEX agent_tests_unclaimed ON agent_tests (agent_id) WHERE claimed_at IS NULL;

-- +goose Down
DROP TABLE agent_tests;
