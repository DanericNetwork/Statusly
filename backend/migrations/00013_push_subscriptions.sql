-- +goose Up
-- One row per device that turned web push on: the push service's endpoint
-- and the browser's keys, as PushSubscription.toJSON() gives them (p256dh
-- and auth, base64url). The keys only let us encrypt a message for that
-- browser, so they are stored as is. An endpoint belongs to one browser, so
-- it is unique: subscribing again with it, after another user signed in on
-- the same device, moves it to that user. A push service that answers 404
-- or 410 has dropped it, and the row is deleted.
CREATE TABLE push_subscriptions (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    endpoint   text        NOT NULL UNIQUE CHECK (endpoint <> ''),
    p256dh     text        NOT NULL CHECK (p256dh <> ''),
    auth       text        NOT NULL CHECK (auth <> ''),
    user_agent text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX push_subscriptions_user ON push_subscriptions (user_id);

-- +goose Down
DROP TABLE push_subscriptions;
