-- name: ListStatusPagePasswords :many
-- A page's passwords, encrypted, the oldest first.
SELECT * FROM status_page_passwords
WHERE status_page_id = $1
ORDER BY created_at, id;

-- name: CountStatusPagePasswords :one
SELECT count(*) FROM status_page_passwords WHERE status_page_id = $1;

-- name: CreateStatusPagePassword :one
INSERT INTO status_page_passwords (status_page_id, label, password, created_at)
VALUES (sqlc.arg(status_page_id), sqlc.arg(label), sqlc.arg(password), sqlc.arg(now))
RETURNING *;

-- name: DeleteStatusPagePassword :execrows
DELETE FROM status_page_passwords WHERE id = sqlc.arg(id) AND status_page_id = sqlc.arg(status_page_id);

-- name: StatusPagePasswordExists :one
-- Whether a visit a password unlocked still counts: the password is still
-- one of the page's.
SELECT EXISTS (
    SELECT 1 FROM status_page_passwords WHERE id = sqlc.arg(id) AND status_page_id = sqlc.arg(status_page_id)
);

-- name: TouchStatusPagePassword :exec
-- Records that a password unlocked its page.
UPDATE status_page_passwords SET last_used_at = sqlc.arg(now)::timestamptz WHERE id = sqlc.arg(id);
