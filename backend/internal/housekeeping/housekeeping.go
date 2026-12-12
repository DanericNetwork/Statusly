// Package housekeeping runs scheduled jobs, such as pruning old rows, from
// a ticker in `statusly serve`.
//
// Every backend runs the ticker, but a job runs once per interval across
// all of them: a backend takes a Postgres advisory lock for the job
// (pg_try_advisory_lock, so the others skip instead of waiting), checks the
// last run in housekeeping_runs, and only then runs it and records the
// outcome. The schedule lives in the table, so it survives restarts.
package housekeeping

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Tick is how often the runner looks for due jobs.
const Tick = time.Minute

// finishTimeout bounds recording a run's outcome and unlocking after the
// context is canceled, as on SIGTERM.
const finishTimeout = 5 * time.Second

// Job is one scheduled task.
type Job struct {
	// Name identifies the job in housekeeping_runs and in the lock.
	Name string
	// Every is the time from the start of one run to the next.
	Every time.Duration
	// Run does the work. A returned error is recorded and logged; a panic
	// is recovered and handled the same way.
	Run func(ctx context.Context) error
}

// Runner runs jobs when they are due.
type Runner struct {
	pool *pgxpool.Pool
	jobs []Job
	log  *slog.Logger
	now  func() time.Time
	// paused, when set and true, stops the runner starting jobs.
	paused func() bool
}

// New returns a Runner for jobs. A nil logger means slog.Default().
func New(pool *pgxpool.Pool, logger *slog.Logger, jobs ...Job) *Runner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{pool: pool, jobs: jobs, log: logger, now: time.Now}
}

// PauseWhile stops the runner starting jobs while paused returns true, as
// during a move. A job already running finishes; due jobs run at the first
// tick after the pause.
func (r *Runner) PauseWhile(paused func() bool) *Runner {
	r.paused = paused
	return r
}

// Run looks for due jobs right away and then every Tick, until ctx is
// done. A job that is running when ctx is canceled sees the cancellation;
// Run returns once it has stopped.
func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	for {
		r.RunDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunDue runs, one after another, each job that is due and that no other
// backend is running.
func (r *Runner) RunDue(ctx context.Context) {
	for _, job := range r.jobs {
		if ctx.Err() != nil || (r.paused != nil && r.paused()) {
			return
		}
		if _, err := r.runJob(ctx, job); err != nil {
			r.log.ErrorContext(ctx, "housekeeping job failed", "job", job.Name, "error", err)
		}
	}
}

// runJob runs job if it is due and the lock is free. ran reports whether
// it ran; err is the job's error or one from the bookkeeping around it.
func (r *Runner) runJob(ctx context.Context, job Job) (ran bool, err error) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire connection: %w", err)
	}
	// An advisory lock belongs to the connection, so the same connection
	// takes it, does the bookkeeping and gives it back.
	q := store.New(conn)
	locked, err := q.TryHousekeepingLock(ctx, job.Name)
	if err != nil {
		conn.Release()
		return false, fmt.Errorf("lock: %w", err)
	}
	if !locked {
		conn.Release() // another backend is running it
		return false, nil
	}
	defer func() {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
		defer cancel()
		if _, uerr := q.UnlockHousekeeping(fctx, job.Name); uerr != nil {
			// The connection may still hold the lock: close it rather than
			// hand it back to the pool, so Postgres drops the lock.
			_ = conn.Conn().Close(fctx)
			err = errors.Join(err, fmt.Errorf("unlock: %w", uerr))
		}
		conn.Release()
	}()

	// Check under the lock, so a backend that waited out another's run
	// doesn't run the job again straight after.
	last, err := q.GetHousekeepingRun(ctx, job.Name)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, fmt.Errorf("read last run: %w", err)
	case r.now().Before(last.StartedAt.Add(job.Every)):
		return false, nil
	}

	if err := q.StartHousekeepingRun(ctx, store.StartHousekeepingRunParams{Job: job.Name, StartedAt: r.now()}); err != nil {
		return false, fmt.Errorf("record start: %w", err)
	}
	started := r.now()
	jobErr := r.call(ctx, job)

	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	finished := r.now()
	var msg *string
	if jobErr != nil {
		s := jobErr.Error()
		msg = &s
	}
	if err := q.FinishHousekeepingRun(fctx, store.FinishHousekeepingRunParams{Job: job.Name, FinishedAt: &finished, Error: msg}); err != nil {
		return true, errors.Join(jobErr, fmt.Errorf("record finish: %w", err))
	}
	if jobErr == nil {
		r.log.InfoContext(ctx, "housekeeping job done", "job", job.Name, "duration_ms", finished.Sub(started).Milliseconds())
	}
	return true, jobErr
}

// call runs the job and turns a panic into an error.
func (r *Runner) call(ctx context.Context, job Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
			r.log.ErrorContext(ctx, "housekeeping job panicked", "job", job.Name, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	return job.Run(ctx)
}
