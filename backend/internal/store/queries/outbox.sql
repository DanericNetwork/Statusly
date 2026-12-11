-- name: QueueMail :exec
INSERT INTO outbox (to_address, subject, text_body, html_body, run_at, created_at)
VALUES ($1, $2, $3, $4, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz);

-- name: NotifyOutbox :exec
-- Sent inside the queueing transaction, so workers wake on commit and a
-- rolled-back mail wakes nobody.
SELECT pg_notify('outbox', '');

-- name: ClaimMail :one
-- Takes the oldest due mail and moves its run_at to the end of the lease in
-- one statement. Rows another worker is claiming are skipped, not waited on.
UPDATE outbox
SET run_at = sqlc.arg(lease_until)::timestamptz
WHERE id = (
    SELECT o.id FROM outbox o
    WHERE o.run_at <= sqlc.arg(now)::timestamptz
    ORDER BY o.run_at, o.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: DeleteMail :exec
DELETE FROM outbox WHERE id = $1;

-- name: RetryMail :exec
UPDATE outbox
SET attempts = attempts + 1, last_error = $2, run_at = sqlc.arg(run_at)::timestamptz
WHERE id = $1;

-- name: NextMailRun :one
SELECT run_at FROM outbox ORDER BY run_at LIMIT 1;
