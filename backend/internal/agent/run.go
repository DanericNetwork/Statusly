package agent

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
)

// Backoff while the master is unreachable: from minBackoff, doubling up
// to maxBackoff, half of each wait random so agents that lost the master
// together don't come back in step.
const (
	minBackoff = time.Second
	maxBackoff = time.Minute
)

// Options is what Run needs.
type Options struct {
	StateDir string
	Version  string
	// Checks holds the monitor types the agent can check.
	Checks *check.Registry
	// Limits bound the results kept while the master is unreachable.
	Limits buffer.Limits
	Logger *slog.Logger
	// HTTPClient calls the master; nil means a default one.
	HTTPClient *http.Client
	// PollWait is how long a config poll waits for a change; zero means
	// agentapi.PollInterval. Tests shorten it.
	PollWait time.Duration
	// Containers lists the Docker containers on this host, which the
	// agent reports to the master with its polls, for the monitor editor
	// to offer. Nil reports nothing.
	Containers func(ctx context.Context) ([]string, error)
}

// Run runs the agent until ctx ends: it checks the monitors the master
// gives it and sends their results back, and keeps checking while the
// master is unreachable. It starts from the config it kept, so a restart
// without the master goes on checking. It returns an error when it can't
// start, or when the master refuses its credential.
func Run(ctx context.Context, opts Options) error {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	cred, err := loadCredential(opts.StateDir)
	if err != nil {
		return err
	}
	buf, err := buffer.Open(filepath.Join(opts.StateDir, bufferFile), opts.Limits, log)
	if err != nil {
		return err
	}
	defer func() {
		if err := buf.Close(); err != nil {
			log.Error("closing the buffer failed", "error", err)
		}
	}()
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = newHTTPClient()
	}
	r := &runner{
		dir:        opts.StateDir,
		cred:       cred,
		buf:        buf,
		checks:     opts.Checks,
		containers: opts.Containers,
		log:        log.With("agent_id", cred.AgentID),
		client:     &client{http: httpClient, master: cred.Master, bearer: cred.Credential, userAgent: agentapi.UserAgent(opts.Version)},
		pollWait:   opts.PollWait,
		states:     map[int64]state.Location{},
		monitors:   map[int64]agentapi.Monitor{},
		wake:       make(chan struct{}, 1),
	}
	if r.pollWait <= 0 {
		r.pollWait = agentapi.PollInterval
	}
	r.log.Info("agent starting", "name", cred.AgentName, "master", cred.Master, "version", opts.Version)
	return r.run(ctx)
}

// runner is one Run.
type runner struct {
	dir        string
	cred       credential
	buf        *buffer.Buffer
	checks     *check.Registry
	containers func(ctx context.Context) ([]string, error)
	log        *slog.Logger
	client     *client
	pollWait   time.Duration

	// states and monitors belong to the run loop: each monitor's state in
	// the shared state machine, and its settings.
	states   map[int64]state.Location
	monitors map[int64]agentapi.Monitor

	// wake tells the sender there are results.
	wake chan struct{}
}

// run is the run loop: it owns the scheduler and the states, records every
// result, and writes the heartbeat. The poller and the sender run beside
// it.
func (r *runner) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan checked, 64)
	sched := newScheduler(ctx, r.checks, results, r.log)
	revision := ""
	cfg, ok, err := r.buf.Config(r.cred.AgentID)
	if err != nil {
		r.log.Error("reading the kept config failed", "error", err)
	}
	if ok {
		revision = cfg.Revision
		r.apply(sched, cfg)
		r.log.Info("checking from the kept config until the master answers", "monitors", len(cfg.Monitors))
	}
	if stats, err := r.buf.Stats(); err == nil && stats.Results > 0 {
		r.log.Info("results are waiting to be sent", "results", stats.Results)
	}

	configs := make(chan agentapi.Config)
	fatal := make(chan error, 2)
	var background sync.WaitGroup
	background.Go(func() { r.poll(ctx, revision, configs, fatal) })
	background.Go(func() { r.send(ctx, fatal) })

	r.heartbeat()
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	var runErr error
loop:
	for {
		select {
		case c := <-results:
			r.record(c)
		case cfg := <-configs:
			r.apply(sched, cfg)
		case <-beat.C:
			r.heartbeat()
		case runErr = <-fatal:
			break loop
		case <-ctx.Done():
			break loop
		}
	}

	// Stop the checks, keeping what they hand over, then wait for the
	// poller and the sender. Every result recorded stays in the buffer
	// for the next run. Only the jobs send on results, so it can be closed
	// once they stopped.
	cancel()
	go func() { sched.stop(); close(results) }()
	for c := range results {
		r.record(c)
	}
	background.Wait()
	r.log.Info("agent stopped")
	return runErr
}

// apply starts checking cfg's monitors, and forgets the state of the ones
// that left.
func (r *runner) apply(sched *scheduler, cfg agentapi.Config) {
	monitors := make(map[int64]agentapi.Monitor, len(cfg.Monitors))
	for _, m := range cfg.Monitors {
		monitors[m.ID] = m
	}
	for id := range r.states {
		if _, ok := monitors[id]; !ok {
			delete(r.states, id)
		}
	}
	r.monitors = monitors
	sched.apply(cfg.Monitors)
}

