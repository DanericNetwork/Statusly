-- name: ListCheckResultsPage :many
-- One monitor's results, newest first, a page at a time: the page after
-- (before_at, before_id), or the newest without them. The id breaks ties
-- between results checked at the same moment. The (monitor_id, checked_at)
-- index covers it; with source, only that location's results, on the
-- (monitor_id, source, checked_at) index.
SELECT id, checked_at, status, latency_ms, message, source, maintenance
FROM check_results
WHERE monitor_id = sqlc.arg(monitor_id)
  AND (sqlc.narg(source)::text IS NULL OR source = sqlc.narg(source)::text)
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (checked_at, id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::bigint))
ORDER BY checked_at DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: ListOutagesPage :many
-- One monitor's outages, newest first, paged like ListCheckResultsPage. An
-- outage is an event that took the monitor down; the next event, whatever
-- it changed to (up, paused, ...), ended it, and ended_at is null while it
-- lasts. Both lookups use the (monitor_id, at) index. The lateral finds
-- only the next event's id and monitor_events is joined on that, because
-- sqlc reads a left-joined table's columns as nullable but not a subquery's.
SELECT d.id, d.at AS started_at, d.message, n.at AS ended_at
FROM monitor_events d
LEFT JOIN LATERAL (
    SELECT e.id
    FROM monitor_events e
    WHERE e.monitor_id = d.monitor_id AND (e.at, e.id) > (d.at, d.id)
    ORDER BY e.at, e.id
    LIMIT 1
) next ON true
LEFT JOIN monitor_events n ON n.id = next.id
WHERE d.monitor_id = sqlc.arg(monitor_id)
  AND d.to_status = 'down'
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (d.at, d.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::bigint))
ORDER BY d.at DESC, d.id DESC
LIMIT sqlc.arg(max_rows);
