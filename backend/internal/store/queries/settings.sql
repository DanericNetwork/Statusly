-- name: ListSettings :many
SELECT key, value, encrypted FROM settings ORDER BY key;

-- name: UpsertSetting :exec
INSERT INTO settings (key, value, encrypted, updated_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (key) DO UPDATE
SET value = EXCLUDED.value, encrypted = EXCLUDED.encrypted, updated_at = now();

-- name: DeleteSetting :exec
DELETE FROM settings WHERE key = $1;

-- name: NotifySettingsChanged :exec
-- Sent inside the write's transaction, so listeners hear it on commit.
SELECT pg_notify('settings_changed', sqlc.arg(key)::text);

-- name: InsertSecretKeyCheck :exec
INSERT INTO secret_key_check (ciphertext) VALUES ($1) ON CONFLICT (id) DO NOTHING;

-- name: GetSecretKeyCheck :one
SELECT ciphertext FROM secret_key_check WHERE id;
