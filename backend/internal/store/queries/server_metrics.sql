-- name: InsertServerMetrics :exec
-- A sample sent again with its batch is stored once.
INSERT INTO server_metrics (
    monitor_id, checked_at, cpu_percent, load1, load5, load15,
    memory_used_bytes, memory_total_bytes, swap_used_bytes, swap_total_bytes,
    disk_used_percent, net_rx_bytes_per_second, net_tx_bytes_per_second,
    uptime_seconds, os, kernel, disks, interfaces
) VALUES (
    sqlc.arg(monitor_id), sqlc.arg(checked_at), sqlc.arg(cpu_percent), sqlc.arg(load1), sqlc.arg(load5), sqlc.arg(load15),
    sqlc.arg(memory_used_bytes), sqlc.arg(memory_total_bytes), sqlc.arg(swap_used_bytes), sqlc.arg(swap_total_bytes),
    sqlc.narg(disk_used_percent), sqlc.arg(net_rx_bytes_per_second), sqlc.arg(net_tx_bytes_per_second),
    sqlc.arg(uptime_seconds), sqlc.arg(os), sqlc.arg(kernel), sqlc.arg(disks), sqlc.arg(interfaces)
)
ON CONFLICT (monitor_id, checked_at) DO NOTHING;

-- name: LatestServerMetrics :one
-- One monitor's newest sample: the primary key covers it.
SELECT * FROM server_metrics
WHERE monitor_id = $1
ORDER BY checked_at DESC
LIMIT 1;

-- name: ListServerMetricsSince :many
SELECT checked_at, cpu_percent, load1, load5, load15, memory_used_bytes, memory_total_bytes, swap_used_bytes, swap_total_bytes,
    disk_used_percent, net_rx_bytes_per_second, net_tx_bytes_per_second
FROM server_metrics
WHERE monitor_id = sqlc.arg(monitor_id) AND checked_at > sqlc.arg(since)
ORDER BY checked_at;

-- name: ListServerMetricDetailsSince :many
-- Every mount and interface of one monitor's samples after since, for the
-- charts per mount and per interface.
SELECT checked_at, disks, interfaces
FROM server_metrics
WHERE monitor_id = sqlc.arg(monitor_id) AND checked_at > sqlc.arg(since)
ORDER BY checked_at;

-- name: ListServerMetricRollups :many
-- One monitor's buckets of one period from since on: the primary key
-- covers it.
SELECT bucket_start, samples, cpu_avg, cpu_max, load1_avg, load5_avg, load15_avg, memory_used_avg, memory_total_bytes,
    swap_used_avg, swap_total_bytes, disk_used_percent_max, net_rx_avg, net_tx_avg
FROM server_metric_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND period = sqlc.arg(period) AND bucket_start >= sqlc.arg(since)
ORDER BY bucket_start;

-- name: ListServerDiskRollups :many
-- One monitor's hourly buckets per mount from since on, by mount.
SELECT bucket_start, mount, used_percent_avg, used_percent_max
FROM server_disk_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND bucket_start >= sqlc.arg(since)
ORDER BY mount, bucket_start;

-- name: ListServerInterfaceRollups :many
-- One monitor's hourly buckets per interface from since on, by name.
SELECT bucket_start, name, rx_avg, tx_avg
FROM server_interface_rollups
WHERE monitor_id = sqlc.arg(monitor_id) AND bucket_start >= sqlc.arg(since)
ORDER BY name, bucket_start;

-- name: BuildServerMetricRollups :execrows
-- (Re)builds every bucket of the period ('hour' or 'day', in UTC) from the
-- samples checked at or after since, which is the start of a bucket, like
-- BuildCheckRollups.
INSERT INTO server_metric_rollups (
    monitor_id, period, bucket_start, samples, cpu_avg, cpu_max, load1_avg, load5_avg, load15_avg,
    memory_used_avg, memory_total_bytes, swap_used_avg, swap_total_bytes,
    disk_used_percent_max, net_rx_avg, net_tx_avg
)
SELECT
    monitor_id,
    sqlc.arg(period)::text,
    date_trunc(sqlc.arg(period)::text, checked_at, 'UTC'),
    count(*),
    avg(cpu_percent),
    max(cpu_percent),
    avg(load1),
    avg(load5),
    avg(load15),
    avg(memory_used_bytes)::double precision,
    max(memory_total_bytes),
    avg(swap_used_bytes)::double precision,
    max(swap_total_bytes),
    max(disk_used_percent),
    avg(net_rx_bytes_per_second),
    avg(net_tx_bytes_per_second)
