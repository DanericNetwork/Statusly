-- name: CreateUser :one
INSERT INTO users (email, password_hash, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: SetUserPassword :exec
UPDATE users SET password_hash = $2 WHERE id = $1;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at, ip, user_agent)
VALUES ($1, $2, $3, $4, $5);

-- name: GetSessionUser :one
-- The user is read on every request, so a role change or a disabled account
-- applies to open sessions at once.
SELECT sqlc.embed(users), s.expires_at
FROM sessions s
JOIN users ON users.id = s.user_id
WHERE s.token_hash = $1
  AND s.expires_at > sqlc.arg(now)::timestamptz
  AND users.disabled_at IS NULL;

-- name: ExtendSession :exec
UPDATE sessions SET expires_at = $2 WHERE token_hash = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: DeleteExpiredUserSessions :exec
DELETE FROM sessions WHERE user_id = $1 AND expires_at <= sqlc.arg(now)::timestamptz;

-- name: AdminExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin');

-- name: GetFirstAdmin :one
SELECT * FROM users WHERE role = 'admin' AND disabled_at IS NULL ORDER BY id LIMIT 1;

-- name: LockFirstAdmin :exec
-- Held until the transaction ends, so two first-admin requests can't both
-- find no admin and both make one.
SELECT pg_advisory_xact_lock(7106283401);
