-- name: ListDisplays :many
SELECT * FROM displays ORDER BY lower(name), id;

-- name: GetDisplay :one
SELECT * FROM displays WHERE id = $1;

-- name: GetDisplayForUpdate :one
-- Locks the row until the transaction ends, so two changes to one display,
-- such as two saves of its contents, don't interleave.
SELECT * FROM displays WHERE id = $1 FOR UPDATE;

-- name: CreateDisplay :one
INSERT INTO displays (
    slug, name, template, access, theme, low_power, pixel_shift, alert, alert_repeat_minutes,
    dim_start, dim_end, dim_time_zone, created_at, updated_at
) VALUES (
    sqlc.arg(slug), sqlc.arg(name), sqlc.arg(template), sqlc.arg(access), sqlc.arg(theme),
    sqlc.arg(low_power), sqlc.arg(pixel_shift), sqlc.arg(alert), sqlc.arg(alert_repeat_minutes), sqlc.narg(dim_start), sqlc.narg(dim_end),
    sqlc.narg(dim_time_zone), sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: UpdateDisplay :one
UPDATE displays SET
    slug = sqlc.arg(slug),
    name = sqlc.arg(name),
    template = sqlc.arg(template),
    access = sqlc.arg(access),
    theme = sqlc.arg(theme),
    low_power = sqlc.arg(low_power),
    pixel_shift = sqlc.arg(pixel_shift),
    alert = sqlc.arg(alert),
    alert_repeat_minutes = sqlc.arg(alert_repeat_minutes),
    dim_start = sqlc.narg(dim_start),
    dim_end = sqlc.narg(dim_end),
    dim_time_zone = sqlc.narg(dim_time_zone),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: TouchDisplay :one
-- Marks a display changed when its contents change.
UPDATE displays SET updated_at = sqlc.arg(now) WHERE id = sqlc.arg(id) RETURNING *;

-- name: DeleteDisplay :execrows
-- Its groups, monitor rows and server rows go with it.
DELETE FROM displays WHERE id = $1;

-- name: LockAgents :many
-- Returns which of ids exist, and keeps them from being deleted until the
-- transaction ends, so contents that name them can't fail halfway.
SELECT id FROM agents
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR KEY SHARE;

-- name: DeleteDisplayGroups :exec
-- Removes a display's monitor groups, and their monitor rows with them.
DELETE FROM display_groups WHERE display_id = $1;

-- name: CreateDisplayGroup :one
INSERT INTO display_groups (display_id, name, position)
VALUES ($1, $2, $3)
RETURNING id;

-- name: AddDisplayMonitors :exec
-- Adds a group's monitors in one statement. display_names holds an empty
-- string for a monitor shown under its own name; positions follow the
-- order of the arrays, which have the same length.
INSERT INTO display_monitors (group_id, display_id, monitor_id, display_name, position)
SELECT sqlc.arg(group_id), sqlc.arg(display_id),
    (sqlc.arg(monitor_ids)::bigint[])[i],
    NULLIF((sqlc.arg(display_names)::text[])[i], ''),
    i - 1
FROM generate_subscripts(sqlc.arg(monitor_ids)::bigint[], 1) AS i;

-- name: DeleteDisplayServers :exec
DELETE FROM display_servers WHERE display_id = $1;

-- name: AddDisplayServers :exec
-- Adds a display's servers in one statement, in the order of agent_ids.
INSERT INTO display_servers (display_id, agent_id, position)
SELECT sqlc.arg(display_id), (sqlc.arg(agent_ids)::bigint[])[i], i - 1
FROM generate_subscripts(sqlc.arg(agent_ids)::bigint[], 1) AS i;

-- name: ListDisplayGroups :many
-- A display's groups in order, each with its monitors in order and their
-- own names. A group without monitors is one row with a NULL monitor.
SELECT g.id AS group_id, g.name AS group_name, dm.monitor_id, dm.display_name, m.name AS monitor_name
FROM display_groups g
LEFT JOIN display_monitors dm ON dm.group_id = g.id
LEFT JOIN monitors m ON m.id = dm.monitor_id
WHERE g.display_id = $1
ORDER BY g.position, dm.position;

-- name: ListDisplayServers :many
-- A display's servers in order, with their names.
SELECT ds.agent_id, a.name AS agent_name
FROM display_servers ds
JOIN agents a ON a.id = ds.agent_id
WHERE ds.display_id = $1
ORDER BY ds.position;

-- name: GetDisplayBySlug :one
SELECT * FROM displays WHERE slug = $1;

-- name: NotifyDisplayChanged :exec
-- Tells the open display streams that a display changed: its settings or
-- contents, or that it is gone. A token_id in the payload names one token
-- that was revoked, and only its streams end.
SELECT pg_notify('display_changed', sqlc.arg(payload)::text);

-- name: ListDisplayMonitorStates :many
-- A display's groups in order, each with its monitors in order: their
-- names, status, settings, and newest result from any location. A group
-- without monitors is one row with a NULL monitor. The settings are for
-- displays that may show internal details; the others leave them unread.
SELECT
    g.id AS group_id,
    g.name AS group_name,
    dm.monitor_id,
    dm.display_name,
    m.name AS monitor_name,
    m.type AS monitor_type,
    m.config AS monitor_config,
    m.status AS monitor_status,
    m.status_since AS monitor_status_since,
    r.checked_at AS last_checked_at,
    r.latency_ms AS last_latency_ms,
    r.message AS last_message
FROM display_groups g
LEFT JOIN display_monitors dm ON dm.group_id = g.id
LEFT JOIN monitors m ON m.id = dm.monitor_id
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = dm.monitor_id
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE g.display_id = $1
ORDER BY g.position, dm.position;

-- name: ListDisplayMonitorLocations :many
-- Each location of each monitor of a display with its state, whether it
-- is offline, the agent's name (NULL for the master) and the newest
-- result there. Ordered by monitor, then like ListMonitorLocationStatus.
SELECT
    l.monitor_id,
    l.location,
    a.name AS agent_name,
    l.status,
    (l.location <> 'master' AND a.status IS DISTINCT FROM 'online')::boolean AS offline,
    r.checked_at AS last_checked_at,
    r.status AS last_status,
    r.latency_ms AS last_latency_ms,
    r.message AS last_message
FROM display_monitors dm
JOIN monitor_locations l ON l.monitor_id = dm.monitor_id
LEFT JOIN agents a ON l.location <> 'master' AND a.id::text = l.location
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE dm.display_id = $1
ORDER BY l.monitor_id, l.location <> 'master', length(l.location), l.location;

-- name: ListDisplayServerStates :many
-- A display's servers in order, with their names and status.
SELECT ds.agent_id, a.name AS agent_name, a.status AS agent_status
FROM display_servers ds
JOIN agents a ON a.id = ds.agent_id
WHERE ds.display_id = $1
ORDER BY ds.position;

-- name: ListDisplayIncidents :many
-- The open incidents that affect a monitor on a display, the latest to
-- start on top. A public display shows only those on a status page that
-- isn't password-protected, as nothing else about them is public.
SELECT i.*
FROM incidents i
WHERE i.resolved_at IS NULL
    AND EXISTS (
        SELECT 1 FROM incident_monitors im
        JOIN display_monitors dm ON dm.monitor_id = im.monitor_id
        WHERE im.incident_id = i.id AND dm.display_id = sqlc.arg(display_id)
    )
    AND (NOT sqlc.arg(published_only)::boolean
        OR EXISTS (
            SELECT 1 FROM incident_status_pages isp
            JOIN status_pages p ON p.id = isp.status_page_id
            WHERE isp.incident_id = i.id AND NOT p.password_protected
        ))
ORDER BY i.started_at DESC, i.id DESC;

-- name: ListDisplayIncidentMonitors :many
-- Which of a display's monitors each incident in incident_ids affects.
SELECT im.incident_id, im.monitor_id
FROM incident_monitors im
WHERE im.incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
    AND im.monitor_id IN (SELECT monitor_id FROM display_monitors WHERE display_id = sqlc.arg(display_id))
ORDER BY im.incident_id, im.monitor_id;

-- name: ListLatestIncidentUpdates :many
-- The newest update of each incident in incident_ids, without its author.
SELECT DISTINCT ON (incident_id) incident_id, status, message, created_at
FROM incident_updates
WHERE incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
ORDER BY incident_id, created_at DESC, id DESC;

-- name: ListDisplayServerMonitors :many
-- The monitors of each server on a display: those that run on its agent,
-- and the one that checks its host from outside. The server monitor itself
-- is left out: the server's metrics stand for it.
SELECT ds.agent_id, m.id AS monitor_id, m.name, m.status
FROM display_servers ds
JOIN monitors m ON m.host_of_agent = ds.agent_id
    OR (m.type <> sqlc.arg(server_type)
        AND EXISTS (SELECT 1 FROM monitor_locations l WHERE l.monitor_id = m.id AND l.location = ds.agent_id::text))
WHERE ds.display_id = sqlc.arg(display_id)
ORDER BY ds.agent_id, lower(m.name), m.id;