FROM server_metrics
WHERE checked_at >= sqlc.arg(since)
GROUP BY monitor_id, date_trunc(sqlc.arg(period)::text, checked_at, 'UTC')
ON CONFLICT (monitor_id, period, bucket_start) DO UPDATE SET
    samples = EXCLUDED.samples,
    cpu_avg = EXCLUDED.cpu_avg,
    cpu_max = EXCLUDED.cpu_max,
    load1_avg = EXCLUDED.load1_avg,
    load5_avg = EXCLUDED.load5_avg,
    load15_avg = EXCLUDED.load15_avg,
    memory_used_avg = EXCLUDED.memory_used_avg,
    memory_total_bytes = EXCLUDED.memory_total_bytes,
    swap_used_avg = EXCLUDED.swap_used_avg,
    swap_total_bytes = EXCLUDED.swap_total_bytes,
    disk_used_percent_max = EXCLUDED.disk_used_percent_max,
    net_rx_avg = EXCLUDED.net_rx_avg,
    net_tx_avg = EXCLUDED.net_tx_avg;

-- name: BuildServerDiskRollups :execrows
-- (Re)builds every hourly bucket per mount from the samples checked at or
-- after since, which is the start of an hour, like
-- BuildServerMetricRollups. How full a disk is counts like
-- servercheck.Disk.UsedPercent.
INSERT INTO server_disk_rollups (monitor_id, bucket_start, mount, samples, used_percent_avg, used_percent_max)
SELECT
    s.monitor_id,
    date_trunc('hour', s.checked_at, 'UTC'),
    d.mount,
    count(*),
    avg(d.used_percent),
    max(d.used_percent)
FROM server_metrics s
CROSS JOIN LATERAL (
    SELECT (e ->> 'mount')::text AS mount,
        (CASE WHEN (e ->> 'used_bytes')::double precision + (e ->> 'available_bytes')::double precision > 0
            THEN 100 * (e ->> 'used_bytes')::double precision
                / ((e ->> 'used_bytes')::double precision + (e ->> 'available_bytes')::double precision)
            ELSE 0
        END)::double precision AS used_percent
    FROM jsonb_array_elements(s.disks) AS e
) d
WHERE s.checked_at >= sqlc.arg(since)
GROUP BY s.monitor_id, date_trunc('hour', s.checked_at, 'UTC'), d.mount
ON CONFLICT (monitor_id, bucket_start, mount) DO UPDATE SET
    samples = EXCLUDED.samples,
    used_percent_avg = EXCLUDED.used_percent_avg,
    used_percent_max = EXCLUDED.used_percent_max;

-- name: BuildServerInterfaceRollups :execrows
-- (Re)builds every hourly bucket per network interface from the samples
-- checked at or after since, like BuildServerDiskRollups.
INSERT INTO server_interface_rollups (monitor_id, bucket_start, name, samples, rx_avg, tx_avg)
SELECT
    s.monitor_id,
    date_trunc('hour', s.checked_at, 'UTC'),
    (e ->> 'name')::text,
    count(*),
    avg((e ->> 'rx_bytes_per_second')::double precision),
    avg((e ->> 'tx_bytes_per_second')::double precision)
FROM server_metrics s
CROSS JOIN LATERAL jsonb_array_elements(s.interfaces) AS e
WHERE s.checked_at >= sqlc.arg(since)
GROUP BY s.monitor_id, date_trunc('hour', s.checked_at, 'UTC'), (e ->> 'name')::text
ON CONFLICT (monitor_id, bucket_start, name) DO UPDATE SET
    samples = EXCLUDED.samples,
    rx_avg = EXCLUDED.rx_avg,
    tx_avg = EXCLUDED.tx_avg;

-- name: PruneServerMetrics :execrows
-- One batch at a time, so a large backlog never holds one long delete.
DELETE FROM server_metrics s
WHERE (s.monitor_id, s.checked_at) IN (
    SELECT old.monitor_id, old.checked_at FROM server_metrics old
    WHERE old.checked_at < sqlc.arg(before)
    LIMIT sqlc.arg(batch)
);

-- name: PruneServerMetricRollups :execrows
DELETE FROM server_metric_rollups WHERE bucket_start < sqlc.arg(before);

-- name: PruneServerDiskRollups :execrows
DELETE FROM server_disk_rollups WHERE bucket_start < sqlc.arg(before);

-- name: PruneServerInterfaceRollups :execrows
DELETE FROM server_interface_rollups WHERE bucket_start < sqlc.arg(before);
