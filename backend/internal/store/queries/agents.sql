-- name: ListAgents :many
SELECT * FROM agents ORDER BY lower(name), id;

-- name: GetAgent :one
SELECT * FROM agents WHERE id = $1;

-- name: CreateAgent :one
-- A new agent is pending, with an open enrollment token.
INSERT INTO agents (name, enrollment_token_hash, enrollment_expires_at, created_at, updated_at)
VALUES (sqlc.arg(name), sqlc.arg(token_hash), sqlc.arg(expires_at)::timestamptz, sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: UpdateAgent :one
UPDATE agents SET
    name = sqlc.arg(name),
    allow_local_alerts = sqlc.arg(allow_local_alerts),
    local_alert_channel_ids = sqlc.arg(local_alert_channel_ids)::bigint[],
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: GetAgentForUpdate :one
-- Locks the row until the transaction ends, so two changes to one agent
-- don't overwrite each other.
SELECT * FROM agents WHERE id = $1 FOR UPDATE;

-- name: DeleteAgent :execrows
DELETE FROM agents WHERE id = $1;

-- name: SetAgentEnrollmentToken :one
-- Replaces the open enrollment token, if any.
UPDATE agents SET
    enrollment_token_hash = sqlc.arg(token_hash),
    enrollment_expires_at = sqlc.arg(expires_at)::timestamptz,
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: EnrollAgent :one
-- Trades an open, unexpired enrollment token for a credential in one
-- statement, so a token works once even when two agents race for it. The
-- credential replaces the agent's old one, if it had one.
UPDATE agents SET
    credential_hash = sqlc.arg(credential_hash),
    enrollment_token_hash = NULL,
    enrollment_expires_at = NULL,
    status = 'online',
    enrolled_at = sqlc.arg(now)::timestamptz,
    last_seen_at = sqlc.arg(now)::timestamptz,
    version = sqlc.arg(version),
    hostname = sqlc.arg(hostname),
    os = sqlc.arg(os),
    arch = sqlc.arg(arch),
    last_ip = sqlc.narg(last_ip),
    updated_at = sqlc.arg(now)
WHERE enrollment_token_hash = sqlc.arg(token_hash) AND enrollment_expires_at > sqlc.arg(now)
RETURNING id, name;

-- name: TouchAgentByCredential :one
-- Finds the agent a credential belongs to and records that it was seen.
-- A revoked agent's row is gone, so its credential finds nothing.
UPDATE agents SET
    status = 'online',
    last_seen_at = sqlc.arg(now)::timestamptz,
    last_ip = coalesce(sqlc.narg(last_ip), last_ip)
WHERE credential_hash = sqlc.arg(credential_hash)
RETURNING id, name;
