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
	"sync/atomic"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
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
	// Notifiers holds the channel types the agent sends local alerts
	// through, other than email and webpush, which it sets up from its
	// config.
	Notifiers *notify.Registry
	// MasterGrace is how long the master may be unreachable before the
	// agent alerts itself; zero means DefaultMasterGrace. It must be
	// longer than a config poll waits.
	MasterGrace time.Duration
	// MasterEnv is STATUSLY_MASTER_URL, only to warn when it names another
	// master than the state directory, which wins.
	MasterEnv string
	// HTTPClient calls the master; nil means a default one.
	HTTPClient *http.Client
	// PollWait is how long a config poll waits for a change; zero means
	// agentapi.PollInterval. Tests shorten it.
	PollWait time.Duration
	// Containers lists the Docker containers on this host, which the
	// agent reports to the master with its polls, for the monitor editor
	// to offer. Nil reports nothing.
	Containers func(ctx context.Context) ([]string, error)
	// HostHostname is the name of the host the agent runs on, when it runs
	// in a container that sees the host's /; the built-in agent enrolls
	// with it. Empty means the container's own.
	HostHostname string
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
	notifiers := opts.Notifiers
	if notifiers == nil {
		notifiers = notify.NewRegistry()
	}
	r := &runner{
		dir:        opts.StateDir,
		cred:       cred,
		key:        localAlertsKey(cred),
		buf:        buf,
		checks:     opts.Checks,
		containers: opts.Containers,
		notifiers:  notifiers,
		version:    opts.Version,
		log:        log.With("agent_id", cred.AgentID),
		client:     &client{http: httpClient, master: cred.Master, bearer: cred.Credential, userAgent: agentapi.UserAgent(opts.Version)},
		pollWait:   opts.PollWait,
		grace:      opts.MasterGrace,
		states:     map[int64]state.Location{},
		downSince:  map[int64]time.Time{},
		monitors:   map[int64]agentapi.Monitor{},
		wake:       make(chan struct{}, 1),
		followed:   make(chan struct{}, 1),
		masterEnv:  opts.MasterEnv,
	}
	if id, ok := cred.identity(); ok {
		r.ident = &id
	}
	if r.pollWait <= 0 {
		r.pollWait = agentapi.PollInterval
	}
	if r.grace <= 0 {
		r.grace = DefaultMasterGrace
	}
	// Counting from the start, an agent that starts while the master is
	// down alerts after the grace period too.
	r.contact.Store(time.Now().UnixNano())
	r.log.Info("agent starting", "name", cred.AgentName, "master", cred.Master, "version", opts.Version)
	if cred.FollowedFrom != "" {
		r.log.Info("this agent followed the master to its new address", "from", cred.FollowedFrom, "at", cred.FollowedAt)
	}
	warnMasterEnv(r.log, opts.MasterEnv, cred.Master)
	return r.run(ctx)
}

// runner is one Run.
type runner struct {
	dir string
	// key seals the local alerts kept in the buffer.
	key        []byte
	cred       credential
	buf        *buffer.Buffer
	checks     *check.Registry
	containers func(ctx context.Context) ([]string, error)
	notifiers  *notify.Registry
	version    string
	log        *slog.Logger
	client     *client
	pollWait   time.Duration
	grace      time.Duration

	// contact is when a call to the master last succeeded, in Unix
	// nanoseconds. The poller and the sender set it.
	contact atomic.Int64

	// The rest belongs to the run loop. states and monitors are each
	// monitor's state in the shared state machine and its settings;
	// downSince is when a monitor went down, for the downtime in its up
	// alert.
	states    map[int64]state.Location
	downSince map[int64]time.Time
	monitors  map[int64]agentapi.Monitor
	// local is the config's local alerts (nil when off), windows its
	// maintenance windows.
	local   *localConfig
	windows []window
	// unreachable says the master hasn't answered for the grace period,
	// since unreachableSince: the agent sends its alerts itself.
	unreachable      bool
	unreachableSince time.Time
	// pending are the alerts of changes the master may not have yet:
	// should the master turn out unreachable, the agent sends those of
	// them still in the buffer itself.
	pending []pendingAlert
	outbox  *outbox

	// wake tells the sender there are results.
	wake chan struct{}
	// followed tells the sender the agent followed the master to a new
	// address, so it sends the buffer there at once.
	followed chan struct{}

	// masterEnv is STATUSLY_MASTER_URL (see MasterURLEnv).
	masterEnv string
	// The poller owns these: the instance identity kept (nil before the
	// agent has it), when to ask the master for it again, and whether it
	// warned that it can't follow a move without it.
	ident            *agentapi.Identity
	identityAt       time.Time
	warnedNoIdentity bool
}

// pendingAlert is the alert of a buffered result.
type pendingAlert struct {
	id uint64
	ev notify.Event
}

