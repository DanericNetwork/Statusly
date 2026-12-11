-- name: ListMaintenanceWindows :many
SELECT * FROM maintenance_windows ORDER BY lower(title), id;

-- name: GetMaintenanceWindow :one
SELECT * FROM maintenance_windows WHERE id = $1;

-- name: GetMaintenanceWindowForUpdate :one
-- Locks the row until the transaction ends, so two changes to one window
-- don't overwrite each other.
SELECT * FROM maintenance_windows WHERE id = $1 FOR UPDATE;

-- name: CreateMaintenanceWindow :one
INSERT INTO maintenance_windows (
    title, description, recurrence, starts_at, duration_minutes, weekdays, day_of_month,
    time_zone, enabled, notify, created_at, updated_at
) VALUES (
    sqlc.arg(title), sqlc.arg(description), sqlc.arg(recurrence), sqlc.arg(starts_at),
    sqlc.arg(duration_minutes), sqlc.arg(weekdays), sqlc.narg(day_of_month),
    sqlc.arg(time_zone), sqlc.arg(enabled), sqlc.arg(notify), sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: UpdateMaintenanceWindow :one
-- A changed schedule starts over: an occurrence ended early no longer is.
UPDATE maintenance_windows SET
    title = sqlc.arg(title),
    description = sqlc.arg(description),
    recurrence = sqlc.arg(recurrence),
    starts_at = sqlc.arg(starts_at),
    duration_minutes = sqlc.arg(duration_minutes),
    weekdays = sqlc.arg(weekdays),
    day_of_month = sqlc.narg(day_of_month),
    time_zone = sqlc.arg(time_zone),
    enabled = sqlc.arg(enabled),
    notify = sqlc.arg(notify),
    ended_occurrence = sqlc.narg(ended_occurrence),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteMaintenanceWindow :execrows
-- Its targets go with it.
DELETE FROM maintenance_windows WHERE id = $1;

-- name: EndMaintenanceOccurrence :one
-- "End now": the occurrence that started at ended_occurrence no longer
-- counts.
UPDATE maintenance_windows SET ended_occurrence = sqlc.arg(ended_occurrence)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: SetMaintenanceRunning :exec
-- The start of the occurrence in effect as applied, or null for none.
UPDATE maintenance_windows SET running_since = sqlc.narg(running_since)
WHERE id = sqlc.arg(id);

-- name: ListMaintenanceTargets :many
-- What every window covers: a monitor or a location per row.
SELECT window_id, monitor_id, location FROM maintenance_monitors
ORDER BY window_id, monitor_id, location;

-- name: ListMaintenanceWindowTargets :many
SELECT monitor_id, location FROM maintenance_monitors
WHERE window_id = $1
ORDER BY monitor_id, location;

-- name: DeleteMaintenanceTargets :exec
DELETE FROM maintenance_monitors WHERE window_id = $1;

-- name: AddMaintenanceMonitors :exec
INSERT INTO maintenance_monitors (window_id, monitor_id)
SELECT sqlc.arg(window_id), unnest(sqlc.arg(monitor_ids)::bigint[]);

-- name: AddMaintenanceLocations :exec
INSERT INTO maintenance_monitors (window_id, location)
SELECT sqlc.arg(window_id), unnest(sqlc.arg(locations)::text[]);

-- name: LockMonitorIDs :many
-- Returns which of ids exist, and keeps them from being deleted until the
-- transaction ends, so adding them to a window can't fail halfway.
SELECT id FROM monitors
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR KEY SHARE;

-- name: ListLocationMonitorCounts :many
-- Every location monitors run from, with how many, for the agent picker.
SELECT location, count(*)::bigint AS monitors
FROM monitor_locations
GROUP BY location
ORDER BY location;

-- name: ListCoveredMonitors :many
-- The monitors the windows cover, directly or through a location, with
-- the window that covers each (a monitor may come once per window).
SELECT mm.window_id, mm.monitor_id::bigint AS monitor_id
FROM maintenance_monitors mm
WHERE mm.window_id = ANY(sqlc.arg(window_ids)::bigint[]) AND mm.monitor_id IS NOT NULL
UNION
SELECT mm.window_id, l.monitor_id
FROM maintenance_monitors mm
JOIN monitor_locations l ON l.location = mm.location
WHERE mm.window_id = ANY(sqlc.arg(window_ids)::bigint[])
ORDER BY monitor_id, window_id;

-- name: ListMonitorsInMaintenance :many
SELECT id FROM monitors WHERE status = 'maintenance' ORDER BY id;

-- name: TryMaintenanceLock :one
-- Transaction-level, so one backend at a time applies the windows and
-- announces each start and end once.
SELECT pg_try_advisory_xact_lock(hashtextextended('statusly.maintenance', 0))::boolean AS locked;

-- name: NotifyMaintenanceChanged :exec
-- Sent inside a window write's transaction, so every backend applies the
-- windows again on commit.
SELECT pg_notify('maintenance_changed', '');
