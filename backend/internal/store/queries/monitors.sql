-- name: ListMonitors :many
SELECT * FROM monitors ORDER BY lower(name), id;

-- name: GetMonitor :one
SELECT * FROM monitors WHERE id = $1;

-- name: GetMonitorForUpdate :one
-- Locks the row until the transaction ends, so two changes to one monitor
-- don't overwrite each other.
SELECT * FROM monitors WHERE id = $1 FOR UPDATE;

-- name: CreateMonitor :one
INSERT INTO monitors (
    name, type, config, interval_seconds, timeout_seconds, retries, tags,
    push_token, push_token_hash, status_since, created_at, updated_at
) VALUES (
    sqlc.arg(name), sqlc.arg(type), sqlc.arg(config), sqlc.arg(interval_seconds),
    sqlc.arg(timeout_seconds), sqlc.arg(retries), sqlc.arg(tags),
    sqlc.narg(push_token), sqlc.narg(push_token_hash),
    sqlc.arg(now), sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: CreateMonitorLocation :exec
INSERT INTO monitor_locations (monitor_id, location, next_run_at)
VALUES ($1, $2, $3);

-- name: UpdateMonitor :one
UPDATE monitors SET
    name = sqlc.arg(name),
    type = sqlc.arg(type),
    config = sqlc.arg(config),
    interval_seconds = sqlc.arg(interval_seconds),
    timeout_seconds = sqlc.arg(timeout_seconds),
    retries = sqlc.arg(retries),
    tags = sqlc.arg(tags),
    push_token = sqlc.narg(push_token),
    push_token_hash = sqlc.narg(push_token_hash),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: SetMonitorPushToken :one
-- A new push token: the old URL stops working at once.
UPDATE monitors
SET push_token = sqlc.arg(push_token), push_token_hash = sqlc.arg(push_token_hash), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: GetMonitorIDByPushToken :one
SELECT id FROM monitors WHERE push_token_hash = $1;

-- name: ShortenMonitorRuns :exec
-- A shorter interval applies from now, not only after the old one ends.
-- wait_seconds is the interval, plus the grace for a push monitor.
UPDATE monitor_locations
SET next_run_at = least(next_run_at, sqlc.arg(now)::timestamptz + make_interval(secs => sqlc.arg(wait_seconds)::integer))
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: SetMonitorRuns :exec
-- Moves every location of a monitor to the same next run, such as a push
-- monitor's next deadline after a push.
UPDATE monitor_locations SET next_run_at = sqlc.arg(next_run_at)
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: DeleteMonitor :execrows
-- Its locations, results and events go with it.
DELETE FROM monitors WHERE id = $1;

-- name: PauseMonitor :one
UPDATE monitors
SET paused = true, status = 'paused', status_since = sqlc.arg(now), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ResumeMonitor :one
UPDATE monitors
SET paused = false, status = 'pending', status_since = sqlc.arg(now), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ResetMonitorLocations :exec
-- A resumed monitor starts over: it is checked at next_run_at (at once, or
-- a push monitor's first deadline), and goes down only after its retries
-- fail again.
UPDATE monitor_locations
SET status = 'pending', failures = 0, next_run_at = sqlc.arg(next_run_at)
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: InsertMonitorEvent :exec
INSERT INTO monitor_events (monitor_id, from_status, to_status, at, message)
VALUES ($1, $2, $3, $4, $5);

-- name: NotifyMonitorsChanged :exec
-- Sent inside the write's transaction, so the check engine hears it on
-- commit. The payload is the monitor's id.
SELECT pg_notify('monitors_changed', sqlc.arg(monitor_id)::text);

-- name: ClaimDueChecks :many
-- Takes up to max_checks due locations and moves each next_run_at one
-- interval ahead in the same statement, so two workers never take the same
-- row, and a worker that dies mid-check delays the monitor by at most one
-- interval. Paused monitors are never taken.
WITH due AS (
    SELECT l.monitor_id
    FROM monitor_locations l
    JOIN monitors m ON m.id = l.monitor_id
    WHERE l.location = sqlc.arg(location) AND l.next_run_at <= sqlc.arg(now) AND NOT m.paused
    ORDER BY l.next_run_at
    LIMIT sqlc.arg(max_checks)
    FOR UPDATE OF l SKIP LOCKED
)
UPDATE monitor_locations l
SET next_run_at = sqlc.arg(now)::timestamptz + make_interval(secs => m.interval_seconds)
FROM due, monitors m
WHERE l.monitor_id = due.monitor_id AND l.location = sqlc.arg(location) AND m.id = l.monitor_id
RETURNING l.monitor_id, m.type, m.config, m.timeout_seconds;

-- name: NextDueCheck :one
-- When the next location is due, to sleep until then.
SELECT l.next_run_at
FROM monitor_locations l
JOIN monitors m ON m.id = l.monitor_id
WHERE l.location = $1 AND NOT m.paused
ORDER BY l.next_run_at
LIMIT 1;

-- name: GetMonitorLocationForUpdate :one
SELECT * FROM monitor_locations WHERE monitor_id = $1 AND location = $2 FOR UPDATE;

-- name: SetMonitorLocationState :exec
UPDATE monitor_locations SET status = $3, failures = $4
WHERE monitor_id = $1 AND location = $2;

-- name: ListMonitorLocationStates :many
SELECT status FROM monitor_locations WHERE monitor_id = $1 ORDER BY location;

-- name: ListLatestLocationResults :many
-- Each location of a monitor with its newest result, if any, for a monitor
-- leaving maintenance. The lateral walks the (monitor_id, checked_at)
-- index back from the newest result; with one location it reads one row.
SELECT l.location, r.status AS result_status, r.message AS result_message
FROM monitor_locations l
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE l.monitor_id = $1
ORDER BY l.location;

-- name: SetMonitorStatus :exec
-- The status changes on its own, so updated_at, which follows the
-- settings, stays.
UPDATE monitors SET status = sqlc.arg(status), status_since = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: InsertCheckResult :exec
INSERT INTO check_results (monitor_id, checked_at, status, latency_ms, message, source, maintenance)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: NotifyCheckResult :exec
-- Sent inside the result's transaction. The payload is a small JSON object.
SELECT pg_notify('check_result', sqlc.arg(payload)::text);

-- name: NotifyMonitorState :exec
-- Sent inside the transaction that changes a monitor's status.
SELECT pg_notify('monitor_state', sqlc.arg(payload)::text);
