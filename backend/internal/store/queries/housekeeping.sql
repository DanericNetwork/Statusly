-- name: GetHousekeepingRun :one
SELECT * FROM housekeeping_runs
WHERE job = $1;

-- name: StartHousekeepingRun :exec
INSERT INTO housekeeping_runs (job, started_at, finished_at, error)
VALUES ($1, $2, NULL, NULL)
ON CONFLICT (job) DO UPDATE
SET started_at = EXCLUDED.started_at, finished_at = NULL, error = NULL;

-- name: FinishHousekeepingRun :exec
UPDATE housekeeping_runs
SET finished_at = $2, error = $3
WHERE job = $1;

-- name: TryHousekeepingLock :one
-- Session-level: hold the connection until UnlockHousekeeping.
SELECT pg_try_advisory_lock(hashtextextended('statusly.housekeeping.' || sqlc.arg(job)::text, 0))::boolean AS locked;

-- name: UnlockHousekeeping :one
SELECT pg_advisory_unlock(hashtextextended('statusly.housekeeping.' || sqlc.arg(job)::text, 0))::boolean AS unlocked;
