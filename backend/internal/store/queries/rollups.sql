-- name: NewestHourlyRollup :one
-- How far the rollups got: the next build starts no later than this.
SELECT bucket_start FROM check_rollups
WHERE period = 'hour'
ORDER BY bucket_start DESC
LIMIT 1;

-- name: OldestCheckResult :one
SELECT checked_at FROM check_results ORDER BY checked_at LIMIT 1;

-- name: MaxMonitorTimeout :one
-- A check is recorded at most this long after its checked_at, so recent
-- buckets can still change for this long.
SELECT coalesce(max(timeout_seconds), 0)::integer AS timeout_seconds FROM monitors;

-- name: BuildCheckRollups :execrows
-- (Re)builds every bucket of the period ('hour' or 'day', in UTC) from the
-- results checked at or after since, which is the start of a bucket. Each
-- bucket is built from all of its results, so building one again is safe.
INSERT INTO check_rollups (
    monitor_id, period, bucket_start, checks, up, latency_count,
    latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
)
SELECT
    monitor_id,
    sqlc.arg(period)::text,
    date_trunc(sqlc.arg(period)::text, checked_at, 'UTC'),
    count(*),
    count(*) FILTER (WHERE status = 'up'),
    count(latency_ms),
    avg(latency_ms),
    min(latency_ms),
    max(latency_ms),
    percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)
FROM check_results
WHERE checked_at >= sqlc.arg(since)
GROUP BY monitor_id, date_trunc(sqlc.arg(period)::text, checked_at, 'UTC')
ON CONFLICT (monitor_id, period, bucket_start) DO UPDATE SET
    checks = EXCLUDED.checks,
    up = EXCLUDED.up,
    latency_count = EXCLUDED.latency_count,
    latency_avg_ms = EXCLUDED.latency_avg_ms,
    latency_min_ms = EXCLUDED.latency_min_ms,
    latency_max_ms = EXCLUDED.latency_max_ms,
    latency_p95_ms = EXCLUDED.latency_p95_ms;

-- name: PruneCheckResults :execrows
-- One batch at a time, so a large backlog never holds one long delete.
DELETE FROM check_results r
WHERE r.id IN (
    SELECT old.id FROM check_results old
    WHERE old.checked_at < sqlc.arg(before)
    LIMIT sqlc.arg(batch)
);

-- name: PruneCheckRollups :execrows
DELETE FROM check_rollups WHERE bucket_start < sqlc.arg(before);

-- name: ListCheckRollups :many
-- One monitor's buckets of one period from since on: the primary key
-- covers it.
SELECT bucket_start, checks, up, latency_count, latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
FROM check_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND period = sqlc.arg(period) AND bucket_start >= sqlc.arg(since)
ORDER BY bucket_start;

-- name: ListCheckResultsSince :many
SELECT checked_at, status, latency_ms
FROM check_results
WHERE monitor_id = sqlc.arg(monitor_id) AND checked_at > sqlc.arg(since)
ORDER BY checked_at;

-- name: MonitorSummary :many
-- Every monitor with its status and its checks over two windows: the
-- hourly buckets from hours_since on and the daily ones from days_since on.
SELECT
    m.id,
    m.name,
    m.status,
    m.status_since,
    coalesce(h.checks, 0)::bigint AS hour_checks,
    coalesce(h.up, 0)::bigint AS hour_up,
    coalesce(d.checks, 0)::bigint AS day_checks,
    coalesce(d.up, 0)::bigint AS day_up
FROM monitors m
LEFT JOIN (
    SELECT c.monitor_id, sum(c.checks) AS checks, sum(c.up) AS up
    FROM check_rollups c
    WHERE c.period = 'hour' AND c.bucket_start >= sqlc.arg(hours_since)
    GROUP BY c.monitor_id
) h ON h.monitor_id = m.id
LEFT JOIN (
    SELECT c.monitor_id, sum(c.checks) AS checks, sum(c.up) AS up
    FROM check_rollups c
    WHERE c.period = 'day' AND c.bucket_start >= sqlc.arg(days_since)
    GROUP BY c.monitor_id
) d ON d.monitor_id = m.id
ORDER BY lower(m.name), m.id;
