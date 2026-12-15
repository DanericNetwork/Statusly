package agent

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// checked is one check a monitor's job ran.
type checked struct {
	monitor agentapi.Monitor
	result  agentapi.Result
}

// scheduler runs one job per monitor: a goroutine that checks it every
// interval and sends the results to out. Only the run loop calls it.
type scheduler struct {
	ctx    context.Context
	checks *check.Registry
	out    chan<- checked
	log    *slog.Logger

	jobs map[int64]*job
	wg   sync.WaitGroup
}

type job struct {
	monitor agentapi.Monitor
	cancel  context.CancelFunc
}

func newScheduler(ctx context.Context, checks *check.Registry, out chan<- checked, log *slog.Logger) *scheduler {
	return &scheduler{ctx: ctx, checks: checks, out: out, log: log, jobs: map[int64]*job{}}
}

// apply makes the jobs match monitors: a new monitor is checked at once, a
// changed one starts over with its new settings (a check it was running is
// dropped), a removed one stops.
func (s *scheduler) apply(monitors []agentapi.Monitor) {
	keep := make(map[int64]bool, len(monitors))
	for _, m := range monitors {
		keep[m.ID] = true
		if j, ok := s.jobs[m.ID]; ok {
			if same(j.monitor, m) {
				continue
			}
			j.cancel()
		}
		ctx, cancel := context.WithCancel(s.ctx)
		s.jobs[m.ID] = &job{monitor: m, cancel: cancel}
		s.wg.Go(func() { s.run(ctx, m) })
	}
	for id, j := range s.jobs {
		if !keep[id] {
			j.cancel()
			delete(s.jobs, id)
		}
	}
}

// stop stops every job and waits for them. The caller keeps reading out
// meanwhile, since a job may be handing over a result.
func (s *scheduler) stop() {
	for _, j := range s.jobs {
		j.cancel()
	}
	s.wg.Wait()
}

func same(a, b agentapi.Monitor) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Type == b.Type && bytes.Equal(a.Config, b.Config) &&
		a.IntervalSeconds == b.IntervalSeconds && a.TimeoutSeconds == b.TimeoutSeconds && a.Retries == b.Retries
}

// run checks m at once and then every interval, counted from the start of
// each check, until ctx ends. A check cut off by ctx says nothing about the
// target and is dropped.
func (s *scheduler) run(ctx context.Context, m agentapi.Monitor) {
	log := s.log.With("monitor_id", m.ID, "type", m.Type)
	interval := max(time.Duration(m.IntervalSeconds)*time.Second, time.Second)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		start := time.Now()
		res, ok := s.check(ctx, m, log)
		if ctx.Err() != nil {
			return
		}
		if ok {
			s.out <- checked{monitor: m, result: res}
		}
		timer.Reset(time.Until(start.Add(interval)))
	}
}

// check runs one check of m. A panic outside the checker is logged and
// the check is skipped.
func (s *scheduler) check(ctx context.Context, m agentapi.Monitor, log *slog.Logger) (res agentapi.Result, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			log.ErrorContext(ctx, "check job panicked", "panic", p, "stack", string(debug.Stack()))
			ok = false
		}
	}()
	at := time.Now().UTC()
	r := runCheck(ctx, s.checks, m.Type, m.Config, time.Duration(m.TimeoutSeconds)*time.Second, log)
	log.DebugContext(ctx, "checked", "status", r.Status, "latency_ms", r.Latency.Milliseconds())
	return agentapi.Result{
		MonitorID: m.ID, CheckedAt: at, Status: string(r.Status), LatencyMs: latencyMs(r), Message: r.Message,
		Metrics: r.Metrics,
	}, true
}

// runCheck runs one check of a type this agent may not know: the master
// is newer then, and the check is down with a reason.
func runCheck(ctx context.Context, checks *check.Registry, typ string, config []byte, timeout time.Duration, log *slog.Logger) check.Result {
	if c, known := checks.Lookup(typ); known {
		return check.Run(ctx, c, config, timeout, log)
	}
	return check.Result{Status: check.Down, Message: fmt.Sprintf("this agent can't check %q monitors; update the agent", typ)}
}

// latencyMs is a check's latency for the master, nil when it measured
// none.
func latencyMs(r check.Result) *int32 {
	if r.Latency <= 0 {
		return nil
	}
	ms := int32(min(r.Latency.Milliseconds(), math.MaxInt32)) //nolint:gosec // bounded by min
	return &ms
}
