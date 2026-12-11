-- name: ListServerAgents :many
-- Every agent with what the server pages show to every signed-in user: no
-- tokens, address or alert settings.
SELECT id, name, status, last_seen_at, hostname, os, arch, version FROM agents ORDER BY lower(name), id;

-- name: GetServerAgent :one
SELECT id, name, status, last_seen_at, hostname, os, arch, version FROM agents WHERE id = $1;

-- name: ListServerMonitorsOnAgents :many
-- The monitors of one type (the server type) that run on an agent, with
-- where they run. An agent runs at most one.
SELECT m.id, m.name, m.status, m.status_since, m.interval_seconds, m.config, l.location
FROM monitors m
JOIN monitor_locations l ON l.monitor_id = m.id
WHERE m.type = sqlc.arg(type) AND l.location <> 'master'
ORDER BY m.id;

-- name: GetServerMonitorOnAgent :one
-- The monitor of one type (the server type) that runs at location.
SELECT m.id, m.name, m.status, m.status_since, m.interval_seconds, m.config, l.location
FROM monitors m
JOIN monitor_locations l ON l.monitor_id = m.id
WHERE m.type = sqlc.arg(type) AND l.location = sqlc.arg(location)
ORDER BY m.id
LIMIT 1;
