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
-- credential replaces the agent's old one, if it had one, and the count of
-- result batches starts over. previous_status is the status before.
WITH prev AS (
    SELECT p.id, p.status, p.offline_since, p.host_probe FROM agents p
    WHERE p.enrollment_token_hash = sqlc.arg(token_hash) AND p.enrollment_expires_at > sqlc.arg(now)
    FOR UPDATE
)
UPDATE agents a SET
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
    acked_seq = 0,
    offline_since = NULL,
    host_probe = '',
    updated_at = sqlc.arg(now)
FROM prev
WHERE a.id = prev.id
RETURNING a.id, a.name, prev.status AS previous_status, prev.offline_since AS previous_offline_since,
    prev.host_probe AS previous_host_probe;

-- name: TouchAgentByCredential :one
-- Finds the agent a credential belongs to and records that it was seen,
-- which makes it online, and the version it reported, if any.
-- previous_status says whether it was offline; the previous offline_since
-- and host_probe say since when, and what the check of its host saw. A revoked agent's row is
-- gone, so its credential finds nothing.
WITH prev AS (
    SELECT p.id, p.status, p.offline_since, p.host_probe FROM agents p WHERE p.credential_hash = sqlc.arg(credential_hash) FOR NO KEY UPDATE
)
UPDATE agents a SET
    status = 'online',
    last_seen_at = sqlc.arg(now)::timestamptz,
    last_ip = coalesce(sqlc.narg(last_ip), a.last_ip),
    version = coalesce(sqlc.narg(version), a.version),
    offline_since = NULL,
    host_probe = ''
FROM prev
WHERE a.id = prev.id
RETURNING a.id, a.name, prev.status AS previous_status, prev.offline_since AS previous_offline_since,
    prev.host_probe AS previous_host_probe;

-- name: ListAgentSummaries :many
-- Every agent with what members may see, to name the places monitors run
-- from, and the status of the check of its host, if it has one.
SELECT a.id, a.name, a.status, a.last_seen_at, m.id AS host_monitor_id, m.status AS host_status
FROM agents a
LEFT JOIN monitors m ON m.host_of_agent = a.id
ORDER BY lower(a.name), a.id;

-- name: SetAgentContainers :exec
-- Stores the Docker containers an agent reported.
UPDATE agents SET
    containers = sqlc.arg(containers)::text[],
    containers_error = sqlc.arg(containers_error)
WHERE id = sqlc.arg(id);

-- name: GetAgentContainers :one
-- The Docker containers an agent last reported; containers is NULL until
-- it reports.
SELECT containers, containers_error FROM agents WHERE id = $1;

-- name: LockAgentResults :one
-- Locks an agent while a batch of its results is stored, so two copies of
-- one batch can't both pass the acked_seq check. FOR NO KEY UPDATE doesn't
-- block a monitor being assigned to the agent (FOR KEY SHARE). The local
-- alert settings say which alerts the agent may have sent itself.
SELECT acked_seq, allow_local_alerts, local_alert_channel_ids FROM agents WHERE id = $1 FOR NO KEY UPDATE;

-- name: NotifyAgentLocalAlertsChanged :exec
-- Sent inside a change to an agent's local alerts, so its long poll of
-- GET /api/agent/v1/config answers on commit.
SELECT pg_notify('agent_config_changed', sqlc.arg(agent_id)::bigint::text);

-- name: SetAgentAckedSeq :exec
UPDATE agents SET acked_seq = sqlc.arg(acked_seq) WHERE id = sqlc.arg(id);

-- name: ListStaleAgents :many
-- Online agents not seen since the cutoff.
SELECT id FROM agents WHERE status = 'online' AND last_seen_at < sqlc.arg(cutoff)::timestamptz ORDER BY id;

-- name: MarkAgentOffline :one
-- Takes an online agent offline when it still hasn't been seen since the
-- cutoff; a call that came in meanwhile keeps it online. An agent with a
-- running host monitor gets its host checked: host_probe is 'pending'
-- until the answer is in.
UPDATE agents SET
    status = 'offline',
    offline_since = sqlc.arg(now)::timestamptz,
    host_probe = CASE
        WHEN EXISTS (SELECT 1 FROM monitors m WHERE m.host_of_agent = agents.id AND NOT m.paused) THEN 'pending'
        ELSE ''
    END
