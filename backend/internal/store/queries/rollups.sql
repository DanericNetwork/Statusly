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
-- Results checked during maintenance are left out, like paused time, so
-- maintenance counts toward neither uptime nor latency. A result counts as
-- up unless the monitor as a whole counted as down (monitor_down), so a
-- location that fails alone costs no uptime.
INSERT INTO check_rollups (
    monitor_id, period, bucket_start, checks, up, latency_count,
    latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
)
SELECT
    monitor_id,
    sqlc.arg(period)::text,
    date_trunc(sqlc.arg(period)::text, checked_at, 'UTC'),
    count(*),
    count(*) FILTER (WHERE NOT monitor_down),
    count(latency_ms),
    avg(latency_ms),
    min(latency_ms),
    max(latency_ms),
    percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)
FROM check_results
WHERE checked_at >= sqlc.arg(since) AND NOT maintenance
GROUP BY monitor_id, date_trunc(sqlc.arg(period)::text, checked_at, 'UTC')
ON CONFLICT (monitor_id, period, bucket_start) DO UPDATE SET
    checks = EXCLUDED.checks,
    up = EXCLUDED.up,
    latency_count = EXCLUDED.latency_count,
    latency_avg_ms = EXCLUDED.latency_avg_ms,
    latency_min_ms = EXCLUDED.latency_min_ms,
    latency_max_ms = EXCLUDED.latency_max_ms,
    latency_p95_ms = EXCLUDED.latency_p95_ms;

-- name: BuildCheckLocationRollups :execrows
-- (Re)builds the response times of each location of every bucket of the
-- period from since on, like BuildCheckRollups.
INSERT INTO check_location_rollups (
    monitor_id, location, period, bucket_start, checks, latency_count,
    latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
)
SELECT
    monitor_id,
    source,
    sqlc.arg(period)::text,
    date_trunc(sqlc.arg(period)::text, checked_at, 'UTC'),
    count(*),
    count(latency_ms),
    avg(latency_ms),
    min(latency_ms),
    max(latency_ms),
    percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)
FROM check_results
WHERE checked_at >= sqlc.arg(since) AND NOT maintenance
GROUP BY monitor_id, source, date_trunc(sqlc.arg(period)::text, checked_at, 'UTC')
ON CONFLICT (monitor_id, period, bucket_start, location) DO UPDATE SET
    checks = EXCLUDED.checks,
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

-- name: PruneCheckLocationRollups :execrows
DELETE FROM check_location_rollups WHERE bucket_start < sqlc.arg(before);

-- name: ListCheckRollups :many
-- One monitor's buckets of one period from since on: the primary key
-- covers it.
SELECT bucket_start, checks, up, latency_count, latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
FROM check_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND period = sqlc.arg(period) AND bucket_start >= sqlc.arg(since)
ORDER BY bucket_start;

-- name: ListCheckLocationRollups :many
-- One monitor's response times per location, in buckets of one period
-- from since on: master first, then the agents by id, each oldest first.
SELECT location, bucket_start, latency_avg_ms, latency_min_ms, latency_max_ms, latency_p95_ms
FROM check_location_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND period = sqlc.arg(period) AND bucket_start >= sqlc.arg(since)
ORDER BY location <> 'master', length(location), location, bucket_start;

-- name: ListCheckResultsSince :many
SELECT checked_at, source, latency_ms, monitor_down
FROM check_results
WHERE monitor_id = sqlc.arg(monitor_id) AND checked_at > sqlc.arg(since)
ORDER BY checked_at;

-- name: MonitorSummary :many
-- Every monitor with its status, its newest result, and its checks over two
-- windows: the hourly buckets from hours_since on and the daily ones from
-- days_since on. The newest result is one lookup per monitor on its
-- (monitor_id, checked_at) index, never a scan of all results. The lateral
-- finds only its id and check_results is joined on that, because sqlc
-- reads a left-joined table's columns as nullable but not a subquery's.
SELECT
    m.id,
    m.name,
    m.type,
    m.config,
    m.public_url,
    m.status,
    m.status_since,
    coalesce(h.checks, 0)::bigint AS hour_checks,
    coalesce(h.up, 0)::bigint AS hour_up,
    coalesce(d.checks, 0)::bigint AS day_checks,
    coalesce(d.up, 0)::bigint AS day_up,
    l.checked_at AS last_checked_at,
    l.status AS last_status,
    l.latency_ms AS last_latency_ms,
    l.message AS last_message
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
LEFT JOIN LATERAL (
    SELECT r.id
    FROM check_results r
    WHERE r.monitor_id = m.id
    ORDER BY r.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results l ON l.id = newest.id
ORDER BY lower(m.name), m.id;

-- name: ListHourlyRollupsSince :many
-- Every monitor's hourly buckets from since on, for the summary's uptime
-- bar: the (period, bucket_start) index covers it.
SELECT monitor_id, bucket_start, checks, up
FROM check_rollups
WHERE period = 'hour' AND bucket_start >= sqlc.arg(since)
ORDER BY monitor_id, bucket_start;

-- name: AddRollupBackfill :exec
-- Results checked at or after since arrived too late for the regular
-- builds; the next build starts from there.
INSERT INTO check_rollup_backfill (since) VALUES ($1);

-- name: TakeRollupBackfill :many
-- Hands the waiting backfills to a build. The build runs in the same
-- transaction, so a failed build leaves them for the next one.
DELETE FROM check_rollup_backfill RETURNING since;