// record runs a result through the state machine, logs a change of state,
// and buffers the result for the sender.
func (r *runner) record(c checked) {
	m := c.monitor
	if current, ok := r.monitors[m.ID]; ok {
		m = current // the result may come from just before the monitor changed
		loc, seen := r.states[m.ID]
		if !seen {
			loc = state.Location{State: state.Pending}
		}
		next, changed := state.Next(loc, int(m.Retries), check.Status(c.result.Status))
		r.states[m.ID] = next
		if changed {
			r.log.Info("monitor state changed", "monitor_id", m.ID, "name", m.Name,
				"from", loc.State, "to", next.State, "message", c.result.Message)
		}
	}
	if err := r.buf.Add(c.result); err != nil {
		r.log.Error("buffering a result failed; it is lost", "monitor_id", m.ID, "error", err)
		return
	}
	signal(r.wake)
}

func (r *runner) heartbeat() {
	if err := writeHeartbeat(r.dir, time.Now()); err != nil {
		r.log.Error("writing the heartbeat failed", "error", err)
	}
}

// poll long-polls the master for the agent's monitors and hands every new
// config to the run loop, after keeping it in the buffer. Before each
// poll it reports the host's containers when they changed.
func (r *runner) poll(ctx context.Context, revision string, configs chan<- agentapi.Config, fatal chan<- error) {
	var bo backoff
	reach := reachability{log: r.log.With("call", "config")}
	var reported *agentapi.Containers
	for ctx.Err() == nil {
		reported = r.reportContainers(ctx, reported)
		cfg, changed, err := r.client.config(ctx, revision, r.pollWait)
		if errors.Is(err, errUnauthorized) {
			fatal <- err
			return
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			reach.failed(err)
			sleep(ctx, bo.next())
			continue
		}
		reach.ok()
		bo = backoff{}
		if !changed {
			continue
		}
		if err := r.buf.SaveConfig(r.cred.AgentID, cfg); err != nil {
			r.log.Error("keeping the config failed", "error", err)
		}
		revision = cfg.Revision
		r.log.Info("config received", "revision", cfg.Revision, "monitors", len(cfg.Monitors))
		select {
		case configs <- cfg:
		case <-ctx.Done():
			return
		}
	}
}

// reportContainers lists the host's Docker containers and reports them
// unless the master already has the same list (last). It returns the list
// the master has now. A failed report waits for the next poll; the config
// call right after it deals with an unreachable master or a revoked
// credential.
func (r *runner) reportContainers(ctx context.Context, last *agentapi.Containers) *agentapi.Containers {
	if r.containers == nil {
		return last
	}
	report := agentapi.Containers{Names: []string{}}
	names, err := r.containers(ctx)
	if err != nil {
		report.Error = err.Error()
	}
	for _, n := range names {
		if len(report.Names) < agentapi.MaxContainers && len(n) <= agentapi.MaxContainerName {
			report.Names = append(report.Names, n)
		}
	}
	if last != nil && last.Error == report.Error && slices.Equal(last.Names, report.Names) {
		return last
	}
	if err := r.client.reportContainers(ctx, report); err != nil {
		r.log.Debug("reporting the containers failed", "error", err)
		return last
	}
	if report.Error != "" && (last == nil || last.Error != report.Error) {
		r.log.Info("can't list the Docker containers; docker monitors on this agent will be down", "error", report.Error)
	}
	return &report
}

// send sends the buffered results in batches, oldest first, each until
// the master acks it. With nothing to send it waits for a result.
func (r *runner) send(ctx context.Context, fatal chan<- error) {
	var bo backoff
	reach := reachability{log: r.log.With("call", "results")}
	for ctx.Err() == nil {
		batch, err := r.buf.Batch(agentapi.MaxBatch)
		if err != nil {
			r.log.Error("reading the buffer failed", "error", err)
			sleep(ctx, bo.next())
			continue
		}
		if len(batch.Results) == 0 {
			select {
			case <-ctx.Done():
			case <-r.wake:
			}
			continue
		}
		acked, err := r.client.send(ctx, batch)
		var refused *statusError
		switch {
		case errors.Is(err, errUnauthorized):
			fatal <- err
			return
		case errors.As(err, &refused) && refused.permanent():
			// Sending it again would be refused again, and hold up every
			// result after it.
			r.log.Error("the master refused a batch of results; dropped it", "seq", batch.Seq,
				"results", len(batch.Results), "error", err)
			acked = batch.Seq
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			reach.failed(err)
			sleep(ctx, bo.next())
			continue
		}
		reach.ok()
		bo = backoff{}
		if err := r.buf.Ack(batch.Seq, acked); err != nil {
			r.log.Error("recording the master's answer failed", "seq", batch.Seq, "error", err)
			continue
		}
		if acked > batch.Seq {
			r.log.Warn("the master had newer batches from this agent; sending the batch again under a new number",
				"seq", batch.Seq, "acked_seq", acked)
			continue
		}
		r.log.Debug("results sent", "seq", batch.Seq, "results", len(batch.Results))
	}
}

// reachability logs when the master stops answering a loop's calls and
// when it answers again, rather than every failed try.
type reachability struct {
	log  *slog.Logger
	down bool
}

func (r *reachability) failed(err error) {
	if !r.down {
		r.log.Warn("the master is unreachable; checks go on and results are kept until it answers", "error", err)
	} else {
		r.log.Debug("the master is still unreachable", "error", err)
	}
	r.down = true
}

func (r *reachability) ok() {
	if r.down {
		r.log.Info("the master answers again")
	}
	r.down = false
}

// backoff is the wait before the next try at the master.
type backoff struct{ tries int }

func (b *backoff) next() time.Duration {
	d := maxBackoff
	if b.tries < 16 {
		d = min(minBackoff<<b.tries, maxBackoff)
	}
	b.tries++
	return d/2 + rand.N(d/2+1) //nolint:gosec // jitter needs no secure randomness
}

// sleep waits d, or less when ctx ends.
func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// signal sets a wake-up channel of capacity 1 without blocking.
func signal(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
