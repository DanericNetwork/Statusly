-- +goose Up
-- How a display draws attention when a monitor goes down or a server goes
-- offline: not at all, a red pulse around the screen's edge, or a banner
-- over the screen for a few seconds. It plays once per new problem, and
-- again every alert_repeat_minutes while the problem lasts; 0 never repeats.
ALTER TABLE displays
    ADD COLUMN alert text NOT NULL DEFAULT 'off' CHECK (alert IN ('off', 'pulse', 'banner')),
    ADD COLUMN alert_repeat_minutes integer NOT NULL DEFAULT 0 CHECK (alert_repeat_minutes BETWEEN 0 AND 1440);

-- +goose Down
ALTER TABLE displays
    DROP COLUMN alert,
    DROP COLUMN alert_repeat_minutes;
