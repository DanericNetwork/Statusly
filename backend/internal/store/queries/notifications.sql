-- name: ListNotificationChannels :many
SELECT * FROM notification_channels ORDER BY lower(name), id;

-- name: GetNotificationChannel :one
SELECT * FROM notification_channels WHERE id = $1;

-- name: GetNotificationChannelForUpdate :one
-- Locks the row until the transaction ends, so two changes to one channel
-- don't overwrite each other.
SELECT * FROM notification_channels WHERE id = $1 FOR UPDATE;

-- name: CreateNotificationChannel :one
INSERT INTO notification_channels (name, type, config, is_default, enabled, created_at, updated_at)
VALUES (
    sqlc.arg(name), sqlc.arg(type), sqlc.arg(config), sqlc.arg(is_default), sqlc.arg(enabled),
    sqlc.arg(now), sqlc.arg(now)
)
RETURNING *;

-- name: UpdateNotificationChannel :one
UPDATE notification_channels SET
    name = sqlc.arg(name),
    type = sqlc.arg(type),
    config = sqlc.arg(config),
    is_default = sqlc.arg(is_default),
    enabled = sqlc.arg(enabled),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteNotificationChannel :execrows
-- Its links to monitors and its notifications go with it.
DELETE FROM notification_channels WHERE id = $1;

-- name: LockNotificationChannels :many
-- Returns which of ids exist, and keeps them from being deleted until the
-- transaction ends, so linking them to a monitor can't fail halfway.
SELECT id FROM notification_channels
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR KEY SHARE;

-- name: ListMonitorChannelLinks :many
SELECT monitor_id, channel_id FROM monitor_channels ORDER BY monitor_id, channel_id;

-- name: ListMonitorChannelIDs :many
SELECT channel_id FROM monitor_channels WHERE monitor_id = $1 ORDER BY channel_id;

-- name: DeleteMonitorChannels :exec
DELETE FROM monitor_channels WHERE monitor_id = $1;

-- name: AddMonitorChannels :exec
INSERT INTO monitor_channels (monitor_id, channel_id)
SELECT sqlc.arg(monitor_id), unnest(sqlc.arg(channel_ids)::bigint[])
ON CONFLICT DO NOTHING;

-- name: AddDefaultMonitorChannels :exec
-- A new monitor that names no channels gets the default ones.
INSERT INTO monitor_channels (monitor_id, channel_id)
SELECT sqlc.arg(monitor_id), id FROM notification_channels WHERE is_default;

-- name: QueueMonitorNotifications :one
-- One notification per enabled channel of the monitor, in the transaction
-- that changes its status. With sent_by, an agent already sent the alert
-- to the channels in sent_to while it couldn't reach the master: those are
-- logged as sent by the agent and not sent again; the others are queued.
-- Returns how many were queued to send.
WITH queued AS (
    INSERT INTO notifications (channel_id, monitor_id, event, payload, next_attempt_at, sent_at, sent_by, created_at)
    SELECT
        mc.channel_id, mc.monitor_id, sqlc.arg(event), sqlc.arg(payload)::jsonb,
        CASE WHEN s.by IS NULL THEN sqlc.arg(now)::timestamptz END,
        CASE WHEN s.by IS NOT NULL THEN sqlc.arg(now)::timestamptz END,
        s.by,
        sqlc.arg(now)::timestamptz
    FROM monitor_channels mc
    JOIN notification_channels c ON c.id = mc.channel_id
    CROSS JOIN LATERAL (
        SELECT CASE WHEN mc.channel_id = ANY(sqlc.arg(sent_to)::bigint[]) THEN sqlc.narg(sent_by)::text END AS by
    ) s
    WHERE mc.monitor_id = sqlc.arg(monitor_id) AND c.enabled
    RETURNING sent_by
)
SELECT count(*) FILTER (WHERE sent_by IS NULL)::bigint AS to_send FROM queued;

-- name: ListEnabledChannelsByID :many
-- The enabled channels among ids, with their stored configs, for an
-- agent's local alerts.
SELECT * FROM notification_channels
WHERE id = ANY(sqlc.arg(ids)::bigint[]) AND enabled
ORDER BY id;