// run is the run loop: it owns the scheduler and the states, records every
// result, and writes the heartbeat. The poller and the sender run beside
// it.
func (r *runner) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan checked, 64)
	sched := newScheduler(ctx, r.checks, results, r.log)
	r.outbox = newOutbox(ctx, r.log.With("area", "local_alerts"))
	revision := ""
	cfg, ok, err := r.buf.Config(r.cred.AgentID, r.key)
	if err != nil {
		r.log.Error("reading the kept config failed", "error", err)
	}
	if ok {
		revision = cfg.Revision
		r.apply(sched, cfg)
		r.log.Info("checking from the kept config until the master answers", "monitors", len(cfg.Monitors),
			"local_alerts", r.local != nil)
	}
	if stats, err := r.buf.Stats(); err == nil && stats.Results > 0 {
		r.log.Info("results are waiting to be sent", "results", stats.Results)
	}

	configs := make(chan agentapi.Config)
	fatal := make(chan error, 2)
	var background sync.WaitGroup
	background.Go(func() { r.poll(ctx, revision, configs, fatal) })
	background.Go(func() { r.send(ctx, fatal) })
	background.Go(func() { r.test(ctx) })

	r.heartbeat()
	beat := time.NewTicker(heartbeatEvery)
	defer beat.Stop()
	watch := time.NewTicker(min(max(r.grace/8, 10*time.Millisecond), 5*time.Second))
	defer watch.Stop()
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
		case now := <-watch.C:
			r.watchMaster(now)
		case runErr = <-fatal:
			break loop
		case <-ctx.Done():
			break loop
		}
	}

	// Stop the checks, keeping what they hand over, then wait for the
	// poller, the sender and the local alerts under way. Every result
	// recorded stays in the buffer for the next run. Only the jobs send on
	// results, so it can be closed once they stopped.
	cancel()
	go func() { sched.stop(); close(results) }()
	for c := range results {
		r.record(c)
	}
	background.Wait()
	r.outbox.wait()
	r.log.Info("agent stopped")
	return runErr
}

// apply starts checking cfg's monitors, forgets the state of the ones
// that left, and takes its maintenance windows and local alerts.
func (r *runner) apply(sched *scheduler, cfg agentapi.Config) {
	monitors := make(map[int64]agentapi.Monitor, len(cfg.Monitors))
	for _, m := range cfg.Monitors {
		monitors[m.ID] = m
	}
	for id := range r.states {
		if _, ok := monitors[id]; !ok {
			delete(r.states, id)
			delete(r.downSince, id)
		}
	}
	r.monitors = monitors
	r.windows = parseWindows(cfg.Maintenance, r.log)
	r.local = buildLocal(cfg.LocalAlerts, r.notifiers, r.version, r.log)
	if r.local == nil {
		r.pending = nil
	}
	if cfg.LocalAlertsWithheld != "" {
		r.log.Warn("the master withheld this agent's local alerts", "reason", cfg.LocalAlertsWithheld)
	}
	sched.apply(cfg.Monitors)
}

// record runs a result through the state machine, logs a change of state,
// and buffers the result for the sender. A change that alerts is sent
// from here while the master is unreachable, and kept as pending
// otherwise. A monitor in a maintenance window stays pending, so it starts
// over when the window ends, and sends nothing.
func (r *runner) record(c checked) {
	m := c.monitor
	var alert *notify.Event
	if current, ok := r.monitors[m.ID]; ok {
		m = current // the result may come from just before the monitor changed
		loc, seen := r.states[m.ID]
		if !seen {
			loc = state.Location{State: state.Pending}
		}
		next, changed := state.Next(loc, int(m.Retries), check.Status(c.result.Status))
		at := c.result.CheckedAt
		if inMaintenance(r.windows, m.ID, at) {
			next, changed = state.Location{State: state.Pending}, false
		}
		r.states[m.ID] = next
		if changed {
			r.log.Info("monitor state changed", "monitor_id", m.ID, "name", m.Name,
				"from", loc.State, "to", next.State, "message", c.result.Message)
			if ev, ok := monitorEvent(m, r.agent().Name, loc.State, next.State, at, c.result.Message, r.downSince[m.ID]); ok &&
				r.local != nil && r.local.forMonitor(m.ID) {
				alert = &ev
			}
			if next.State == state.Down {
				r.downSince[m.ID] = at
			} else {
				delete(r.downSince, m.ID)
			}
		}
	}
	if alert != nil && r.unreachable {
		c.result.NotifiedLocally = true
		r.alert(*alert)
	}
	ids, err := r.buf.Add(c.result)
	if err != nil {
		r.log.Error("buffering a result failed; it is lost", "monitor_id", m.ID, "error", err)
		return
	}
	if alert != nil && !r.unreachable {
		r.pending = append(r.pending, pendingAlert{id: ids[0], ev: *alert})
	}
	signal(r.wake)
}

