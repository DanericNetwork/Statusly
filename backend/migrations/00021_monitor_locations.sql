-- +goose Up
-- A monitor can run from several locations (the master and agents), each
-- with its own row in monitor_locations. confirmation is the rule that
-- derives the monitor's status from theirs (internal/check/state): 'any'
-- location down is enough, a 'quorum' (more than half) or 'all' of them.
-- An offline agent's location doesn't count. With one location every rule
-- gives that location's status.
ALTER TABLE monitors
    ADD COLUMN confirmation text NOT NULL DEFAULT 'quorum' CHECK (confirmation IN ('any', 'quorum', 'all'));

-- 'degraded': some locations are down, but not enough for the rule. It
-- sends no alert.
ALTER TABLE monitors DROP CONSTRAINT monitors_status_check;
ALTER TABLE monitors ADD CONSTRAINT monitors_status_check
    CHECK (status IN ('pending', 'up', 'down', 'degraded', 'paused', 'maintenance'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_from_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_from_status_check
    CHECK (from_status IN ('pending', 'up', 'down', 'degraded', 'paused', 'maintenance'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_to_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_to_status_check
    CHECK (to_status IN ('pending', 'up', 'down', 'degraded', 'paused', 'maintenance'));

-- Whether the monitor counted as down when this result came in: its rule
-- applied to the newest result of each of its locations. Uptime counts
-- this rather than the result's own status, so one location's network
-- doesn't cost uptime. Every result so far came from a monitor's only
-- location, so it counted as down exactly when it was down.
ALTER TABLE check_results ADD COLUMN monitor_down boolean NOT NULL DEFAULT false;
UPDATE check_results SET monitor_down = true WHERE status = 'down';
-- The results of one location of a monitor, for the location filter.
CREATE INDEX check_results_monitor_source_checked_at ON check_results (monitor_id, source, checked_at DESC);

-- Response times per location, built with check_rollups from the same
-- results: check_rollups keeps the uptime of the monitor as a whole, this
-- table the latency each location measured. checks counts the location's
-- results in the bucket.
CREATE TABLE check_location_rollups (
    monitor_id     bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    location       text             NOT NULL CHECK (location <> ''),
    period         text             NOT NULL CHECK (period IN ('hour', 'day')),
    bucket_start   timestamptz      NOT NULL,
    checks         integer          NOT NULL CHECK (checks > 0),
    latency_count  integer          NOT NULL CHECK (latency_count >= 0 AND latency_count <= checks),
    latency_avg_ms double precision,
    latency_min_ms integer,
    latency_max_ms integer,
    latency_p95_ms double precision,
    PRIMARY KEY (monitor_id, period, bucket_start, location)
);
-- Pruning old rollups.
CREATE INDEX check_location_rollups_period_bucket_start ON check_location_rollups (period, bucket_start);

-- The rollups so far each came from one location: the source of a result
-- in the bucket while results are kept, else where the monitor runs from
-- now.
INSERT INTO check_location_rollups (
    monitor_id, location, period, bucket_start, checks, latency_count,
    latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
)
SELECT
    r.monitor_id,
    coalesce(
        (SELECT c.source FROM check_results c
         WHERE c.monitor_id = r.monitor_id AND c.checked_at >= r.bucket_start
           AND c.checked_at < r.bucket_start + CASE r.period WHEN 'hour' THEN interval '1 hour' ELSE interval '24 hours' END
           AND NOT c.maintenance
         ORDER BY c.checked_at DESC
         LIMIT 1),
        (SELECT l.location FROM monitor_locations l WHERE l.monitor_id = r.monitor_id ORDER BY l.location LIMIT 1),
        'master'
    ),
    r.period, r.bucket_start, r.checks, r.latency_count,
    r.latency_avg_ms, r.latency_min_ms, r.latency_max_ms, r.latency_p95_ms
FROM check_rollups r;

-- +goose Down
DROP TABLE check_location_rollups;
DROP INDEX check_results_monitor_source_checked_at;
ALTER TABLE check_results DROP COLUMN monitor_down;
UPDATE monitors SET status = 'up' WHERE status = 'degraded';
DELETE FROM monitor_events WHERE from_status = 'degraded' OR to_status = 'degraded';
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_to_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_to_status_check
    CHECK (to_status IN ('pending', 'up', 'down', 'paused', 'maintenance'));
ALTER TABLE monitor_events DROP CONSTRAINT monitor_events_from_status_check;
ALTER TABLE monitor_events ADD CONSTRAINT monitor_events_from_status_check
    CHECK (from_status IN ('pending', 'up', 'down', 'paused', 'maintenance'));
ALTER TABLE monitors DROP CONSTRAINT monitors_status_check;
ALTER TABLE monitors ADD CONSTRAINT monitors_status_check
    CHECK (status IN ('pending', 'up', 'down', 'paused', 'maintenance'));
ALTER TABLE monitors DROP COLUMN confirmation;
