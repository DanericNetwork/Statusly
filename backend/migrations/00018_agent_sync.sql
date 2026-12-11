-- +goose Up
-- acked_seq is the sequence number of the newest result batch an agent sent
-- (POST /api/agent/v1/results). A batch whose number is not above it was
-- stored before, so sending a batch again stores nothing twice. Enrolling
-- again starts the count over.
ALTER TABLE agents ADD COLUMN acked_seq bigint NOT NULL DEFAULT 0 CHECK (acked_seq >= 0);

-- Results an agent buffered while it couldn't reach the master arrive late,
-- after the rollups of their hours were built. Each such batch adds the
-- oldest checked_at here, and the next build_rollups run rebuilds from the
-- oldest row and deletes the rows, in one transaction.
CREATE TABLE check_rollup_backfill (
    since timestamptz NOT NULL
);

-- +goose Down
DROP TABLE check_rollup_backfill;
ALTER TABLE agents DROP COLUMN acked_seq;
