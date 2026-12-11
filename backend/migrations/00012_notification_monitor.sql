-- +goose Up
-- The monitor a notification is about, so the monitor page can show its
-- delivery log. A notification outlives its monitor (the payload keeps the
-- name, so a pending alert is still sent), hence SET NULL rather than
-- CASCADE. A test is about no monitor.
ALTER TABLE notifications
    ADD COLUMN monitor_id bigint REFERENCES monitors (id) ON DELETE SET NULL;

UPDATE notifications n
SET monitor_id = m.id
FROM monitors m
WHERE jsonb_typeof(n.payload -> 'monitor' -> 'id') = 'number'
  AND m.id = (n.payload -> 'monitor' ->> 'id')::bigint;

CREATE INDEX notifications_monitor ON notifications (monitor_id, created_at) WHERE monitor_id IS NOT NULL;

-- +goose Down
ALTER TABLE notifications DROP COLUMN monitor_id;