WHERE agents.id = sqlc.arg(id) AND agents.status = 'online' AND agents.last_seen_at < sqlc.arg(cutoff)::timestamptz
RETURNING agents.id, agents.name, agents.host_probe;

-- name: NotifyAgentState :exec
-- Sent inside the transaction that changes an agent's status. The payload
-- is a small JSON object.
SELECT pg_notify('agent_state', sqlc.arg(payload)::text);

-- name: ListPendingHostProbes :many
-- Offline agents whose offline alert waits for the check of their host.
SELECT a.id
FROM agents a
WHERE a.status = 'offline' AND a.host_probe = 'pending'
ORDER BY a.id;

-- name: GetAgentHostProbe :one
-- An agent's offline spell and the monitor that checks its host, if any.
SELECT a.id, a.status, a.host_probe, m.id AS monitor_id
FROM agents a
LEFT JOIN monitors m ON m.host_of_agent = a.id
WHERE a.id = $1;

-- name: GetAgentHostProbeForUpdate :one
-- An agent's offline spell, locked while the answer of its host check is
-- stored, so a call that brings it online waits or comes first.
SELECT a.id, a.name, a.status, a.host_probe, a.offline_since, a.last_seen_at, m.id AS monitor_id
FROM agents a
LEFT JOIN monitors m ON m.host_of_agent = a.id
WHERE a.id = $1
FOR NO KEY UPDATE OF a;

-- name: SetAgentHostProbe :exec
UPDATE agents SET host_probe = sqlc.arg(host_probe) WHERE id = sqlc.arg(id);

-- name: InsertAgentEvent :exec
INSERT INTO agent_events (agent_id, kind, at, message)
VALUES (sqlc.arg(agent_id), sqlc.arg(kind), sqlc.arg(at), sqlc.arg(message));

-- name: ListAgentEvents :many
-- An agent's newest events first.
SELECT id, kind, at, message FROM agent_events
WHERE agent_id = sqlc.arg(agent_id)
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(max_events);

-- name: ListHostMonitors :many
-- The monitors that check agents' hosts, with their agents.
SELECT host_of_agent::bigint AS agent_id, id, type, config, status, status_since, paused
FROM monitors
WHERE host_of_agent IS NOT NULL
ORDER BY host_of_agent;

-- name: MarkAgentToldMoved :one
-- The old master told the agent with this credential where the master
-- moved; first says it hadn't been told before. The built-in agent is
-- never told: it stays with its server.
UPDATE agents a SET moved_told_at = CASE WHEN a.builtin THEN a.moved_told_at ELSE COALESCE(a.moved_told_at, sqlc.arg(now)) END
FROM (SELECT t.id, t.moved_told_at FROM agents t WHERE t.credential_hash = sqlc.arg(credential_hash) FOR UPDATE) b
WHERE a.id = b.id
RETURNING a.id, a.name, a.builtin, (b.moved_told_at IS NULL)::boolean AS first;

-- name: LockBuiltinAgent :exec
-- Holds the built-in agent's lock until the transaction ends, so only one
-- transaction at a time makes it or hands it a token.
SELECT pg_advisory_xact_lock(hashtext('statusly.builtin_agent'));

-- name: GetBuiltinAgent :one
SELECT * FROM agents WHERE builtin;

-- name: GetBuiltinAgentForUpdate :one
-- The built-in agent, locked until the transaction ends.
SELECT * FROM agents WHERE builtin FOR UPDATE;

-- name: CreateBuiltinAgent :one
-- The built-in agent starts pending, with an open enrollment token that the
-- master hands to it through their shared directory.
INSERT INTO agents (name, builtin, enrollment_token_hash, enrollment_expires_at, created_at, updated_at)
VALUES (sqlc.arg(name), true, sqlc.arg(token_hash), sqlc.arg(expires_at)::timestamptz, sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: SetupFinished :one
-- The built-in agent is made only after setup: a restore runs only on a
-- server without data, and the agent would be data.
SELECT EXISTS (SELECT 1 FROM setup_state WHERE setup_completed_at IS NOT NULL) AS finished;

-- name: BuiltinAgentRemoved :one
SELECT EXISTS (SELECT 1 FROM builtin_agent_removed) AS removed;

-- name: MarkBuiltinAgentRemoved :exec
INSERT INTO builtin_agent_removed (removed_at) VALUES (sqlc.arg(now))
ON CONFLICT (singleton) DO NOTHING;

-- name: ClearBuiltinAgentRemoved :exec
DELETE FROM builtin_agent_removed;
