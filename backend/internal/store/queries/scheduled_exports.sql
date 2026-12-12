-- name: StartScheduledExport :one
INSERT INTO scheduled_exports (started_at)
VALUES ($1)
RETURNING id;

-- name: FinishScheduledExport :exec
UPDATE scheduled_exports
SET finished_at = $2, file_name = $3, size_bytes = $4, error = $5
WHERE id = $1;

-- name: DeleteScheduledExport :exec
-- Forgets a run that was cut off by a shutdown, so it runs again.
DELETE FROM scheduled_exports WHERE id = $1;

-- name: LastScheduledExport :one
SELECT * FROM scheduled_exports
ORDER BY started_at DESC, id DESC
LIMIT 1;

-- name: LastGoodScheduledExport :one
SELECT * FROM scheduled_exports
WHERE file_name IS NOT NULL
ORDER BY started_at DESC, id DESC
LIMIT 1;

-- name: PruneScheduledExports :exec
-- Keeps the newest runs; the files have their own limit (export_keep).
DELETE FROM scheduled_exports
WHERE id NOT IN (
    SELECT id FROM scheduled_exports ORDER BY started_at DESC, id DESC LIMIT sqlc.arg(keep)::int
);
