package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// ChangedChannel is the NOTIFY channel of every monitor write. It
	// wakes the check engine, and the maintenance windows for a new or
	// resumed monitor.
	ChangedChannel = "monitors_changed"
	// recordTimeout bounds writing one result. It runs even during
	// shutdown, so a finished check isn't lost.
	recordTimeout = 5 * time.Second
	// retryDelay is the pause after claiming fails, for example while
	// Postgres is unreachable.
	retryDelay = 5 * time.Second
)

// Worker is the check engine of one backend: it runs the checks of every
// monitor's master location. Every backend runs one; claiming with FOR
// UPDATE SKIP LOCKED keeps them from checking a monitor twice.
//
// It claims as many due locations as it has free slots (the
// check_concurrency setting, read before every claim) and moves their
// next_run_at one interval ahead in the same statement. Each check runs in
// its own goroutine under the monitor's timeout; its result is written
// with the location's new state and, when it changes, the monitor's.
type Worker struct {
	s           *Service
	concurrency func() int
	log         *slog.Logger
	// grace is queue.Grace; tests shorten it.
	grace time.Duration

	running sync.WaitGroup
	active  atomic.Int64
	// freed is poked when a check finishes, so a full worker claims again.
	freed chan struct{}
	// paused, when set and true, stops the worker claiming checks.
	paused func() bool
}

// PauseWhile stops the worker claiming checks while paused returns true,
// as during a move. Running checks finish. The worker checks again at
// least every queue.MaxIdle and on NOTIFY monitors_changed.
func (w *Worker) PauseWhile(paused func() bool) *Worker {
	w.paused = paused
	return w
}

func (w *Worker) isPaused() bool { return w.paused != nil && w.paused() }

// Worker returns the check engine. concurrency is how many checks may run
// at once; it is read before every claim, so a change applies at once.
func (s *Service) Worker(concurrency func() int) *Worker {
	return &Worker{
		s:           s,
		concurrency: concurrency,
		log:         s.log.With("worker", "checks"),
		grace:       queue.Grace,
		freed:       make(chan struct{}, 1),
	}
}

// Run checks due monitors until ctx ends. It wakes on NOTIFY
// monitors_changed and otherwise sleeps until the next check is due,
// queue.MaxIdle at most. Once ctx ends it claims nothing more, and running
// checks get the grace to finish; a check cut off after that is not
// recorded, and its monitor is checked again one interval after the claim.
func (w *Worker) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	var listening sync.WaitGroup
	listening.Go(func() { queue.Listen(ctx, w.s.pool, ChangedChannel, wake, w.log) })
	defer listening.Wait()

	checkCtx, cancelChecks := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelChecks()
	stopGrace := context.AfterFunc(ctx, func() { time.AfterFunc(w.grace, cancelChecks) })
	defer stopGrace()
	defer w.running.Wait()

	for ctx.Err() == nil {
		wait := queue.MaxIdle
		claimed, free, err := w.start(ctx, checkCtx)
		switch {
		case w.isPaused():
			// Sleeps until the pause ends: a cancel notifies the channel.
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			w.log.ErrorContext(ctx, "claiming checks failed; retrying", "error", err)
			wait = retryDelay
		case free > 0 && claimed == free:
			continue // more may be due
		case free > 0:
			wait = w.untilNextDue(ctx)
		}
		// With every slot taken, a finished check frees one.
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-wake:
		case <-w.freed:
		case <-t.C:
		}
		t.Stop()
	}
}

