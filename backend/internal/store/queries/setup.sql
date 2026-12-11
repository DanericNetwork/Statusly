-- name: EnsureSetupState :exec
-- Makes the row on first start and stores a token while setup runs and none
-- is stored. Backends that start together keep the first one's token.
INSERT INTO setup_state (token_ciphertext) VALUES ($1)
ON CONFLICT (id) DO UPDATE
SET token_ciphertext = EXCLUDED.token_ciphertext
WHERE setup_state.token_ciphertext IS NULL AND setup_state.setup_completed_at IS NULL;

-- name: GetSetupState :one
SELECT * FROM setup_state WHERE id;

-- name: GetSetupStateForUpdate :one
SELECT * FROM setup_state WHERE id FOR UPDATE;

-- name: SetSetupTokenFailures :exec
UPDATE setup_state
SET token_failures = $1, token_failed_at = $2, token_locked_until = $3
WHERE id;

-- name: ResetSetupTokenFailures :exec
UPDATE setup_state
SET token_failures = 0, token_failed_at = NULL
WHERE id;

-- name: SkipSetupStep :exec
UPDATE setup_state
SET skipped_steps = array_append(array_remove(skipped_steps, sqlc.arg(step)::text), sqlc.arg(step)::text)
WHERE id;

-- name: UnskipSetupStep :exec
UPDATE setup_state
SET skipped_steps = array_remove(skipped_steps, sqlc.arg(step)::text)
WHERE id;

-- name: FinishSetup :execrows
UPDATE setup_state
SET setup_completed_at = sqlc.arg(now)::timestamptz, token_ciphertext = NULL,
    token_failures = 0, token_failed_at = NULL, token_locked_until = NULL
WHERE id AND setup_completed_at IS NULL;
