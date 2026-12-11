-- +goose Up
-- A notification channel is where alerts go: its type names a notifier in
-- Go code (internal/notify), so there is no table of types; config holds
-- that type's own settings, validated by its notifier before it is stored.
-- Secret settings, such as a webhook's signing secret, are encrypted in
-- config (crypt.Box). New monitors get the default channels; a channel that
-- is not enabled gets no new notifications.
CREATE TABLE notification_channels (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text        NOT NULL CHECK (name <> ''),
    type       text        NOT NULL CHECK (type <> ''),
    config     jsonb       NOT NULL CHECK (jsonb_typeof(config) = 'object'),
    is_default boolean     NOT NULL DEFAULT false,
    enabled    boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

-- Which channels a monitor's alerts go to.
CREATE TABLE monitor_channels (
    monitor_id bigint NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    channel_id bigint NOT NULL REFERENCES notification_channels (id) ON DELETE CASCADE,
    PRIMARY KEY (monitor_id, channel_id)
);
CREATE INDEX monitor_channels_channel ON monitor_channels (channel_id);

-- The outbox: one row per event per channel, added in the transaction that
-- changes the monitor's status, so an alert is sent if and only if the
-- change commits. payload is the event (notify.Event) as JSON; the message
-- is rendered from it when it is sent.
-- Workers claim a due row with FOR UPDATE SKIP LOCKED and move
-- next_attempt_at past the send in the same statement, so two workers never
-- take the same row and a crash retries it once that lease runs out. A
-- failed send moves next_attempt_at by a growing backoff. A sent row, or one
-- given up on, has no next_attempt_at; it stays as a delivery log until
-- housekeeping prunes it. sent_by is who sent it: 'master' or an agent's id.
CREATE TABLE notifications (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    channel_id      bigint      NOT NULL REFERENCES notification_channels (id) ON DELETE CASCADE,
    event           text        NOT NULL CHECK (event <> ''),
    payload         jsonb       NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    attempts        integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at timestamptz,
    sent_at         timestamptz,
    sent_by         text        CHECK (sent_by <> ''),
    last_error      text,
    created_at      timestamptz NOT NULL,
    CHECK ((sent_at IS NULL) = (sent_by IS NULL)),
    CHECK (sent_at IS NULL OR next_attempt_at IS NULL)
);
CREATE INDEX notifications_due ON notifications (next_attempt_at) WHERE next_attempt_at IS NOT NULL;
CREATE INDEX notifications_channel ON notifications (channel_id);
CREATE INDEX notifications_created_at ON notifications (created_at);

-- +goose Down
DROP TABLE notifications;
DROP TABLE monitor_channels;
DROP TABLE notification_channels;
