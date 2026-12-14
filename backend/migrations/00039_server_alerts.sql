-- +goose Up
-- A server monitor's config now says what a breach of each metric does
-- ("alerts": off, notify or down, after for_minutes) and whether a restart
-- sends an alert ("notify_reboot"). Without them a monitor notifies, so the
-- monitors that exist get settings that keep them going down at the first
-- breach, as they did, and no restart alerts. Swap is new and off (its
-- threshold defaults to 0), so it gets the default.
UPDATE monitors
SET config = config || '{
    "alerts": {
        "cpu": {"action": "down", "for_minutes": 0},
        "memory": {"action": "down", "for_minutes": 0},
        "swap": {"action": "notify", "for_minutes": 5},
        "disk": {"action": "down", "for_minutes": 0},
        "load": {"action": "down", "for_minutes": 0}
    },
    "notify_reboot": false
}'::jsonb
WHERE type = 'server';

-- The breaches going on at a server monitor's location: a metric (and for
-- a disk its mount) past its threshold since since. alerted_at is when its
-- server alert went out, NULL before that and for a breach that doesn't
-- notify. A breach that ends is deleted, after its resolved alert if one
-- went out.
CREATE TABLE server_breaches (
    monitor_id bigint      NOT NULL,
    location   text        NOT NULL,
    metric     text        NOT NULL CHECK (metric IN ('cpu', 'memory', 'swap', 'disk', 'load')),
    mount      text        NOT NULL DEFAULT '',
    since      timestamptz NOT NULL,
    alerted_at timestamptz,
    PRIMARY KEY (monitor_id, location, metric, mount),
    FOREIGN KEY (monitor_id, location) REFERENCES monitor_locations (monitor_id, location) ON DELETE CASCADE
);

-- When the server at a server monitor's location last started, as its
-- samples tell (checked_at minus the uptime), to notice a restart.
CREATE TABLE server_boots (
    monitor_id bigint      NOT NULL,
    location   text        NOT NULL,
    booted_at  timestamptz NOT NULL,
    PRIMARY KEY (monitor_id, location),
    FOREIGN KEY (monitor_id, location) REFERENCES monitor_locations (monitor_id, location) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE server_boots;
DROP TABLE server_breaches;
UPDATE monitors
SET config = config - 'alerts' - 'notify_reboot' - 'swap_percent'
WHERE type = 'server';
