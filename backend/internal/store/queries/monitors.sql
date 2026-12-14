-- name: ListMonitors :many
SELECT * FROM monitors ORDER BY lower(name), id;

-- name: GetMonitor :one
SELECT * FROM monitors WHERE id = $1;

-- name: GetMonitorForUpdate :one
-- Locks the row until the transaction ends, so two changes to one monitor
-- don't overwrite each other.
SELECT * FROM monitors WHERE id = $1 FOR UPDATE;

-- name: CreateMonitor :one
INSERT INTO monitors (
    name, type, config, interval_seconds, timeout_seconds, retries, tags, confirmation, public_url,
    push_token, push_token_hash, status_since, created_at, updated_at
) VALUES (
    sqlc.arg(name), sqlc.arg(type), sqlc.arg(config), sqlc.arg(interval_seconds),
    sqlc.arg(timeout_seconds), sqlc.arg(retries), sqlc.arg(tags), sqlc.arg(confirmation), sqlc.narg(public_url),
    sqlc.narg(push_token), sqlc.narg(push_token_hash),
    sqlc.arg(now), sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: CreateMonitorLocation :exec
INSERT INTO monitor_locations (monitor_id, location, next_run_at)
VALUES ($1, $2, $3);

-- name: UpdateMonitor :one
UPDATE monitors SET
    name = sqlc.arg(name),
    type = sqlc.arg(type),
    config = sqlc.arg(config),
    interval_seconds = sqlc.arg(interval_seconds),
    timeout_seconds = sqlc.arg(timeout_seconds),
    retries = sqlc.arg(retries),
    tags = sqlc.arg(tags),
    confirmation = sqlc.arg(confirmation),
    public_url = sqlc.narg(public_url),
    push_token = sqlc.narg(push_token),
    push_token_hash = sqlc.narg(push_token_hash),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: SetMonitorPushToken :one
-- A new push token: the old URL stops working at once.
UPDATE monitors
SET push_token = sqlc.arg(push_token), push_token_hash = sqlc.arg(push_token_hash), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: GetMonitorIDByPushToken :one
SELECT id FROM monitors WHERE push_token_hash = $1;

-- name: ShortenMonitorRuns :exec
-- A shorter interval applies from now, not only after the old one ends.
-- wait_seconds is the interval, plus the grace for a push monitor.
UPDATE monitor_locations
SET next_run_at = least(next_run_at, sqlc.arg(now)::timestamptz + make_interval(secs => sqlc.arg(wait_seconds)::integer))
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: SetMonitorRuns :exec
-- Moves every location of a monitor to the same next run, such as a push
-- monitor's next deadline after a push.
UPDATE monitor_locations SET next_run_at = sqlc.arg(next_run_at)
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: DeleteMonitor :execrows
-- Its locations, results and events go with it.
DELETE FROM monitors WHERE id = $1;

-- name: PauseMonitor :one
UPDATE monitors
SET paused = true, status = 'paused', status_since = sqlc.arg(now), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ResumeMonitor :one
UPDATE monitors
SET paused = false, status = 'pending', status_since = sqlc.arg(now), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ResetMonitorLocations :exec
-- A resumed monitor starts over: it is checked at next_run_at (at once, or
-- a push monitor's first deadline), and goes down only after its retries
-- fail again.
UPDATE monitor_locations
SET status = 'pending', failures = 0, next_run_at = sqlc.arg(next_run_at)
WHERE monitor_id = sqlc.arg(monitor_id);

-- name: InsertMonitorEvent :exec
INSERT INTO monitor_events (monitor_id, from_status, to_status, at, message)
VALUES ($1, $2, $3, $4, $5);

-- name: NotifyMonitorsChanged :exec
-- Sent inside the write's transaction, so the check engine hears it on
-- commit. The payload is the monitor's id.
SELECT pg_notify('monitors_changed', sqlc.arg(monitor_id)::text);

-- name: ClaimDueChecks :many
-- Takes up to max_checks due locations and moves each next_run_at one
-- interval ahead in the same statement, so two workers never take the same
-- row, and a worker that dies mid-check delays the monitor by at most one
-- interval. Paused monitors are never taken.
WITH due AS (
    SELECT l.monitor_id
    FROM monitor_locations l
    JOIN monitors m ON m.id = l.monitor_id
    WHERE l.location = sqlc.arg(location) AND l.next_run_at <= sqlc.arg(now) AND NOT m.paused
    ORDER BY l.next_run_at
    LIMIT sqlc.arg(max_checks)
    FOR UPDATE OF l SKIP LOCKED
)
UPDATE monitor_locations l
SET next_run_at = sqlc.arg(now)::timestamptz + make_interval(secs => m.interval_seconds)
FROM due, monitors m
WHERE l.monitor_id = due.monitor_id AND l.location = sqlc.arg(location) AND m.id = l.monitor_id
RETURNING l.monitor_id, m.type, m.config, m.timeout_seconds;

-- name: NextDueCheck :one
-- When the next location is due, to sleep until then.
SELECT l.next_run_at
FROM monitor_locations l
JOIN monitors m ON m.id = l.monitor_id
WHERE l.location = $1 AND NOT m.paused
ORDER BY l.next_run_at
LIMIT 1;

-- name: GetMonitorLocationForUpdate :one
SELECT * FROM monitor_locations WHERE monitor_id = $1 AND location = $2 FOR UPDATE;

-- name: SetMonitorLocationState :exec
UPDATE monitor_locations SET status = $3, failures = $4
WHERE monitor_id = $1 AND location = $2;

-- name: ListMonitorLocationViews :many
-- Each location of a monitor as its rule sees it: its state, whether it is
-- offline (an agent that isn't online doesn't count), the agent's name for
-- the alerts, and the status of its newest result checked at or before
-- at, if any. The lateral walks the (monitor_id, source, checked_at) index
-- back from at. Master first, then the agents by id.
SELECT
    l.location,
    l.status,
    (l.location <> 'master' AND a.status IS DISTINCT FROM 'online')::boolean AS offline,
    coalesce(a.name, '')::text AS agent_name,
    r.status AS result_status
FROM monitor_locations l
LEFT JOIN agents a ON l.location <> 'master' AND a.id::text = l.location
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location AND c.checked_at <= sqlc.arg(at)
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE l.monitor_id = sqlc.arg(monitor_id)
ORDER BY l.location <> 'master', length(l.location), l.location;

-- name: ListMonitorLocationStatus :many
-- Each location of a monitor with its state, whether it is offline, and
-- its newest result, for the monitor page. Ordered like
-- ListMonitorLocationViews.
SELECT
    l.location,
    l.status,
    l.failures,
    (l.location <> 'master' AND a.status IS DISTINCT FROM 'online')::boolean AS offline,
    r.checked_at AS last_checked_at,
    r.status AS last_status,
    r.latency_ms AS last_latency_ms,
    r.message AS last_message
FROM monitor_locations l
LEFT JOIN agents a ON l.location <> 'master' AND a.id::text = l.location
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE l.monitor_id = $1
ORDER BY l.location <> 'master', length(l.location), l.location;

-- name: ListLatestLocationResults :many
-- Each location of a monitor with its newest result, if any, for a monitor
-- leaving maintenance. The lateral walks the (monitor_id, checked_at)
-- index back from the newest result; with one location it reads one row.
SELECT l.location, r.status AS result_status, r.message AS result_message
FROM monitor_locations l
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE l.monitor_id = $1
ORDER BY l.location;

-- name: SetMonitorStatus :exec
-- The status changes on its own, so updated_at, which follows the
-- settings, stays.
UPDATE monitors SET status = sqlc.arg(status), status_since = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: InsertCheckResult :exec
INSERT INTO check_results (monitor_id, checked_at, status, latency_ms, message, source, maintenance, monitor_down)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: NotifyCheckResult :exec
-- Sent inside the result's transaction. The payload is a small JSON object.
SELECT pg_notify('check_result', sqlc.arg(payload)::text);

-- name: NotifyMonitorState :exec
-- Sent inside the transaction that changes a monitor's status.
SELECT pg_notify('monitor_state', sqlc.arg(payload)::text);

-- name: ListMonitorLocationNames :many
-- Where every monitor runs from, for the monitor list: master first, then
-- the agents by id.
SELECT monitor_id, location FROM monitor_locations
ORDER BY monitor_id, location <> 'master', length(location), location;

-- name: ListMonitorLocations :many
-- Where one monitor runs from, ordered like ListMonitorLocationNames.
SELECT location FROM monitor_locations WHERE monitor_id = $1
ORDER BY location <> 'master', length(location), location;

-- name: DeleteMonitorLocation :exec
-- Stops checking a monitor from a location. Its results stay: they name
-- the location, but don't depend on this row.
DELETE FROM monitor_locations WHERE monitor_id = $1 AND location = $2;

-- name: LockAgentKey :one
-- Checks that an agent exists, and keeps it from being deleted until the
-- transaction ends, so a monitor is never assigned to a revoked agent.
SELECT id FROM agents WHERE id = $1 FOR KEY SHARE;

-- name: NotifyAgentConfigChanged :exec
-- Sent inside a monitor write, once per agent the monitor runs from, so
-- the agent's long poll of GET /api/agent/v1/config answers on commit.
-- Postgres sends a repeated notification once per transaction.
SELECT pg_notify('agent_config_changed', location)
FROM monitor_locations
WHERE monitor_id = $1 AND location <> 'master';

-- name: ListAgentMonitors :many
-- The running monitors of a location, for an agent's config, with how
-- many locations each runs from.
SELECT m.id, m.name, m.type, m.config, m.interval_seconds, m.timeout_seconds, m.retries,
    (SELECT count(*) FROM monitor_locations x WHERE x.monitor_id = m.id)::integer AS locations
FROM monitors m
JOIN monitor_locations l ON l.monitor_id = m.id
WHERE l.location = $1 AND NOT m.paused
ORDER BY m.id;

-- name: LockLocationMonitors :many
-- Locks every monitor that runs from a location, in id order, so two
-- writes that lock several monitors never wait on each other in a circle.
SELECT m.id
FROM monitors m
JOIN monitor_locations l ON l.monitor_id = m.id
WHERE l.location = $1
ORDER BY m.id
FOR UPDATE OF m;

-- name: LockMonitorsForUpdate :many
-- Locks the monitors among ids that exist, in id order.
SELECT id FROM monitors WHERE id = ANY(sqlc.arg(ids)::bigint[]) ORDER BY id FOR UPDATE;

-- name: DropSharedLocation :many
-- Stops checking from a location the monitors that also run from another
-- one; they go on there.
DELETE FROM monitor_locations l
WHERE l.location = sqlc.arg(location)
  AND EXISTS (SELECT 1 FROM monitor_locations o WHERE o.monitor_id = l.monitor_id AND o.location <> l.location)
RETURNING l.monitor_id;

-- name: MoveLocation :many
-- Moves every monitor of one location to another, starting over there:
-- pending, with no failed checks counted, due at next_run_at. Run it after
-- DropSharedLocation, so each monitor it moves has no other location and
-- the new one is never taken.
UPDATE monitor_locations
SET location = sqlc.arg(to_location), status = 'pending', failures = 0, next_run_at = sqlc.arg(next_run_at)
WHERE location = sqlc.arg(from_location)
RETURNING monitor_id;

-- name: ListLocationMonitorIDs :many
-- The monitors that run from a location.
SELECT monitor_id FROM monitor_locations WHERE location = $1 ORDER BY monitor_id;

-- name: LockOnePerAgentLocation :exec
-- Makes writes that may put a one-per-agent monitor (one that checks the
-- whole host, such as a server monitor) at a location wait for each other
-- until the transaction ends, so two of them can't both find it free.
SELECT pg_advisory_xact_lock(hashtextextended('statusly.one_per_agent.' || sqlc.arg(location)::text, 0));

-- name: ListLocationMonitorTypes :many
-- The types of the monitors that run from a location, other than one.
SELECT DISTINCT m.type
FROM monitors m
JOIN monitor_locations l ON l.monitor_id = m.id
WHERE l.location = sqlc.arg(location) AND m.id <> sqlc.arg(except_id)
ORDER BY m.type;

-- name: GetAgentHostMonitor :one
-- The monitor that checks an agent's host.
SELECT * FROM monitors WHERE host_of_agent = $1;

-- name: SetMonitorHostOfAgent :exec
UPDATE monitors SET host_of_agent = sqlc.arg(agent_id) WHERE id = sqlc.arg(id);

-- name: ListHostProbeResults :many
-- Each location of a host monitor with its newest result checked after
-- since, if any, and whether it counts (an agent that isn't online
-- doesn't): what the locations saw after the agent went silent.
SELECT
    l.location,
    (l.location <> 'master' AND a.status IS DISTINCT FROM 'online')::boolean AS offline,
    r.status AS result_status,
    r.message AS result_message
FROM monitor_locations l
LEFT JOIN agents a ON l.location <> 'master' AND a.id::text = l.location
LEFT JOIN LATERAL (
    SELECT c.id
    FROM check_results c
    WHERE c.monitor_id = l.monitor_id AND c.source = l.location AND c.checked_at > sqlc.arg(since)
    ORDER BY c.checked_at DESC
    LIMIT 1
) newest ON true
LEFT JOIN check_results r ON r.id = newest.id
WHERE l.monitor_id = sqlc.arg(monitor_id)
ORDER BY l.location <> 'master', length(l.location), l.location;
