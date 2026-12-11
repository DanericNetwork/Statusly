-- +goose Up
-- One row per sample a server monitor's agent sent with a check result:
-- the health of the host the agent runs on. The values the charts read
-- over time are columns; the per-mount and per-interface values, which
-- only the newest sample shows, are kept as sent in disks and interfaces.
-- disk_used_percent is the fullest disk's share in use, the way df counts
-- it, or NULL when the host reported no disks; net_rx/net_tx are the sums
-- over every interface. A sample is written in the transaction of its
-- check result, so it is rolled up and pruned with the results.
CREATE TABLE server_metrics (
    monitor_id              bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    checked_at              timestamptz      NOT NULL,
    cpu_percent             double precision NOT NULL CHECK (cpu_percent >= 0 AND cpu_percent <= 100),
    load1                   double precision NOT NULL CHECK (load1 >= 0),
    load5                   double precision NOT NULL CHECK (load5 >= 0),
    load15                  double precision NOT NULL CHECK (load15 >= 0),
    memory_used_bytes       bigint           NOT NULL CHECK (memory_used_bytes >= 0),
    memory_total_bytes      bigint           NOT NULL CHECK (memory_total_bytes >= 0),
    swap_used_bytes         bigint           NOT NULL CHECK (swap_used_bytes >= 0),
    swap_total_bytes        bigint           NOT NULL CHECK (swap_total_bytes >= 0),
    disk_used_percent       double precision CHECK (disk_used_percent >= 0 AND disk_used_percent <= 100),
    net_rx_bytes_per_second double precision NOT NULL CHECK (net_rx_bytes_per_second >= 0),
    net_tx_bytes_per_second double precision NOT NULL CHECK (net_tx_bytes_per_second >= 0),
    uptime_seconds          bigint           NOT NULL CHECK (uptime_seconds >= 0),
    os                      text             NOT NULL DEFAULT '',
    kernel                  text             NOT NULL DEFAULT '',
    disks                   jsonb            NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(disks) = 'array'),
    interfaces              jsonb            NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(interfaces) = 'array'),
    PRIMARY KEY (monitor_id, checked_at)
);
-- Every monitor over a time range, such as pruning old samples.
CREATE INDEX server_metrics_checked_at ON server_metrics (checked_at);

-- Server samples summed up per monitor per hour and per UTC day, like
-- check_rollups, for the 7-, 30- and 90-day charts. The build_rollups
-- housekeeping job rebuilds them with check_rollups. Values are averages
-- over the bucket's samples, except cpu_max and disk_used_percent_max (the
-- fullest disk at its fullest, NULL when no sample had disks) and the
-- totals, which are the largest seen.
CREATE TABLE server_metric_rollups (
    monitor_id            bigint           NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    period                text             NOT NULL CHECK (period IN ('hour', 'day')),
    bucket_start          timestamptz      NOT NULL,
    samples               integer          NOT NULL CHECK (samples > 0),
    cpu_avg               double precision NOT NULL CHECK (cpu_avg >= 0 AND cpu_avg <= 100),
    cpu_max               double precision NOT NULL CHECK (cpu_max >= 0 AND cpu_max <= 100),
    load1_avg             double precision NOT NULL CHECK (load1_avg >= 0),
    memory_used_avg       double precision NOT NULL CHECK (memory_used_avg >= 0),
    memory_total_bytes    bigint           NOT NULL CHECK (memory_total_bytes >= 0),
    swap_used_avg         double precision NOT NULL CHECK (swap_used_avg >= 0),
    swap_total_bytes      bigint           NOT NULL CHECK (swap_total_bytes >= 0),
    disk_used_percent_max double precision CHECK (disk_used_percent_max >= 0 AND disk_used_percent_max <= 100),
    net_rx_avg            double precision NOT NULL CHECK (net_rx_avg >= 0),
    net_tx_avg            double precision NOT NULL CHECK (net_tx_avg >= 0),
    PRIMARY KEY (monitor_id, period, bucket_start)
);
-- Every monitor over a time range, such as pruning old rollups.
CREATE INDEX server_metric_rollups_period_bucket_start ON server_metric_rollups (period, bucket_start);

-- +goose Down
DROP TABLE server_metric_rollups;
DROP TABLE server_metrics;
