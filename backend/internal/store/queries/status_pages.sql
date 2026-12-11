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
    history_days, footer_text, published, noindex, created_at, updated_at
) VALUES (
    sqlc.arg(slug), sqlc.arg(title), sqlc.arg(description), sqlc.arg(style), sqlc.narg(accent_color),
    sqlc.arg(theme), sqlc.arg(show_uptime), sqlc.arg(show_response_times), sqlc.arg(history_days),
    sqlc.arg(footer_text), sqlc.arg(published), sqlc.arg(noindex), sqlc.arg(now), sqlc.arg(now)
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
    footer_text = sqlc.arg(footer_text),
    published = sqlc.arg(published),
    noindex = sqlc.arg(noindex),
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
INSERT INTO status_page_monitors (group_id, status_page_id, monitor_id, display_name, position)
SELECT sqlc.arg(group_id), sqlc.arg(status_page_id),
    (sqlc.arg(monitor_ids)::bigint[])[i],
    NULLIF((sqlc.arg(display_names)::text[])[i], ''),
    i - 1
FROM generate_subscripts(sqlc.arg(monitor_ids)::bigint[], 1) AS i;

-- name: ListStatusPageLayout :many
-- A page's groups in order, each with its monitors in order and their own
-- names. A group without monitors is one row with a NULL monitor. One
-- statement, so a layout saved meanwhile is read whole or not at all.
SELECT g.id AS group_id, g.name AS group_name, spm.monitor_id, spm.display_name, m.name AS monitor_name
FROM status_page_groups g
LEFT JOIN status_page_monitors spm ON spm.group_id = g.id
LEFT JOIN monitors m ON m.id = spm.monitor_id
WHERE g.status_page_id = $1
ORDER BY g.position, spm.position;
