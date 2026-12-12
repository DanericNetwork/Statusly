-- name: ListServerAgents :many
-- Every agent with what the server pages show to every signed-in user: no
-- tokens, address or alert settings.
-- host_monitor_id and host_status are the check of its host from outside,
-- if it has one.
SELECT a.id, a.name, a.status, a.last_seen_at, a.hostname, a.os, a.arch, a.version, a.host_probe,
    h.id AS host_monitor_id, h.status AS host_status
FROM agents a
LEFT JOIN monitors h ON h.host_of_agent = a.id
ORDER BY lower(a.name), a.id;

-- name: GetServerAgent :one
SELECT a.id, a.name, a.status, a.last_seen_at, a.hostname, a.os, a.arch, a.version, a.host_probe,
    h.id AS host_monitor_id, h.status AS host_status
FROM agents a
LEFT JOIN monitors h ON h.host_of_agent = a.id
WHERE a.id = $1;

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
