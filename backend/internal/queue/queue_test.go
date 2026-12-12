package queue

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memQueue is a queue in memory: jobs are names, run by the run function.
type memQueue struct {
	mu     sync.Mutex
	jobs   []string
	done   []string
	failed map[string]error
}

func (m *memQueue) queue(run func(context.Context, string) error, claim func()) Queue[string] {
	return Queue[string]{
		Name: "test",
		Claim: func(context.Context, time.Time) (string, bool, error) {
			if claim != nil {
				claim()
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if len(m.jobs) == 0 {
				return "", false, nil
			}
			job := m.jobs[0]
			m.jobs = m.jobs[1:]
			return job, true, nil
		},
		Run: run,
		Done: func(_ context.Context, job string) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.done = append(m.done, job)
			return nil
		},
		Fail: func(_ context.Context, job string, err error, _ time.Time) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.failed[job] = err
			return nil
		},
	}
}

func newMem(jobs ...string) *memQueue { return &memQueue{jobs: jobs, failed: map[string]error{}} }

func logger(w io.Writer) *slog.Logger { return slog.New(slog.NewJSONHandler(w, nil)) }

func TestDrainRunsEveryDueJob(t *testing.T) {
	m := newMem("a", "b", "c")
	w := NewWorker(nil, m.queue(func(_ context.Context, job string) error {
		if job == "b" {
			return errors.New("smtp down")
		}
		return nil
	}, nil), logger(io.Discard))
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(m.done, ",") != "a,c" || m.failed["b"] == nil || m.failed["b"].Error() != "smtp down" {
		t.Errorf("done %v, failed %v", m.done, m.failed)
	}
}

func TestPanicIsLoggedAndTheWorkerGoesOn(t *testing.T) {
	var logs strings.Builder
	m := newMem("boom", "fine")
	w := NewWorker(nil, m.queue(func(_ context.Context, job string) error {
		if job == "boom" {
			panic("template exploded")
		}
		return nil
	}, nil), logger(&logs))
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := m.failed["boom"]; err == nil || err.Error() != "panic: template exploded" {
		t.Errorf("failed %v", m.failed)
	}
	if len(m.done) != 1 || m.done[0] != "fine" {
		t.Errorf("done %v: the worker stopped after the panic", m.done)
	}
	if !strings.Contains(logs.String(), "queue job panicked") || !strings.Contains(logs.String(), "goroutine") {
		t.Errorf("the panic was not logged with its stack: %s", logs.String())
	}
}

func TestPanicInTheQueueIsAnError(t *testing.T) {
	var logs strings.Builder
	m := newMem("a")
	panicked := false
	w := NewWorker(nil, m.queue(func(context.Context, string) error { return nil }, func() {
		if !panicked {
			panicked = true
			panic("bad claim")
		}
	}), logger(&logs))
	if err := w.Drain(t.Context()); err == nil || err.Error() != "panic: bad claim" {
		t.Fatalf("Drain = %v", err)
	}
	if !strings.Contains(logs.String(), "queue worker panicked") {
		t.Errorf("not logged: %s", logs.String())
	}
	if err := w.Drain(t.Context()); err != nil || len(m.done) != 1 {
		t.Errorf("after the panic: %v, done %v", err, m.done)
	}
}

func TestShutdownGivesTheRunningJobItsGrace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	var jobErr error
	m := newMem("slow", "next")
	w := NewWorker(nil, m.queue(func(jobCtx context.Context, job string) error {
		if job != "slow" {
			return nil
		}
		close(started)
		<-jobCtx.Done()
		jobErr = jobCtx.Err()
		return jobErr
	}, nil), logger(io.Discard))
	w.grace = 50 * time.Millisecond

	go func() { <-started; cancel() }()
	begin := time.Now()
	_ = w.Drain(ctx)
	if waited := time.Since(begin); waited < w.grace {
		t.Errorf("the job was stopped after %v, before its grace of %v", waited, w.grace)
	}
	if !errors.Is(jobErr, context.Canceled) || m.failed["slow"] == nil {
		t.Errorf("job error %v, failed %v", jobErr, m.failed)
	}
	if len(m.jobs) != 1 {
		t.Errorf("the worker claimed %v after shutdown", m.done)
	}
}

func TestBackoff(t *testing.T) {
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 15 * time.Second},
		{2, 30 * time.Second},
		{3, time.Minute},
		{6, 8 * time.Minute},
		{7, 10 * time.Minute},
		{1000, 10 * time.Minute},
	}
	for _, tt := range tests {
		if got := Backoff(tt.attempt, 15*time.Second, 10*time.Minute); got != tt.want {
			t.Errorf("Backoff(%d) = %v, want %v", tt.attempt, got, tt.want)
		}
	}
}

func TestPausedWorkerClaimsNothing(t *testing.T) {
	m := newMem("a", "b")
	var paused atomic.Bool
	paused.Store(true)
	w := NewWorker(nil, m.queue(func(context.Context, string) error { return nil }, nil), logger(io.Discard)).
		PauseWhile(paused.Load)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(m.done) != 0 || len(m.jobs) != 2 {
		t.Fatalf("while paused: done %v, left %v; want nothing done", m.done, m.jobs)
	}
	paused.Store(false)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(m.done, ",") != "a,b" {
		t.Errorf("after the pause: done %v, want a,b", m.done)
	}
}
