-- +goose Up
-- One row per housekeeping job: when it last ran and how that went. Each job
-- takes pg_try_advisory_lock first, so only one backend runs it at a time.
CREATE TABLE housekeeping_runs (
    job         text        PRIMARY KEY,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    error       text
);

-- +goose Down
DROP TABLE housekeeping_runs;
