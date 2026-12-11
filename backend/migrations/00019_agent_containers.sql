-- +goose Up
-- The Docker containers on an agent's host, by name, as the agent last
-- reported them (PUT /api/agent/v1/containers), so the monitor editor can
-- offer them for a docker monitor. NULL until the agent reports.
-- containers_error says why the agent couldn't list them, such as no access
-- to the Docker socket; containers is empty then.
ALTER TABLE agents
    ADD COLUMN containers       text[],
    ADD COLUMN containers_error text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agents
    DROP COLUMN containers_error,
    DROP COLUMN containers;
