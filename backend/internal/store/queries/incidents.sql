-- name: ListIncidents :many
-- Open incidents first, the latest to start on top, then resolved ones,
-- the latest to be resolved on top.
SELECT * FROM incidents
ORDER BY resolved_at IS NOT NULL, coalesce(resolved_at, started_at) DESC, id DESC;

-- name: GetIncident :one
SELECT * FROM incidents WHERE id = $1;

-- name: GetIncidentForUpdate :one
-- Locks the row until the transaction ends, so two changes to one incident,
-- such as two updates posted at once, don't interleave.
SELECT * FROM incidents WHERE id = $1 FOR UPDATE;

-- name: CreateIncident :one
-- status is a placeholder until SyncIncidentStatus reads it from the
-- first update, in the same transaction.
INSERT INTO incidents (title, impact, status, started_at, created_at, updated_at)
VALUES (sqlc.arg(title), sqlc.arg(impact), 'investigating', sqlc.arg(started_at), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: UpdateIncident :exec
UPDATE incidents SET
    title = sqlc.arg(title),
    impact = sqlc.arg(impact),
    started_at = sqlc.arg(started_at),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: SyncIncidentStatus :one
-- Sets an incident's status to that of its newest update, and resolved_at
-- to when that update was posted if it resolves the incident.
UPDATE incidents i SET
    status = u.status,
    resolved_at = CASE WHEN u.status = 'resolved' THEN u.created_at END,
    updated_at = sqlc.arg(now)
FROM (
    SELECT status, created_at FROM incident_updates
    WHERE incident_id = sqlc.arg(id)
    ORDER BY created_at DESC, id DESC
    LIMIT 1
) u
WHERE i.id = sqlc.arg(id)
RETURNING i.*;

-- name: DeleteIncident :execrows
-- Its updates and its links to monitors and status pages go with it.
DELETE FROM incidents WHERE id = $1;

-- name: ListIncidentMonitors :many
-- The monitors of every incident in incident_ids, by name.
SELECT im.incident_id, m.id, m.name
FROM incident_monitors im
JOIN monitors m ON m.id = im.monitor_id
WHERE im.incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
ORDER BY im.incident_id, lower(m.name), m.id;

-- name: ListIncidentStatusPages :many
-- The status pages of every incident in incident_ids, by title.
SELECT isp.incident_id, p.id, p.title, p.slug
FROM incident_status_pages isp
JOIN status_pages p ON p.id = isp.status_page_id
WHERE isp.incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
ORDER BY isp.incident_id, lower(p.title), p.id;

-- name: DeleteIncidentMonitors :exec
DELETE FROM incident_monitors WHERE incident_id = $1;

-- name: AddIncidentMonitors :exec
INSERT INTO incident_monitors (incident_id, monitor_id)
SELECT sqlc.arg(incident_id), unnest(sqlc.arg(monitor_ids)::bigint[]);

-- name: DeleteIncidentStatusPages :exec
DELETE FROM incident_status_pages WHERE incident_id = $1;

-- name: AddIncidentStatusPages :exec
INSERT INTO incident_status_pages (incident_id, status_page_id)
SELECT sqlc.arg(incident_id), unnest(sqlc.arg(status_page_ids)::bigint[]);

-- name: LockStatusPages :many
-- Returns which of ids exist, and keeps them from being deleted until the
-- transaction ends, so links to them can't fail halfway.
SELECT id FROM status_pages
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR KEY SHARE;

-- name: ListIncidentUpdates :many
-- An incident's timeline, oldest first, with each author's email.
SELECT u.id, u.status, u.message, u.author_id, a.email AS author_email, u.created_at, u.updated_at
FROM incident_updates u
LEFT JOIN users a ON a.id = u.author_id
WHERE u.incident_id = $1
ORDER BY u.created_at, u.id;

-- name: CreateIncidentUpdate :exec
INSERT INTO incident_updates (incident_id, status, message, author_id, created_at, updated_at)
VALUES (sqlc.arg(incident_id), sqlc.arg(status), sqlc.arg(message), sqlc.arg(author_id), sqlc.arg(now), sqlc.arg(now));

-- name: GetIncidentUpdate :one
SELECT * FROM incident_updates WHERE id = sqlc.arg(id) AND incident_id = sqlc.arg(incident_id);

-- name: UpdateIncidentUpdate :exec
UPDATE incident_updates SET
    status = sqlc.arg(status),
    message = sqlc.arg(message),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND incident_id = sqlc.arg(incident_id);

-- name: DeleteIncidentUpdate :exec
DELETE FROM incident_updates WHERE id = sqlc.arg(id) AND incident_id = sqlc.arg(incident_id);

-- name: CountIncidentUpdates :one
SELECT count(*) FROM incident_updates WHERE incident_id = $1;

-- name: NotifyIncidentsChanged :exec
-- Sent inside an incident write's transaction, so the open display streams
-- read their incidents again on commit.
SELECT pg_notify('incidents_changed', '');
