-- name: CreateAuthToken :exec
INSERT INTO auth_tokens (token_hash, user_id, purpose, expires_at, created_at)
VALUES ($1, $2, $3, $4, $5);

-- name: CountOpenAuthTokens :one
-- The user's tokens for a purpose that still work.
SELECT count(*) FROM auth_tokens
WHERE user_id = $1 AND purpose = $2 AND expires_at > sqlc.arg(now)::timestamptz;

-- name: UseAuthToken :one
-- Deletes a working token and returns its user. The delete is what makes a
-- token one-use: of two requests with the same token, only one gets a row.
DELETE FROM auth_tokens t
USING users u
WHERE t.token_hash = $1
  AND t.purpose = $2
  AND t.expires_at > sqlc.arg(now)::timestamptz
  AND u.id = t.user_id
  AND u.disabled_at IS NULL
RETURNING t.user_id;

-- name: DeleteUserAuthTokens :exec
DELETE FROM auth_tokens WHERE user_id = $1;

-- name: PruneAuthTokens :execrows
DELETE FROM auth_tokens WHERE expires_at <= sqlc.arg(before);
