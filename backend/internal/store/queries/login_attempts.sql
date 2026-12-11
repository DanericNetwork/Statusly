-- name: RecordLoginAttempt :one
INSERT INTO login_attempts (email, ip, attempted_at)
VALUES ($1, $2, $3)
RETURNING id;

-- name: RecentLoginAttemptsByEmail :many
-- The newest attempts for an email since a time, other than one attempt
-- (the request's own), newest first.
SELECT attempted_at FROM login_attempts
WHERE email = sqlc.arg(email) AND attempted_at > sqlc.arg(since) AND id <> sqlc.arg(exclude_id)
ORDER BY attempted_at DESC
LIMIT sqlc.arg(max_rows);

-- name: RecentLoginAttemptsByIP :many
-- As RecentLoginAttemptsByEmail, for a client IP.
SELECT attempted_at FROM login_attempts
WHERE ip = sqlc.arg(ip) AND attempted_at > sqlc.arg(since) AND id <> sqlc.arg(exclude_id)
ORDER BY attempted_at DESC
LIMIT sqlc.arg(max_rows);

-- name: DeleteLoginAttempt :exec
DELETE FROM login_attempts
WHERE id = $1;

-- name: DeleteLoginAttemptsByEmail :exec
DELETE FROM login_attempts
WHERE email = $1;

-- name: PruneLoginAttempts :execrows
DELETE FROM login_attempts
WHERE attempted_at <= sqlc.arg(before);