-- name: ListChannelMonitorLinks :many
-- Which of the monitors link to which of the channels.
SELECT monitor_id, channel_id FROM monitor_channels
WHERE channel_id = ANY(sqlc.arg(channel_ids)::bigint[]) AND monitor_id = ANY(sqlc.arg(monitor_ids)::bigint[])
ORDER BY channel_id, monitor_id;

-- name: QueueChannelNotifications :execrows
-- One notification per enabled channel linked to any of the monitors,
-- about none of them, such as the start of a maintenance window.
INSERT INTO notifications (channel_id, event, payload, next_attempt_at, created_at)
SELECT DISTINCT mc.channel_id, sqlc.arg(event)::text, sqlc.arg(payload)::jsonb, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
FROM monitor_channels mc
JOIN notification_channels c ON c.id = mc.channel_id
WHERE mc.monitor_id = ANY(sqlc.arg(monitor_ids)::bigint[]) AND c.enabled;

-- name: NotifyNotifications :exec
-- Sent inside the queueing transaction, so workers wake on commit and a
-- rolled-back change wakes nobody.
SELECT pg_notify('notifications', '');

-- name: ClaimNotification :one
-- Takes the oldest due notification and moves its next_attempt_at to the
-- end of the lease in one statement, with the channel to send it to. Rows
-- another worker is claiming are skipped, not waited on.
UPDATE notifications n
SET next_attempt_at = sqlc.arg(lease_until)::timestamptz
FROM notification_channels c
WHERE c.id = n.channel_id AND n.id = (
    SELECT d.id FROM notifications d
    WHERE d.next_attempt_at <= sqlc.arg(now)::timestamptz
    ORDER BY d.next_attempt_at, d.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING n.id, n.channel_id, n.monitor_id, n.event, n.payload, n.attempts, c.type, c.config, c.enabled;

-- name: MarkNotificationSent :exec
UPDATE notifications
SET attempts = attempts + 1, sent_at = sqlc.arg(now)::timestamptz, sent_by = sqlc.arg(sent_by),
    next_attempt_at = NULL
WHERE id = sqlc.arg(id);

-- name: RetryNotification :exec
-- A null next_attempt_at gives up on the notification.
UPDATE notifications
SET attempts = attempts + 1, last_error = sqlc.arg(last_error), next_attempt_at = sqlc.narg(next_attempt_at)
WHERE id = sqlc.arg(id);

-- name: NotifyNotificationResult :exec
-- Tells the browsers (GET /api/events) that a notification was sent, will
-- be retried or was given up on. payload is a JSON object.
SELECT pg_notify('notification_result', sqlc.arg(payload)::text);

-- name: ListMonitorNotificationsPage :many
-- One monitor's notifications with their channel, newest first, paged like
-- ListCheckResultsPage. The (monitor_id, created_at) index covers it.
SELECT n.id, n.event, n.attempts, n.next_attempt_at, n.sent_at, n.last_error, n.created_at,
       c.id AS channel_id, c.name AS channel_name, c.type AS channel_type
FROM notifications n
JOIN notification_channels c ON c.id = n.channel_id
WHERE n.monitor_id = sqlc.arg(monitor_id)::bigint
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR (n.created_at, n.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::bigint))
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows);

-- name: NextNotificationAttempt :one
SELECT next_attempt_at FROM notifications
WHERE next_attempt_at IS NOT NULL
ORDER BY next_attempt_at
LIMIT 1;

-- name: PruneNotifications :execrows
-- Sent notifications and those given up on, created before the cutoff.
DELETE FROM notifications WHERE next_attempt_at IS NULL AND created_at < sqlc.arg(before)::timestamptz;

-- name: QueueDefaultChannelNotifications :execrows
-- One notification per enabled default channel, about no monitor, such as
-- a scheduled export that failed.
INSERT INTO notifications (channel_id, event, payload, next_attempt_at, created_at)
SELECT c.id, sqlc.arg(event)::text, sqlc.arg(payload)::jsonb, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz
FROM notification_channels c
WHERE c.is_default AND c.enabled;