// watchMaster notices the master going unreachable, and coming back. After
// the grace period without a successful call the agent sends "master
// unreachable" to its local alert channels, then the pending alerts the
// master doesn't have yet; once a call succeeds again, "master
// reachable". While the master answers, pending alerts it acked are
// forgotten.
func (r *runner) watchMaster(now time.Time) {
	last := time.Unix(0, r.contact.Load())
	switch {
	case !r.unreachable && now.Sub(last) > r.grace:
		r.unreachable, r.unreachableSince = true, now
		if r.local == nil {
			r.log.Warn("the master has been unreachable for the grace period; local alerts are off, so the master sends the alerts once it is back",
				"grace", r.grace.String())
			return
		}
		r.log.Warn("the master has been unreachable for the grace period; this agent sends the alerts of its monitors itself",
			"grace", r.grace.String())
		r.alert(notify.Event{Kind: notify.MasterUnreachable, At: now, Agent: r.agent()})
		r.sendPending()
	case r.unreachable && last.After(r.unreachableSince):
		r.unreachable = false
		if r.local == nil {
			return
		}
		r.log.Info("the master is reachable again; it sends the alerts again")
		r.alert(notify.Event{Kind: notify.MasterReachable, At: now, Agent: r.agent()})
	case !r.unreachable && len(r.pending) > 0:
		r.forgetAcked()
	}
}

// agent names this agent in its own alerts: as the master named it last.
func (r *runner) agent() *notify.Agent {
	if r.local != nil && r.local.agent.Name != "" {
		return &notify.Agent{ID: r.local.agent.ID, Name: r.local.agent.Name}
	}
	return &notify.Agent{ID: r.cred.AgentID, Name: r.cred.AgentName}
}

// alert queues ev for each local alert channel that takes it: every one
// for an event about no monitor, else those the monitor uses.
func (r *runner) alert(ev notify.Event) {
	msg := notify.Render(ev, r.local.site)
	for _, c := range r.local.channels {
		if ev.Monitor == nil || c.monitors[ev.Monitor.ID] {
			r.outbox.add(delivery{channel: c, msg: msg})
		}
	}
}

// sendPending sends the pending alerts whose results the master doesn't
// have yet, and marks those results notified_locally. The others reached
// the master, which sends their alerts.
func (r *runner) sendPending() {
	pending := r.pending
	r.pending = nil
	if len(pending) == 0 {
		return
	}
	ids := make([]uint64, len(pending))
	for i, p := range pending {
		ids[i] = p.id
	}
	marked, err := r.buf.MarkNotified(ids)
	if err != nil {
		r.log.Error("marking results notified failed; the master sends their alerts", "error", err)
		return
	}
	held := make(map[uint64]bool, len(marked))
	for _, id := range marked {
		held[id] = true
	}
	for _, p := range pending {
		if held[p.id] {
			r.alert(p.ev)
		}
	}
}

// forgetAcked drops the pending alerts whose results the master acked.
func (r *runner) forgetAcked() {
	ids := make([]uint64, len(r.pending))
	for i, p := range r.pending {
		ids[i] = p.id
	}
	stored, err := r.buf.Stored(ids)
	if err != nil {
		r.log.Error("reading the buffer failed", "error", err)
		return
	}
	keep := make(map[uint64]bool, len(stored))
	for _, id := range stored {
		keep[id] = true
	}
	r.pending = slices.DeleteFunc(r.pending, func(p pendingAlert) bool { return !keep[p.id] })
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
			if m, ok := movedTo(err); ok && r.follow(ctx, m) {
				// Ask the new master at once, and send the buffer there.
				reach = reachability{log: reach.log}
				bo = backoff{}
				signal(r.followed)
				continue
			}
			reach.failed(err)
			sleep(ctx, bo.next())
			continue
		}
		r.contact.Store(time.Now().UnixNano())
		reach.ok()
		bo = backoff{}
		r.fetchIdentity(ctx)
		if !changed {
			continue
		}
		if err := r.buf.SaveConfig(r.cred.AgentID, cfg, r.key); err != nil {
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
		batch, err := r.buf.Batch(agentapi.MaxBatch, agentapi.MaxBatchBytes)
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
			if wait(ctx, bo.next(), r.followed) {
				bo = backoff{}
			}
			continue
		}
		r.contact.Store(time.Now().UnixNano())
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
	switch {
	case r.down:
		r.log.Debug("the master is still unreachable", "error", err)
	case moving(err):
		r.log.Warn("the master is moving to a new server; checks go on and results are kept until it is back")
	case isMoved(err):
		r.log.Warn("the master moved to a new server; checks go on and results are kept until the agent follows it", "error", err)
	default:
		r.log.Warn("the master is unreachable; checks go on and results are kept until it answers", "error", err)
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

// wait waits d, or less when ctx ends or ch fires; it reports whether ch
// fired.
func wait(ctx context.Context, d time.Duration, ch <-chan struct{}) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	case <-ch:
		return true
	}
	return false
}

// signal sets a wake-up channel of capacity 1 without blocking.
func signal(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
