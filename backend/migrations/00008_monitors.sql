-- +goose Up
-- A monitor is what to check (type and its config), how often and how
-- patiently. The type names a checker in Go code (internal/check), so there
-- is no table of types; config holds that type's own settings and is
-- validated by its checker before it is stored.
-- status is the monitor's overall state, derived from its locations by the
-- check engine. A paused monitor is always 'paused', so the two columns
-- can't disagree.
CREATE TABLE monitors (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name             text        NOT NULL CHECK (name <> ''),
    type             text        NOT NULL CHECK (type <> ''),
    config           jsonb       NOT NULL CHECK (jsonb_typeof(config) = 'object'),
    interval_seconds integer     NOT NULL CHECK (interval_seconds >= 20),
    timeout_seconds  integer     NOT NULL CHECK (timeout_seconds > 0 AND timeout_seconds < interval_seconds),
    retries          integer     NOT NULL CHECK (retries >= 0),
    paused           boolean     NOT NULL DEFAULT false,
    tags             text[]      NOT NULL DEFAULT '{}',
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'up', 'down', 'paused')),
    status_since     timestamptz NOT NULL,
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    CHECK (paused = (status = 'paused'))
);

-- Where a monitor runs from: 'master' (this backend) or an agent's id. For
-- now every monitor has one row, 'master'; agents and checks from several
-- locations add rows, so this table doesn't have to change for them. Each
-- location keeps its own schedule, state and run of failed checks.
-- Workers claim due rows with FOR UPDATE SKIP LOCKED, joined to monitors so
-- paused monitors are never claimed.
CREATE TABLE monitor_locations (
    monitor_id  bigint      NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    location    text        NOT NULL CHECK (location <> ''),
    next_run_at timestamptz NOT NULL,
    status      text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'up', 'down')),
    failures    integer     NOT NULL DEFAULT 0 CHECK (failures >= 0),
    PRIMARY KEY (monitor_id, location)
);
CREATE INDEX monitor_locations_due ON monitor_locations (location, next_run_at);

-- One row per check that ran. source is the location that ran it. Only a
-- short message is kept, never a response body.
CREATE TABLE check_results (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    monitor_id bigint      NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    checked_at timestamptz NOT NULL,
    status     text        NOT NULL CHECK (status IN ('up', 'down')),
    latency_ms integer     CHECK (latency_ms >= 0),
    message    text        NOT NULL DEFAULT '',
    source     text        NOT NULL CHECK (source <> '')
);
-- The latest results of one monitor, and one monitor over a time range.
CREATE INDEX check_results_monitor_checked_at ON check_results (monitor_id, checked_at DESC);
-- Every monitor over a time range, such as pruning old results.
CREATE INDEX check_results_checked_at ON check_results (checked_at);

-- Every change of a monitor's status, pausing and resuming included.
CREATE TABLE monitor_events (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    monitor_id  bigint      NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    from_status text        NOT NULL CHECK (from_status IN ('pending', 'up', 'down', 'paused')),
    to_status   text        NOT NULL CHECK (to_status IN ('pending', 'up', 'down', 'paused')),
    at          timestamptz NOT NULL,
    message     text        NOT NULL DEFAULT ''
);
CREATE INDEX monitor_events_monitor_at ON monitor_events (monitor_id, at DESC);
CREATE INDEX monitor_events_at ON monitor_events (at);

-- +goose Down
DROP TABLE monitor_events;
DROP TABLE check_results;
DROP TABLE monitor_locations;
DROP TABLE monitors;
