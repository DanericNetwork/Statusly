-- +goose Up
-- The server pages chart the 5- and 15-minute load and every mount and
-- interface over 7 and 30 days, so the rollups keep those too.
--
-- load5_avg and load15_avg are NULL in a bucket that was rolled up before
-- they were kept and whose samples are gone.
ALTER TABLE server_metric_rollups
    ADD COLUMN load5_avg  double precision CHECK (load5_avg >= 0),
    ADD COLUMN load15_avg double precision CHECK (load15_avg >= 0);

-- Each mount of a server per UTC hour, built with server_metric_rollups
-- from the disks of the samples. Only the server pages read them, and only
-- per hour. How full a disk is counts like df, as servercheck.Disk.UsedPercent
-- does: used out of used plus available. samples is how many samples had
-- the mount.
CREATE TABLE server_disk_rollups (
    monitor_id       bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    bucket_start     timestamptz      NOT NULL,
    mount            text             NOT NULL CHECK (mount <> ''),
    samples          integer          NOT NULL CHECK (samples > 0),
    used_percent_avg double precision NOT NULL CHECK (used_percent_avg >= 0 AND used_percent_avg <= 100),
    used_percent_max double precision NOT NULL CHECK (used_percent_max >= 0 AND used_percent_max <= 100),
    PRIMARY KEY (monitor_id, bucket_start, mount)
);
-- Every monitor over a time range, such as pruning old rollups.
CREATE INDEX server_disk_rollups_bucket_start ON server_disk_rollups (bucket_start);

-- Each network interface of a server per UTC hour: the average rates over
-- the samples that had the interface.
CREATE TABLE server_interface_rollups (
    monitor_id   bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    bucket_start timestamptz      NOT NULL,
    name         text             NOT NULL CHECK (name <> ''),
    samples      integer          NOT NULL CHECK (samples > 0),
    rx_avg       double precision NOT NULL CHECK (rx_avg >= 0),
    tx_avg       double precision NOT NULL CHECK (tx_avg >= 0),
    PRIMARY KEY (monitor_id, bucket_start, name)
);
CREATE INDEX server_interface_rollups_bucket_start ON server_interface_rollups (bucket_start);

-- Fill in the buckets rolled up so far, but only those whose samples are
-- all still there (as many as the bucket counted): a bucket partly pruned
-- would get averages of only part of it.
WITH complete AS (
    SELECT r.monitor_id, r.period, r.bucket_start, r.bucket_start + ('1 ' || r.period)::interval AS bucket_end
    FROM server_metric_rollups r
    WHERE r.samples = (
        SELECT count(*) FROM server_metrics m
        WHERE m.monitor_id = r.monitor_id AND m.checked_at >= r.bucket_start
            AND m.checked_at < r.bucket_start + ('1 ' || r.period)::interval
    )
)
UPDATE server_metric_rollups r SET load5_avg = s.load5, load15_avg = s.load15
FROM (
    SELECT b.monitor_id, b.period, b.bucket_start, avg(m.load5) AS load5, avg(m.load15) AS load15
    FROM complete b
    JOIN server_metrics m ON m.monitor_id = b.monitor_id AND m.checked_at >= b.bucket_start AND m.checked_at < b.bucket_end
    GROUP BY 1, 2, 3
) s
WHERE r.monitor_id = s.monitor_id AND r.period = s.period AND r.bucket_start = s.bucket_start;

WITH complete AS (
    SELECT r.monitor_id, r.bucket_start
    FROM server_metric_rollups r
    WHERE r.period = 'hour' AND r.samples = (
        SELECT count(*) FROM server_metrics m
        WHERE m.monitor_id = r.monitor_id AND m.checked_at >= r.bucket_start
            AND m.checked_at < r.bucket_start + interval '1 hour'
    )
)
INSERT INTO server_disk_rollups (monitor_id, bucket_start, mount, samples, used_percent_avg, used_percent_max)
SELECT b.monitor_id, b.bucket_start, d.mount, count(*), avg(d.used_percent), max(d.used_percent)
FROM complete b
JOIN server_metrics m ON m.monitor_id = b.monitor_id
    AND m.checked_at >= b.bucket_start AND m.checked_at < b.bucket_start + interval '1 hour'
CROSS JOIN LATERAL (
    SELECT e ->> 'mount' AS mount,
        CASE WHEN (e ->> 'used_bytes')::double precision + (e ->> 'available_bytes')::double precision > 0
            THEN 100 * (e ->> 'used_bytes')::double precision
                / ((e ->> 'used_bytes')::double precision + (e ->> 'available_bytes')::double precision)
            ELSE 0
        END AS used_percent
    FROM jsonb_array_elements(m.disks) AS e
) d
GROUP BY 1, 2, 3;

WITH complete AS (
    SELECT r.monitor_id, r.bucket_start
    FROM server_metric_rollups r
    WHERE r.period = 'hour' AND r.samples = (
        SELECT count(*) FROM server_metrics m
        WHERE m.monitor_id = r.monitor_id AND m.checked_at >= r.bucket_start
            AND m.checked_at < r.bucket_start + interval '1 hour'
    )
)
INSERT INTO server_interface_rollups (monitor_id, bucket_start, name, samples, rx_avg, tx_avg)
SELECT b.monitor_id, b.bucket_start, e ->> 'name', count(*),
    avg((e ->> 'rx_bytes_per_second')::double precision), avg((e ->> 'tx_bytes_per_second')::double precision)
FROM complete b
JOIN server_metrics m ON m.monitor_id = b.monitor_id
    AND m.checked_at >= b.bucket_start AND m.checked_at < b.bucket_start + interval '1 hour'
CROSS JOIN LATERAL jsonb_array_elements(m.interfaces) AS e
GROUP BY 1, 2, 3;

-- +goose Down
DROP TABLE server_interface_rollups;
DROP TABLE server_disk_rollups;
ALTER TABLE server_metric_rollups DROP COLUMN load15_avg, DROP COLUMN load5_avg;
