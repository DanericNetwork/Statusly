-- +goose Up
-- Mail waiting to be sent. A mail is queued here, inside the transaction
-- that causes it, and a worker sends it: a slow or failing SMTP server then
-- never holds up a request, and nothing is lost while it is down.
-- Workers claim a due row with FOR UPDATE SKIP LOCKED and move run_at past
-- the send in the same statement, so two workers never take the same row and
-- a crash retries it once that lease runs out. A failed send moves run_at by
-- a growing backoff; a sent mail is deleted, so links in it don't linger.
CREATE TABLE outbox (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    to_address text        NOT NULL,
    subject    text        NOT NULL,
    text_body  text        NOT NULL,
    html_body  text        NOT NULL,
    attempts   integer     NOT NULL DEFAULT 0,
    last_error text,
    run_at     timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX outbox_run_at ON outbox (run_at);

-- +goose Down
DROP TABLE outbox;
