-- +goose Up
-- A maintenance window is planned work on some monitors. While one is in
-- effect, its monitors are 'maintenance': their checks keep running and are
-- recorded (marked maintenance), but they make no status changes, events or
-- alerts, and they are left out of the rollups, so the time doesn't count
-- toward uptime.
--
-- starts_at is a wall-clock time in time_zone, not an instant, so a weekly
-- window at 02:00 stays at 02:00 local time across DST changes. For a
-- recurring window it is the first day the series runs and the time of day
-- each occurrence starts. Occurrences are computed in Go
-- (internal/maintenance/schedule); nothing is expanded into rows.
-- running_since is the start of the occurrence in effect as last applied,
-- so a start or end is announced once, also across restarts.
-- ended_occurrence is the start of an occurrence ended early ("end now"),
-- which then no longer counts; later occurrences still do.
CREATE TABLE maintenance_windows (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title            text        NOT NULL CHECK (title <> ''),
    description      text        NOT NULL DEFAULT '',
    recurrence       text        NOT NULL CHECK (recurrence IN ('once', 'daily', 'weekly', 'monthly')),
    starts_at        timestamp   NOT NULL,
    duration_minutes integer     NOT NULL CHECK (duration_minutes > 0),
    weekdays         integer[]   NOT NULL DEFAULT '{}' CHECK (weekdays <@ '{0,1,2,3,4,5,6}'),
    day_of_month     integer     CHECK (day_of_month BETWEEN 1 AND 31),
    time_zone        text        NOT NULL CHECK (time_zone <> ''),
    enabled          boolean     NOT NULL DEFAULT true,
    notify           boolean     NOT NULL DEFAULT false,
    running_since    timestamptz,
    ended_occurrence timestamptz,
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    CHECK ((recurrence = 'weekly') = (cardinality(weekdays) > 0)),
    CHECK ((recurrence = 'monthly') = (day_of_month IS NOT NULL))
);

-- What a window covers: a monitor, or every monitor run from a location
-- (an agent's id, or 'master' for this backend). Each row is one of the two.
CREATE TABLE maintenance_monitors (
    window_id  bigint NOT NULL REFERENCES maintenance_windows (id) ON DELETE CASCADE,
    monitor_id bigint REFERENCES monitors (id) ON DELETE CASCADE,
    location   text   CHECK (location <> ''),
    CHECK ((monitor_id IS NULL) <> (location IS NULL))
);
CREATE UNIQUE INDEX maintenance_monitors_window_monitor ON maintenance_monitors (window_id, monitor_id) WHERE monitor_id IS NOT NULL;
CREATE UNIQUE INDEX maintenance_monitors_window_location ON maintenance_monitors (window_id, location) WHERE location IS NOT NULL;
CREATE INDEX maintenance_monitors_monitor ON maintenance_monitors (monitor_id) WHERE monitor_id IS NOT NULL;

-- A monitor in a window in effect is 'maintenance'.
ALTER TABLE monitors DROP CONSTRAINT monitors_status_check;
ALTER TABLE monitors ADD CONSTRAINT monitors_status_check
    CHECK (status IN ('pending', 'up', 'down', 'paused', 'maintenance'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_from_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_from_status_check
    CHECK (from_status IN ('pending', 'up', 'down', 'paused', 'maintenance'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_to_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_to_status_check
    CHECK (to_status IN ('pending', 'up', 'down', 'paused', 'maintenance'));

-- A result checked while its monitor was in maintenance: kept as history,
-- left out of the rollups.
ALTER TABLE check_results ADD COLUMN maintenance boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE check_results DROP COLUMN maintenance;
UPDATE monitors SET status = 'pending' WHERE status = 'maintenance';
DELETE FROM monitor_events WHERE from_status = 'maintenance' OR to_status = 'maintenance';
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_to_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_to_status_check
    CHECK (to_status IN ('pending', 'up', 'down', 'paused'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_from_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_from_status_check
    CHECK (from_status IN ('pending', 'up', 'down', 'paused'));
ALTER TABLE monitors DROP CONSTRAINT monitors_status_check;
ALTER TABLE monitors ADD CONSTRAINT monitors_status_check
    CHECK (status IN ('pending', 'up', 'down', 'paused'));
DROP TABLE maintenance_monitors;
DROP TABLE maintenance_windows;
