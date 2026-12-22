-- name: ListStatusPages :many
SELECT * FROM status_pages ORDER BY lower(title), id;

-- name: GetStatusPage :one
SELECT * FROM status_pages WHERE id = $1;

-- name: GetStatusPageForUpdate :one
-- Locks the row until the transaction ends, so two changes to one page,
-- such as two layout saves, don't interleave.
SELECT * FROM status_pages WHERE id = $1 FOR UPDATE;

-- name: CreateStatusPage :one
INSERT INTO status_pages (
    slug, title, description, style, accent_color, theme, show_uptime, show_response_times,
    history_days, header_html, footer_html, published, noindex, custom_css, allow_external_resources,
    password_protected, created_at, updated_at
) VALUES (
    sqlc.arg(slug), sqlc.arg(title), sqlc.arg(description), sqlc.arg(style), sqlc.narg(accent_color),
    sqlc.arg(theme), sqlc.arg(show_uptime), sqlc.arg(show_response_times), sqlc.arg(history_days),
    sqlc.arg(header_html), sqlc.arg(footer_html), sqlc.arg(published), sqlc.arg(noindex), sqlc.arg(custom_css),
    sqlc.arg(allow_external_resources), sqlc.arg(password_protected), sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: UpdateStatusPage :one
UPDATE status_pages SET
    slug = sqlc.arg(slug),
    title = sqlc.arg(title),
    description = sqlc.arg(description),
    style = sqlc.arg(style),
    accent_color = sqlc.narg(accent_color),
    theme = sqlc.arg(theme),
    show_uptime = sqlc.arg(show_uptime),
    show_response_times = sqlc.arg(show_response_times),
    history_days = sqlc.arg(history_days),
    header_html = sqlc.arg(header_html),
    footer_html = sqlc.arg(footer_html),
    published = sqlc.arg(published),
    noindex = sqlc.arg(noindex),
    custom_css = sqlc.arg(custom_css),
    allow_external_resources = sqlc.arg(allow_external_resources),
    password_protected = sqlc.arg(password_protected),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: TouchStatusPage :one
-- Marks a page changed when its layout or an image changes.
UPDATE status_pages SET updated_at = sqlc.arg(now) WHERE id = sqlc.arg(id) RETURNING *;

-- name: DeleteStatusPage :execrows
-- Its groups, monitor rows and images go with it.
DELETE FROM status_pages WHERE id = $1;

-- name: ListStatusPageImageInfo :many
-- What the API says about the images of every page, or of one page when
-- status_page_id is set, without reading the images.
SELECT status_page_id, kind, content_type, octet_length(data)::integer AS size, updated_at
FROM status_page_images
WHERE sqlc.narg(status_page_id)::bigint IS NULL OR status_page_id = sqlc.narg(status_page_id)
ORDER BY status_page_id, kind;

-- name: GetStatusPageImage :one
SELECT content_type, data, updated_at FROM status_page_images
WHERE status_page_id = $1 AND kind = $2;

-- name: SetStatusPageImage :exec
INSERT INTO status_page_images (status_page_id, kind, content_type, data, updated_at)
VALUES (sqlc.arg(status_page_id), sqlc.arg(kind), sqlc.arg(content_type), sqlc.arg(data), sqlc.arg(now))
ON CONFLICT (status_page_id, kind) DO UPDATE SET
    content_type = excluded.content_type,
    data = excluded.data,
    updated_at = excluded.updated_at;

-- name: DeleteStatusPageImage :execrows
DELETE FROM status_page_images WHERE status_page_id = $1 AND kind = $2;

-- name: LockMonitors :many
-- Returns which of ids exist, and keeps them from being deleted until the
-- transaction ends, so a layout that names them can't fail halfway.
SELECT id FROM monitors
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR KEY SHARE;

-- name: DeleteStatusPageGroups :exec
-- Removes a page's layout: its groups, and their monitor rows with them.
DELETE FROM status_page_groups WHERE status_page_id = $1;

-- name: CreateStatusPageGroup :one
INSERT INTO status_page_groups (status_page_id, name, position)
VALUES ($1, $2, $3)
RETURNING id;

-- name: AddStatusPageMonitors :exec
-- Adds a group's monitors in one statement. display_names holds an empty
-- string for a monitor shown under its own name; positions follow the
-- order of the arrays, which have the same length.
INSERT INTO status_page_monitors (group_id, status_page_id, monitor_id, display_name, show_url, position)
SELECT sqlc.arg(group_id), sqlc.arg(status_page_id),
    (sqlc.arg(monitor_ids)::bigint[])[i],
    NULLIF((sqlc.arg(display_names)::text[])[i], ''),
    (sqlc.arg(show_urls)::boolean[])[i],
    i - 1
FROM generate_subscripts(sqlc.arg(monitor_ids)::bigint[], 1) AS i;

-- name: ListStatusPageLayout :many
-- A page's groups in order, each with its monitors in order and their own
-- names. A group without monitors is one row with a NULL monitor. One
-- statement, so a layout saved meanwhile is read whole or not at all.
SELECT g.id AS group_id, g.name AS group_name, spm.monitor_id, spm.display_name, spm.show_url,
    m.name AS monitor_name
FROM status_page_groups g
LEFT JOIN status_page_monitors spm ON spm.group_id = g.id
LEFT JOIN monitors m ON m.id = spm.monitor_id
WHERE g.status_page_id = $1
ORDER BY g.position, spm.position;

-- name: GetPublishedStatusPage :one
-- A page as the public may see it: only once it is published.
SELECT * FROM status_pages WHERE slug = $1 AND published;

-- name: ListPublicStatusPageMonitors :many
-- A page's monitors in the order of their groups and their own, with the
-- name the page shows and the monitor's status, for its public view.
-- Groups without monitors don't show, so they aren't read.
SELECT g.id AS group_id, g.name AS group_name, spm.monitor_id,
    coalesce(spm.display_name, m.name) AS name, m.status,
    spm.show_url, m.type, m.config, m.public_url
FROM status_page_groups g
JOIN status_page_monitors spm ON spm.group_id = g.id
JOIN monitors m ON m.id = spm.monitor_id
WHERE g.status_page_id = $1
ORDER BY g.position, spm.position;

-- name: ListStatusPageDailyRollups :many
-- The daily buckets from since on of every monitor on a page, for its
-- public history; the rollups' primary key covers each monitor.
SELECT c.monitor_id, c.bucket_start, c.checks, c.up, c.latency_count, c.latency_avg_ms
FROM status_page_monitors spm
JOIN check_rollups c ON c.monitor_id = spm.monitor_id
WHERE spm.status_page_id = sqlc.arg(status_page_id) AND c.period = 'day' AND c.bucket_start >= sqlc.arg(since)
ORDER BY c.monitor_id, c.bucket_start;

-- name: ListStatusPageMonitorEvents :many
-- The status changes of every monitor on a page from since on, each
-- monitor's last one before since first, which gives the status it had
-- at since; for the down time of its public history. Both lookups use the
-- (monitor_id, at) index.
SELECT e.monitor_id, e.to_status, e.at
FROM status_page_monitors spm
CROSS JOIN LATERAL (
    (SELECT b.monitor_id, b.to_status, b.at, b.id
     FROM monitor_events b
     WHERE b.monitor_id = spm.monitor_id AND b.at < sqlc.arg(since)::timestamptz
     ORDER BY b.at DESC, b.id DESC
     LIMIT 1)
    UNION ALL
    (SELECT a.monitor_id, a.to_status, a.at, a.id
     FROM monitor_events a
     WHERE a.monitor_id = spm.monitor_id AND a.at >= sqlc.arg(since)::timestamptz)
) e
WHERE spm.status_page_id = sqlc.arg(status_page_id)
ORDER BY e.monitor_id, e.at, e.id;

-- name: GetPublishedStatusPageImage :one
-- A published page's logo or favicon, by the page's slug.
SELECT i.content_type, i.data, i.updated_at
FROM status_page_images i
JOIN status_pages p ON p.id = i.status_page_id
WHERE p.slug = $1 AND p.published AND i.kind = $2;

-- name: ListStatusPageIncidents :many
-- The incidents a page shows that are open, or were resolved at or after
-- since: open ones first, the latest to start on top, then resolved ones,
-- the latest to be resolved on top.
SELECT i.*
FROM incidents i
JOIN incident_status_pages isp ON isp.incident_id = i.id
WHERE isp.status_page_id = sqlc.arg(status_page_id)
    AND (i.resolved_at IS NULL OR i.resolved_at >= sqlc.arg(since)::timestamptz)
ORDER BY i.resolved_at IS NOT NULL, coalesce(i.resolved_at, i.started_at) DESC, i.id DESC;

-- name: ListStatusPageIncidentMonitors :many
-- Which of a page's monitors each incident in incident_ids affects, in
-- the page's order. Affected monitors that aren't on the page don't show.
SELECT im.incident_id, im.monitor_id
FROM incident_monitors im
JOIN status_page_monitors spm ON spm.monitor_id = im.monitor_id AND spm.status_page_id = sqlc.arg(status_page_id)
JOIN status_page_groups g ON g.id = spm.group_id
WHERE im.incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
ORDER BY im.incident_id, g.position, spm.position;

-- name: ListPublicIncidentUpdates :many
-- The timelines of the incidents in incident_ids, newest first, without
-- their authors: a status page doesn't say who wrote an update.
SELECT incident_id, status, message, created_at
FROM incident_updates
WHERE incident_id = ANY(sqlc.arg(incident_ids)::bigint[])
ORDER BY incident_id, created_at DESC, id DESC;
