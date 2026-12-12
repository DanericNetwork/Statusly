package housekeeping

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// secondBackend opens another pool on the same database, as a second
// backend would: its own connections, so advisory locks contend.
func secondBackend(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	other, err := pgxpool.NewWithConfig(t.Context(), pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	return other
}

func TestJobRunsOnceAcrossTwoBackends(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	other := secondBackend(t, pool)

	var runs atomic.Int32
	release := make(chan struct{})
	job := Job{Name: "count", Every: time.Hour, Run: func(context.Context) error {
		runs.Add(1)
		<-release // hold the lock while the other backend tries
		return nil
	}}
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	a := New(pool, quiet, job)
	b := New(other, quiet, job)
	a.now, b.now = now, now

	// Both at once: one runs, the other finds the lock taken.
	var wg sync.WaitGroup
	results := make(chan bool, 2)
	for _, r := range []*Runner{a, b} {
		wg.Go(func() {
			ran, err := r.runJob(t.Context(), job)
			if err != nil {
				t.Error(err)
			}
			results <- ran
		})
	}
	// Whichever lost the lock returns without blocking; then let the
	// winner finish.
	first := <-results
	if first {
		t.Fatal("a runner returned while the job was still blocked")
	}
	close(release)
	wg.Wait()
	if !<-results {
		t.Fatal("neither runner ran the job")
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("runs = %d, want 1", got)
	}

	// Afterwards, the other backend sees the recorded run and skips it.
	a.RunDue(t.Context())
	b.RunDue(t.Context())
	if got := runs.Load(); got != 1 {
		t.Fatalf("runs after RunDue = %d, want 1", got)
	}

	// Once the interval has passed, it is due again, for one of them.
	clock = clock.Add(time.Hour)
	b.RunDue(t.Context())
	a.RunDue(t.Context())
	if got := runs.Load(); got != 2 {
		t.Fatalf("runs an hour later = %d, want 2", got)
	}
}

func TestJobOutcomeIsRecorded(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	q := store.New(pool)
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	fail := Job{Name: "fail", Every: time.Minute, Run: func(context.Context) error { return errors.New("disk full") }}
	boom := Job{Name: "boom", Every: time.Minute, Run: func(context.Context) error { panic("kaboom") }}
	ok := Job{Name: "ok", Every: time.Minute, Run: func(context.Context) error { return nil }}
	r := New(pool, quiet, fail, boom, ok)
	r.now = func() time.Time { return clock }
	r.RunDue(t.Context()) // a failing or panicking job doesn't stop the others

	for name, want := range map[string]string{"fail": "disk full", "boom": "panic: kaboom", "ok": ""} {
		run, err := q.GetHousekeepingRun(t.Context(), name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if run.FinishedAt == nil {
			t.Errorf("%s: not finished", name)
		}
		got := ""
		if run.Error != nil {
			got = *run.Error
		}
		if got != want {
			t.Errorf("%s: error = %q, want %q", name, got, want)
		}
	}

	// The lock is released after each job, panic or not. pg_locks covers
	// the whole server, where tests of other packages take their own.
	var held int
	err := pool.QueryRow(t.Context(), `
		SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&held)
	if err != nil || held != 0 {
		t.Errorf("advisory locks held = %d, %v", held, err)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	var runs atomic.Int32
	r := New(pool, quiet, Job{Name: "once", Every: time.Hour, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	deadline := time.After(10 * time.Second)
	for runs.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("job did not run at start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestPausedRunnerStartsNothing(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	var runs atomic.Int32
	var paused atomic.Bool
	paused.Store(true)
	r := New(pool, quiet, Job{Name: "count", Every: time.Hour, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}}).PauseWhile(paused.Load)
	r.RunDue(t.Context())
	if n := runs.Load(); n != 0 {
		t.Fatalf("%d runs while paused, want 0", n)
	}
	paused.Store(false)
	r.RunDue(t.Context())
	if n := runs.Load(); n != 1 {
		t.Errorf("%d runs after the pause, want 1", n)
	}
}
