-- +goose Up
-- Check results summed up per monitor per hour and per UTC day, so uptime
-- and latency over weeks or months read a few hundred rows instead of every
-- check. The build_rollups housekeeping job fills it from check_results and
-- rebuilds recent buckets, the current one included, on every run.
-- latency_count is how many of the checks measured a latency, so averages
-- over several buckets can be weighted by it.
CREATE TABLE check_rollups (
    monitor_id     bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    period         text             NOT NULL CHECK (period IN ('hour', 'day')),
    bucket_start   timestamptz      NOT NULL,
    checks         integer          NOT NULL CHECK (checks > 0),
    up             integer          NOT NULL CHECK (up >= 0 AND up <= checks),
    latency_count  integer          NOT NULL CHECK (latency_count >= 0 AND latency_count <= checks),
    latency_avg_ms double precision,
    latency_min_ms integer,
    latency_max_ms integer,
    latency_p95_ms double precision,
    PRIMARY KEY (monitor_id, period, bucket_start)
);
-- Every monitor over a time range: the dashboard summary, the newest
-- bucket, and pruning old rollups.
CREATE INDEX check_rollups_period_bucket_start ON check_rollups (period, bucket_start);

-- +goose Down
DROP TABLE check_rollups;
