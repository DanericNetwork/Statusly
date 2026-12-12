// Package queue works a Postgres table of jobs in the background: claim a
// due job, run it, mark it done, or back off and try again later.
//
// A Queue supplies the table's SQL; the Worker supplies the loop around it.
// The claim must take one due row with FOR UPDATE SKIP LOCKED and move its
// run time past the job's longest possible run in the same statement (the
// lease), so two workers never take the same row and a job whose worker
// crashed runs again once the lease runs out. Whoever adds a job sends a
// NOTIFY on the queue's channel in the same transaction; Postgres delivers
// it on commit, and the worker wakes at once. An idle worker otherwise
// sleeps until the next job is due, MaxIdle at most.
//
// A job that returns an error or panics is handed to Queue.Fail, which
// records the error and picks the next try (see Backoff) or gives up. A
// panic is logged with its stack and the worker goes on. When the context
// ends the worker stops claiming, and a running job gets Grace to finish.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// MaxIdle is the longest an idle worker sleeps without a notification,
	// so a missed one delays a job by at most this long.
	MaxIdle = time.Minute
	// Grace is how long a running job may go on after shutdown begins.
	Grace = 20 * time.Second
	// bookkeepingTimeout bounds Done and Fail, which run even during
	// shutdown so a finished job isn't run again.
	bookkeepingTimeout = 5 * time.Second
	// retryDelay is the pause after the queue itself fails, for example
	// while Postgres is unreachable.
	retryDelay = 5 * time.Second
)

// Queue is one table of jobs. Every function gets the worker's clock, so
// tests can move time.
type Queue[J any] struct {
	// Name identifies the queue in logs.
	Name string
	// Channel is the NOTIFY channel that announces a new job.
	Channel string
	// Claim takes one job that is due at now and leases it. ok is false
	// when no job is due.
	Claim func(ctx context.Context, now time.Time) (job J, ok bool, err error)
	// Run does the job.
	Run func(ctx context.Context, job J) error
	// Done marks the job finished, usually by deleting it.
	Done func(ctx context.Context, job J) error
	// Fail records a failed run: it sets the next try, or gives up.
	Fail func(ctx context.Context, job J, runErr error, now time.Time) error
	// NextRun returns when the next job is due; ok is false when there is
	// none.
	NextRun func(ctx context.Context) (at time.Time, ok bool, err error)
}

// Worker runs the jobs of one Queue.
type Worker[J any] struct {
	pool *pgxpool.Pool
	q    Queue[J]
	log  *slog.Logger
	now  func() time.Time
	// grace is Grace; tests shorten it.
	grace time.Duration
	// paused, when set and true, stops the worker claiming jobs.
	paused func() bool
}

// NewWorker returns a Worker for q. A nil logger means slog.Default().
func NewWorker[J any](pool *pgxpool.Pool, q Queue[J], logger *slog.Logger) *Worker[J] {
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker[J]{pool: pool, q: q, log: logger.With("queue", q.Name), now: time.Now, grace: Grace}
}

// SetClock replaces the worker's clock, for tests that move time.
func (w *Worker[J]) SetClock(now func() time.Time) { w.now = now }

// PauseWhile stops the worker claiming jobs while paused returns true, as
// during a move. A job already running finishes. The worker checks again
// at least every MaxIdle and whenever its channel is notified.
func (w *Worker[J]) PauseWhile(paused func() bool) *Worker[J] {
	w.paused = paused
	return w
}

func (w *Worker[J]) isPaused() bool { return w.paused != nil && w.paused() }

