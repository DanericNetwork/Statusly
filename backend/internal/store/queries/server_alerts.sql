-- name: ListServerBreaches :many
-- The breaches going on at one server monitor's location.
SELECT metric, mount, since, alerted_at
FROM server_breaches
WHERE monitor_id = sqlc.arg(monitor_id) AND location = sqlc.arg(location);

-- name: UpsertServerBreach :exec
-- Stores a breach going on; a breach that is stored keeps when it started.
INSERT INTO server_breaches (monitor_id, location, metric, mount, since, alerted_at)
VALUES (sqlc.arg(monitor_id), sqlc.arg(location), sqlc.arg(metric), sqlc.arg(mount), sqlc.arg(since), sqlc.narg(alerted_at))
ON CONFLICT (monitor_id, location, metric, mount) DO UPDATE SET alerted_at = EXCLUDED.alerted_at;

-- name: DeleteServerBreach :exec
DELETE FROM server_breaches
WHERE monitor_id = sqlc.arg(monitor_id) AND location = sqlc.arg(location)
    AND metric = sqlc.arg(metric) AND mount = sqlc.arg(mount);

-- name: GetServerBoot :one
SELECT booted_at FROM server_boots
WHERE monitor_id = sqlc.arg(monitor_id) AND location = sqlc.arg(location);

-- name: SetServerBoot :exec
INSERT INTO server_boots (monitor_id, location, booted_at)
VALUES (sqlc.arg(monitor_id), sqlc.arg(location), sqlc.arg(booted_at))
ON CONFLICT (monitor_id, location) DO UPDATE SET booted_at = EXCLUDED.booted_at;
