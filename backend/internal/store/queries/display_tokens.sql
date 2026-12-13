-- name: ListDisplayTokens :many
SELECT id, display_id, label, created_at, last_used_at
FROM display_tokens
WHERE display_id = $1
ORDER BY created_at, id;

-- name: CountDisplayTokens :one
SELECT count(*) FROM display_tokens WHERE display_id = $1;

-- name: CreateDisplayToken :one
INSERT INTO display_tokens (display_id, label, token_hash, created_at)
VALUES (sqlc.arg(display_id), sqlc.arg(label), sqlc.arg(token_hash), sqlc.arg(now))
RETURNING id, display_id, label, created_at, last_used_at;

-- name: DeleteDisplayToken :execrows
DELETE FROM display_tokens WHERE id = sqlc.arg(id) AND display_id = sqlc.arg(display_id);

-- name: GetDisplayByToken :one
-- The display a token opens, with the token's id.
SELECT sqlc.embed(displays), t.id AS token_id
FROM display_tokens t
JOIN displays ON displays.id = t.display_id
WHERE t.token_hash = $1;

-- name: TouchDisplayToken :exec
-- Records a use of a token, at most once a minute or so (since), so a
-- screen that reads often doesn't write each time.
UPDATE display_tokens SET last_used_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND (last_used_at IS NULL OR last_used_at < sqlc.arg(since)::timestamptz);