// drain runs every due check and waits for them to finish. Tests use it to
// step the engine with a fixed clock.
func (w *Worker) drain(ctx context.Context) error {
	defer w.running.Wait()
	for {
		claimed, free, err := w.start(ctx, ctx)
		switch {
		case err != nil:
			return err
		case free > 0 && claimed < free:
			return nil
		case free <= 0:
			select {
			case <-w.freed:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// start claims due locations for the free slots and starts their checks
// under checkCtx. It returns how many it claimed out of how many it could.
func (w *Worker) start(ctx, checkCtx context.Context) (claimed, free int, err error) {
	free = int(int64(max(w.concurrency(), 1)) - w.active.Load())
	if free <= 0 || w.isPaused() {
		return 0, free, nil
	}
	at := w.s.now()
	rows, err := w.s.q.ClaimDueChecks(ctx, store.ClaimDueChecksParams{
		Now: at, Location: LocationMaster, MaxChecks: int32(min(free, math.MaxInt32)), //nolint:gosec // bounded by min
	})
	if err != nil {
		return 0, free, fmt.Errorf("claim: %w", err)
	}
	for _, row := range rows {
		w.active.Add(1)
		w.running.Go(func() {
			defer func() {
				w.active.Add(-1)
				select {
				case w.freed <- struct{}{}:
				default:
				}
			}()
			w.check(ctx, checkCtx, row, at)
		})
	}
	return len(rows), free, nil
}

// untilNextDue is how long to sleep before the next check is due, at most
// queue.MaxIdle.
func (w *Worker) untilNextDue(ctx context.Context) time.Duration {
	at, err := w.s.q.NextDueCheck(ctx, LocationMaster)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return queue.MaxIdle
	case err != nil:
		if ctx.Err() == nil {
			w.log.WarnContext(ctx, "can't read when the next check is due", "error", err)
		}
		return queue.MaxIdle
	}
	return min(max(at.Sub(w.s.now()), 0), queue.MaxIdle)
}

// check runs one claimed check and records its result. A panic is logged
// and the worker goes on.
func (w *Worker) check(ctx, checkCtx context.Context, row store.ClaimDueChecksRow, at time.Time) {
	log := w.log.With("monitor_id", row.MonitorID, "type", row.Type)
	defer func() {
		if p := recover(); p != nil {
			log.ErrorContext(ctx, "check worker panicked", "panic", p, "stack", string(debug.Stack()))
		}
	}()

	var res check.Result
	c, known := w.s.checks.Lookup(row.Type)
	_, pushed := c.(check.Pushed)
	_, agentOnly := c.(check.AgentOnly)
	config, err := w.s.open(row.Type, row.Config)
	switch {
	case !known:
		res = check.Result{Status: check.Down, Message: fmt.Sprintf("unknown monitor type %q", row.Type)}
	case agentOnly:
		res = check.Result{Status: check.Down, Message: agentOnlyMessage}
	case err != nil:
		res = check.Result{Status: check.Down, Message: "the stored secret " + err.Error()}
	default:
		res = check.Run(checkCtx, c, config, time.Duration(row.TimeoutSeconds)*time.Second, log)
	}
	if checkCtx.Err() != nil {
		// Shutdown cut the check off: its result says nothing about the
		// target. The claim already moved the next run one interval on.
		log.WarnContext(ctx, "check stopped by shutdown; not recorded")
		return
	}

	// A missed push measured nothing, so it has no latency.
	var latency *int32
	if !pushed {
		ms := int32(min(res.Latency.Milliseconds(), math.MaxInt32)) //nolint:gosec // bounded by min
		latency = &ms
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	if err := w.record(rctx, row.MonitorID, at, res, latency, pushed); err != nil {
		log.ErrorContext(ctx, "recording a check result failed", "error", err)
		return
	}
	log.DebugContext(ctx, "checked", "status", res.Status, "latency_ms", res.Latency.Milliseconds())
}

// resultNotice is the payload of NOTIFY check_result. LatencyMs is null
// when the result measured none, such as a push without a ping.
// Maintenance marks a check that ran during maintenance, which counts
// toward no uptime. MonitorDown says whether the monitor as a whole
// counted as down at this check, which is what uptime counts.
type resultNotice struct {
	MonitorID   int64        `json:"monitor_id"`
	Location    string       `json:"location"`
	CheckedAt   time.Time    `json:"checked_at"`
	Status      check.Status `json:"status"`
	LatencyMs   *int32       `json:"latency_ms"`
	Message     string       `json:"message"`
	Maintenance bool         `json:"maintenance"`
	MonitorDown bool         `json:"monitor_down"`
}

// stateNotice is the payload of NOTIFY monitor_state.
type stateNotice struct {
	MonitorID int64     `json:"monitor_id"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	At        time.Time `json:"at"`
	Message   string    `json:"message"`
}

// record writes one result of the master location, claimed at at. A
// monitor deleted or paused while it was checked keeps nothing. Neither
// does a missed push (pushed) when a push came in since the claim: the
// push moved the next run past the one the claim set, and it stands.
func (w *Worker) record(ctx context.Context, id int64, at time.Time, res check.Result, latency *int32, pushed bool) error {
	return w.s.inTx(ctx, func(q *store.Queries) error {
		// The monitor first, then its location: the order the monitor
		// routes lock them in.
		m, err := lock(ctx, q, id)
		if errors.Is(err, errNotFound) || (err == nil && m.Paused) {
			return nil
		}
		if err != nil {
			return err
		}
		loc, err := q.GetMonitorLocationForUpdate(ctx, store.GetMonitorLocationForUpdateParams{MonitorID: id, Location: LocationMaster})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Postgres keeps microseconds, so allow for rounding.
		claimed := at.Add(time.Duration(m.IntervalSeconds) * time.Second)
		if pushed && loc.NextRunAt.After(claimed.Add(time.Millisecond)) {
			return nil
		}
		return w.s.apply(ctx, q, m, loc, outcome{at: at, status: res.Status, message: res.Message, latency: latency})
	})
}

// outcome is one check result to record.
type outcome struct {
	at      time.Time
	status  check.Status
	message string
	latency *int32
	// sent says that the agent already sent the alert of the change this
	// result makes, while it couldn't reach the master; nil queues it.
	sent *notification.SentLocally
}

// apply writes one result of a locked monitor's locked location, in q's
// transaction: the result, the location's new state and the monitor's
// status derived from its locations with its rule, with an event, NOTIFY
// monitor_state and the alerts when that changes. A monitor in maintenance
// keeps its status: the result is recorded as a maintenance check, and its
// location state is worked out again when the maintenance ends.
//
// The result also records whether the monitor as a whole counted as down
// for uptime: the rule applied to the newest result of each location up to
// this one, without the retries, as uptime always counted a failed check.
//
// A status change happens at the result's time, but never before the
// monitor's last change, so the events stay in order when an agent
// delivers results it held back.
func (s *Service) apply(ctx context.Context, q *store.Queries, m store.Monitor, loc store.MonitorLocation, r outcome) error {
	maintenance := m.Status == StatusMaintenance
	views, err := q.ListMonitorLocationViews(ctx, store.ListMonitorLocationViewsParams{MonitorID: m.ID, At: r.at})
	if err != nil {
		return err
	}
	results := make([]state.View, len(views))
	for i, v := range views {
		st := state.Pending
		switch {
		case v.Location == loc.Location:
			st = resultState(r.status)
		case v.ResultStatus != nil:
			st = resultState(check.Status(*v.ResultStatus))
		}
		results[i] = state.View{State: st, Offline: v.Offline}
	}
	monitorDown := state.Derive(state.Rule(m.Confirmation), results) == state.Down
	err = q.InsertCheckResult(ctx, store.InsertCheckResultParams{
		MonitorID: m.ID, CheckedAt: r.at, Status: string(r.status), LatencyMs: r.latency,
		Message: r.message, Source: loc.Location, Maintenance: maintenance, MonitorDown: monitorDown,
	})
	if err != nil {
		return err
	}
	next, _ := state.Next(state.Location{State: state.State(loc.Status), Failures: int(loc.Failures)}, int(m.Retries), r.status)
	if err := setLocationState(ctx, q, m.ID, loc.Location, next); err != nil {
		return err
	}
	for i := range views {
		if views[i].Location == loc.Location {
			views[i].Status = string(next.State)
		}
	}
	if err := notifyJSON(ctx, q.NotifyCheckResult, resultNotice{
		MonitorID: m.ID, Location: loc.Location, CheckedAt: r.at, Status: r.status, LatencyMs: r.latency, Message: r.message,
		Maintenance: maintenance, MonitorDown: monitorDown,
	}); err != nil {
		return err
	}
	if maintenance {
		return nil
	}
	return settleViews(ctx, q, m, views, r.at, r.message, r.sent)
}

// resultState is the location state a single result stands for.
func resultState(s check.Status) state.State {
	if s == check.Up {
		return state.Up
	}
	return state.Down
}

// setLocationState stores a location's state.
func setLocationState(ctx context.Context, q *store.Queries, id int64, location string, l state.Location) error {
	return q.SetMonitorLocationState(ctx, store.SetMonitorLocationStateParams{
		MonitorID: id, Location: location, Status: string(l.State),
		Failures: int32(min(l.Failures, math.MaxInt32)), //nolint:gosec // bounded by min
	})
}

// settle derives a locked monitor's status from its locations with its
// rule, in q's transaction, and when that differs from m's records the
// change and queues its alerts. message says why, such as the last check's
// message; sent says which alerts an agent already sent itself, or nil to
// queue them all. The change happens at at, but never before the monitor's
// last change, so the events stay in order when an agent delivers results
// it held back.
func settle(ctx context.Context, q *store.Queries, m store.Monitor, at time.Time, message string, sent *notification.SentLocally) error {
	views, err := q.ListMonitorLocationViews(ctx, store.ListMonitorLocationViewsParams{MonitorID: m.ID, At: at})
	if err != nil {
		return err
	}
	return settleViews(ctx, q, m, views, at, message, sent)
}

// settleViews is settle with the monitor's locations already read.
func settleViews(ctx context.Context, q *store.Queries, m store.Monitor, views []store.ListMonitorLocationViewsRow, at time.Time, message string, sent *notification.SentLocally) error {
	states := make([]state.View, len(views))
	for i, v := range views {
		states[i] = state.View{State: state.State(v.Status), Offline: v.Offline}
	}
	overall := string(state.Derive(state.Rule(m.Confirmation), states))
	if overall == m.Status {
		return nil
	}
	if at.Before(m.StatusSince) {
		at = m.StatusSince
	}
	if err := q.SetMonitorStatus(ctx, store.SetMonitorStatusParams{ID: m.ID, Status: overall, Now: at}); err != nil {
		return err
	}
	if err := recordChange(ctx, q, m.ID, m.Status, overall, at, message); err != nil {
		return err
	}
	return queueAlert(ctx, q, m, overall, at, message, downLocations(views), sent)
}

// downLocations names the locations that are down for a down alert, out of
// those that count, or nil when only one counts: then there is nothing to
// say about locations.
func downLocations(views []store.ListMonitorLocationViewsRow) *notify.Locations {
	l := &notify.Locations{Down: []string{}}
	for _, v := range views {
		if v.Offline {
			continue
		}
		l.Total++
		if v.Status == string(state.Down) {
			l.Down = append(l.Down, locationName(v.Location, v.AgentName))
		}
	}
	if l.Total < 2 {
		return nil
	}
	return l
}

// locationName is how alerts name a location: "master", or the agent's
// name (its id if it has none).
func locationName(location, agentName string) string {
	if location == LocationMaster || agentName == "" {
		return location
	}
	return agentName
}

// queueAlert queues the alerts for a change of a monitor's status, in q's
// transaction: down (from up, degraded or pending) with the reason and the
// locations that are down, and up again after being down (up, or degraded:
// no longer down by its rule) with how long that lasted. A first success
// (pending to up) is no news, and neither is degraded from up. The
// monitor's retries already keep a flapping target from alerting on every
// failed check. A monitor that checks an agent's host queues none: its
// answer is part of the agent's alerts.
func queueAlert(ctx context.Context, q *store.Queries, m store.Monitor, to string, at time.Time, reason string, locations *notify.Locations, sent *notification.SentLocally) error {
	if m.HostOfAgent != nil {
		return nil
	}
	ev := notify.Event{At: at, Monitor: &notify.Monitor{ID: m.ID, Name: m.Name}}
	switch {
	case to == StatusDown:
		ev.Kind, ev.Reason, ev.Locations = notify.MonitorDown, reason, locations
	case (to == StatusUp || to == StatusDegraded) && m.Status == StatusDown:
		ev.Kind = notify.MonitorUp
		ev.DowntimeSeconds = int64(at.Sub(m.StatusSince).Round(time.Second) / time.Second)
	default:
		return nil
	}
	return notification.QueueMonitorEvent(ctx, q, m.ID, ev, sent)
}

// recordChange writes a change of a monitor's status to monitor_events and
// sends NOTIFY monitor_state, in q's transaction.
func recordChange(ctx context.Context, q *store.Queries, id int64, from, to string, at time.Time, message string) error {
	err := q.InsertMonitorEvent(ctx, store.InsertMonitorEventParams{
		MonitorID: id, FromStatus: from, ToStatus: to, At: at, Message: message,
	})
	if err != nil {
		return err
	}
	return notifyJSON(ctx, q.NotifyMonitorState, stateNotice{MonitorID: id, From: from, To: to, At: at, Message: message})
}

// notifyJSON sends v as the JSON payload of a NOTIFY query.
func notifyJSON(ctx context.Context, send func(context.Context, string) error, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return send(ctx, string(payload))
}