// Run works the queue until ctx ends, then returns once the running job,
// if any, has finished or its grace has run out.
func (w *Worker[J]) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	listening := make(chan struct{})
	go func() {
		defer close(listening)
		Listen(ctx, w.pool, w.q.Channel, wake, w.log)
	}()
	defer func() { <-listening }()

	for ctx.Err() == nil {
		// While paused it sleeps MaxIdle: a cancel notifies the channel.
		wait := MaxIdle
		if !w.isPaused() {
			if err := w.Drain(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				w.log.ErrorContext(ctx, "queue worker failed; retrying", "error", err)
				wait = retryDelay
			} else if at, ok, err := w.nextRun(ctx); err != nil {
				w.log.WarnContext(ctx, "queue worker can't read the next run time", "error", err)
			} else if ok && !w.isPaused() {
				wait = min(max(at.Sub(w.now()), 0), MaxIdle)
			}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// Drain runs due jobs, one after another, until none is due or ctx ends.
// It returns an error when the queue's own bookkeeping fails; a job's
// failure goes to Queue.Fail instead.
func (w *Worker[J]) Drain(ctx context.Context) error {
	for ctx.Err() == nil {
		ran, err := w.next(ctx)
		if err != nil || !ran {
			return err
		}
	}
	return nil
}

// next claims and runs one job. A panic anywhere in it is logged and
// returned as an error, so the worker goes on.
func (w *Worker[J]) next(ctx context.Context) (ran bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			w.log.ErrorContext(ctx, "queue worker panicked", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	if w.isPaused() {
		return false, nil
	}
	job, ok, err := w.q.Claim(ctx, w.now())
	if err != nil {
		return false, fmt.Errorf("claim: %w", err)
	}
	if !ok {
		return false, nil
	}

	runErr := w.run(ctx, job)

	// The outcome is recorded even when shutdown has begun, so a finished
	// job isn't run again and a failed one keeps its backoff.
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	if runErr == nil {
		if err := w.q.Done(bctx, job); err != nil {
			return true, fmt.Errorf("mark done: %w", err)
		}
		return true, nil
	}
	if err := w.q.Fail(bctx, job, runErr, w.now()); err != nil {
		return true, errors.Join(runErr, fmt.Errorf("record failure: %w", err))
	}
	return true, nil
}

// run runs one job. It sees cancellation only once shutdown has begun and
// its grace has run out. A panic becomes its error.
func (w *Worker[J]) run(ctx context.Context, job J) (err error) {
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-finished:
			return
		case <-ctx.Done():
		}
		t := time.NewTimer(w.grace)
		defer t.Stop()
		select {
		case <-finished:
		case <-t.C:
			cancel()
		}
	}()
	defer func() {
		if p := recover(); p != nil {
			w.log.ErrorContext(ctx, "queue job panicked", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return w.q.Run(jobCtx, job)
}

func (w *Worker[J]) nextRun(ctx context.Context) (at time.Time, ok bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return w.q.NextRun(ctx)
}

// Listen holds a connection that LISTENs on channel and pokes wake on every
// notification, until ctx ends. It reconnects when it loses the connection,
// and pokes wake each time it starts listening, so work added while it
// wasn't listening isn't left waiting. wake should have a buffer of one:
// a poke while one is pending is dropped.
func Listen(ctx context.Context, pool *pgxpool.Pool, channel string, wake chan<- struct{}, logger *slog.Logger) {
	for {
		err := listenOnce(ctx, pool, channel, wake)
		if ctx.Err() != nil {
			return
		}
		logger.WarnContext(ctx, "listener stopped; retrying", "channel", channel, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

func listenOnce(ctx context.Context, pool *pgxpool.Pool, channel string, wake chan<- struct{}) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		// Back in the pool, the connection must not keep collecting
		// notifications. A broken one fails here and the pool drops it.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, "UNLISTEN *"); err != nil {
			_ = conn.Conn().Close(uctx)
		}
		conn.Release()
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
		return err
	}
	for {
		poke(wake)
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
	}
}

func poke(wake chan<- struct{}) {
	select {
	case wake <- struct{}{}:
	default: // already poked
	}
}

// Backoff is the wait before try attempt+1 after attempt failed tries:
// base, doubling each time, up to limit.
func Backoff(attempt int, base, limit time.Duration) time.Duration {
	d := base
	for i := 1; i < attempt && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}
