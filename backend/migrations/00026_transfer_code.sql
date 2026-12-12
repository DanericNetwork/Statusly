-- +goose Up
-- One row with the transfer code of a direct transfer to a new server: the
-- admin of the old master makes a code, and the new server pulls the export
-- with it. Only its hash is stored. A new code replaces the old one.
CREATE TABLE transfer_code (
    singleton      boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    -- SHA-256 of the code's secret; NULL when there is no code.
    secret_hash    bytea,
    created_at     timestamptz,
    expires_at     timestamptz,
    -- When the new server started the stream; the code works only once.
    used_at        timestamptz,
    -- The instance's moving_since during this transfer, so a cancelled
    -- move is noticed and a timeout never ends a later move.
    moving_since   timestamptz,
    -- Whether this transfer started that move (rather than finding one an
    -- admin had started by hand); only then does a failure end it.
    own_move       boolean     NOT NULL DEFAULT false,
    -- Move mode ends by itself at this time, unless the new server reported
    -- success. The stream keeps pushing it forward while it runs.
    deadline       timestamptz,
    -- When the whole export was sent.
    sent_at        timestamptz,
    -- The outcome: done_at and new_url, or failed_at and error.
    done_at        timestamptz,
    new_url        text,
    failed_at      timestamptz,
    error          text,
    -- Wrong codes in a row; at five the routes lock until locked_until.
    wrong_attempts integer     NOT NULL DEFAULT 0,
    locked_until   timestamptz
);

INSERT INTO transfer_code DEFAULT VALUES;

-- moved_to is the new server's URL once a direct transfer finished. It
-- stays while move mode does; cancelling the move clears it.
ALTER TABLE instance ADD COLUMN moved_to text;

-- +goose Down
ALTER TABLE instance DROP COLUMN moved_to;
DROP TABLE transfer_code;
