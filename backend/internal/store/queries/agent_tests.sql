-- name: DeleteStaleAgentTests :exec
-- Tests left behind by a backend that stopped while it waited for them.
DELETE FROM agent_tests WHERE created_at < sqlc.arg(cutoff)::timestamptz;

-- name: QueueAgentTest :one
INSERT INTO agent_tests (agent_id, type, config, timeout_seconds, created_at, expires_at)
VALUES (sqlc.arg(agent_id), sqlc.arg(type), sqlc.arg(config), sqlc.arg(timeout_seconds), sqlc.arg(now), sqlc.arg(expires_at)::timestamptz)
RETURNING id;

-- name: NotifyAgentTestQueued :exec
-- Sent with a queued test, so the agent's long poll of
-- GET /api/agent/v1/tests answers on commit.
SELECT pg_notify('agent_tests_queued', sqlc.arg(agent_id)::bigint::text);

-- name: GetAgentTest :one
SELECT claimed_at, finished_at, status, latency_ms, message FROM agent_tests WHERE id = $1;

-- name: DeleteAgentTest :exec
DELETE FROM agent_tests WHERE id = $1;

-- name: ClaimAgentTests :many
-- Hands an agent the tests queued for it that it may still take, once.
UPDATE agent_tests SET claimed_at = sqlc.arg(now)::timestamptz
WHERE agent_id = sqlc.arg(agent_id) AND claimed_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz
RETURNING id, type, config, timeout_seconds;

-- name: FinishAgentTest :execrows
-- Stores what a test the agent took found, once.
UPDATE agent_tests SET
    finished_at = sqlc.arg(now)::timestamptz,
    status = sqlc.arg(status)::text,
    latency_ms = sqlc.narg(latency_ms),
    message = sqlc.arg(message)
WHERE id = sqlc.arg(id) AND agent_id = sqlc.arg(agent_id) AND claimed_at IS NOT NULL AND finished_at IS NULL;
