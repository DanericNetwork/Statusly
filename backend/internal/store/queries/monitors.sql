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
    status_since, created_at, updated_at
) VALUES (
    sqlc.arg(name), sqlc.arg(type), sqlc.arg(config), sqlc.arg(interval_seconds),
    sqlc.arg(timeout_seconds), sqlc.arg(retries), sqlc.arg(tags),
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
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ShortenMonitorRuns :exec
-- A shorter interval applies from now, not only after the old one ends.
UPDATE monitor_locations
SET next_run_at = least(next_run_at, sqlc.arg(now)::timestamptz + make_interval(secs => sqlc.arg(interval_seconds)::integer))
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
-- A resumed monitor starts over: it is checked at once, and goes down only
-- after its retries fail again.
UPDATE monitor_locations
SET status = 'pending', failures = 0, next_run_at = sqlc.arg(now)
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: InsertMonitorEvent :exec
INSERT INTO monitor_events (monitor_id, from_status, to_status, at, message)
VALUES ($1, $2, $3, $4, $5);

-- name: NotifyMonitorsChanged :exec
-- Sent inside the write's transaction, so the check engine hears it on
-- commit. The payload is the monitor's id.
SELECT pg_notify('monitors_changed', sqlc.arg(monitor_id)::text);
