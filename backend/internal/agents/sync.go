package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The sync API: an agent long-polls GET /api/agent/v1/config for the
// monitors it runs, checks them itself, and sends the results back to
// POST /api/agent/v1/results in numbered batches. Every call goes out from
// the agent, over HTTPS, so the master never connects to it.

const (
	// ConfigChangedChannel is the NOTIFY channel of a change to an agent's
	// monitors (internal/monitor sends it); it answers waiting long polls.
	ConfigChangedChannel = "agent_config_changed"
	// OfflineAfter is how long an agent may be silent, three missed polls,
	// before the mark_agents_offline job takes it offline.
	OfflineAfter = 3 * agentapi.PollInterval
	// maxBatchBody bounds a batch's body: 500 results with a full message
	// each, or agentapi.MaxBatchBytes of results with metrics, fit with
	// room to spare.
	maxBatchBody = 1 << 20
)

// The reasons in the monitor events these changes make.
const (
	offlineMessage = "The agent is offline."
	revokedMessage = "The agent was revoked; the monitor moved to the master."
)

// watch is a broadcast: every waiter of next is woken by the following
// fire. A waiter takes next before it reads the state, so a change between
// the read and the wait still wakes it.
type watch struct {
	mu sync.Mutex
	ch chan struct{}
}

func newWatch() *watch { return &watch{ch: make(chan struct{})} }

func (w *watch) next() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ch
}

func (w *watch) fire() {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.ch)
	w.ch = make(chan struct{})
}

// Run listens for changes to the agents' monitors and for tests queued for
// them until ctx ends, and wakes every waiting config or test poll on each
// one; a poll with nothing new goes back to waiting. A listener also wakes
// them whenever it starts listening again, since a change may have been
// missed meanwhile. One connection per channel serves every poll, so
// waiting agents hold no connections.
func (s *Service) Run(ctx context.Context) {
	configs := make(chan struct{}, 1)
	tests := make(chan struct{}, 1)
	var listening sync.WaitGroup
	listening.Go(func() { queue.Listen(ctx, s.pool, ConfigChangedChannel, configs, s.log.With("worker", "agent_config")) })
	listening.Go(func() { queue.Listen(ctx, s.pool, TestsQueuedChannel, tests, s.log.With("worker", "agent_tests")) })
	defer listening.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-configs:
			s.configs.fire()
		case <-tests:
			s.tests.fire()
		}
	}
}

// config reads an agent's config and its revision: a hash of it, so it
// changes exactly when anything the agent needs changes, and needs no
// counter to keep in step. overTLS says the config travels over TLS,
// which local alerts need.
func (s *Service) config(ctx context.Context, agentID int64, overTLS bool) (agentapi.Config, error) {
	monitors, err := s.monitors.AgentMonitors(ctx, agentID)
	if err != nil {
		return agentapi.Config{}, fmt.Errorf("read agent monitors: %w", err)
	}
	ids := make([]int64, len(monitors))
	for i, m := range monitors {
		ids[i] = m.ID
	}
	cfg := agentapi.Config{Monitors: monitors, Maintenance: []agentapi.MaintenanceWindow{}}
	if s.windows != nil {
		if cfg.Maintenance, err = s.windows.AgentWindows(ctx, ids); err != nil {
			return agentapi.Config{}, fmt.Errorf("read maintenance windows: %w", err)
		}
	}
	if cfg.LocalAlerts, cfg.LocalAlertsWithheld, err = s.localAlerts(ctx, agentID, ids, overTLS); err != nil {
		return agentapi.Config{}, fmt.Errorf("read local alerts: %w", err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return agentapi.Config{}, err
	}
	sum := sha256.Sum256(raw)
	cfg.Revision = hex.EncodeToString(sum[:16])
	return cfg, nil
}

// serveConfig answers an agent's monitors with their revision as the ETag.
// With If-None-Match set to the current revision it answers 304; with
// ?wait= (a Go duration such as 60s, at most agentapi.PollInterval) it
// first waits for the revision to change, and answers 304 only when the
// wait runs out.
func (s *Service) serveConfig(w http.ResponseWriter, r *http.Request, a agentapi.Agent) {
	wait, ok := parseWait(r.URL.Query().Get("wait"))
	if !ok {
		writeError(w, http.StatusBadRequest, apiError{
			Error:  "Use wait=<duration>, such as wait=60s, of at most " + agentapi.PollInterval.String() + ".",
			Fields: map[string]string{"wait": "Use a duration such as 60s."},
		})
		return
	}
	known := etagRevision(r.Header.Get("If-None-Match"))
	ctx := r.Context()
	overTLS := secure(r)
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		changed := s.configs.next()
		cfg, err := s.config(ctx, a.ID, overTLS)
		if errors.Is(err, errNotFound) {
			writeUnauthorized(w, "This agent credential is unknown or revoked.")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		w.Header().Set("ETag", `"`+cfg.Revision+`"`)
		if cfg.Revision != known {
			writeJSON(w, http.StatusOK, cfg)
			return
		}
		if wait == 0 {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		select {
		case <-changed:
		case <-timeout.C:
			w.WriteHeader(http.StatusNotModified)
			return
		case <-ctx.Done():
			return // the agent went away, or the server is shutting down
		}
	}
}

// parseWait reads ?wait=: empty is no wait, more than
// agentapi.PollInterval is agentapi.PollInterval.
func parseWait(raw string) (time.Duration, bool) {
	if raw == "" {
		return 0, true
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, false
	}
	return min(d, agentapi.PollInterval), true
}

// etagRevision reads the revision out of an If-None-Match header: one
// entity tag, quoted, maybe weak.
func etagRevision(header string) string {
	tag := strings.TrimPrefix(strings.TrimSpace(header), "W/")
	return strings.Trim(tag, `"`)
}

// serveResults stores a batch of an agent's results and answers the
// highest batch number stored, agentapi.Ack; the agent can drop every
// batch up to it. Sending a stored batch again stores nothing and answers
// the same. A result that names a monitor that doesn't run on this agent
// is skipped.
func (s *Service) serveResults(w http.ResponseWriter, r *http.Request, a agentapi.Agent) {
	var in agentapi.Batch
	if !readJSONUpTo(w, r, &in, maxBatchBody) {
		return
	}
	now := s.now()
	results, fields := checkBatch(in, now)
	if fields != nil {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	acked, recorded, err := s.storeBatch(r.Context(), a.ID, in.Seq, results, now)
	if errors.Is(err, errNotFound) {
		writeUnauthorized(w, "This agent credential is unknown or revoked.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if recorded >= 0 {
		s.log.DebugContext(r.Context(), "agent results stored", "agent_id", a.ID, "seq", in.Seq,
			"results", len(results), "recorded", recorded)
	}
	writeJSON(w, http.StatusOK, agentapi.Ack{AckedSeq: acked})
}

// checkBatch validates a batch and turns its results into the monitor
// package's. A checked_at in the future (the agent's clock is ahead) is
// taken as now, so the result still counts.
func checkBatch(in agentapi.Batch, now time.Time) ([]monitor.AgentResult, map[string]string) {
	fields := map[string]string{}
	if in.Seq < 1 {
		fields["seq"] = "Number the batches from 1 up."
	}
	if len(in.Results) > agentapi.MaxBatch {
		fields["results"] = "Send at most " + strconv.Itoa(agentapi.MaxBatch) + " results per batch."
		return nil, fields
	}
	out := make([]monitor.AgentResult, len(in.Results))
	for i, r := range in.Results {
		at := "results." + strconv.Itoa(i) + "."
		if r.MonitorID <= 0 {
			fields[at+"monitor_id"] = "Send the monitor's id."
		}
		if r.CheckedAt.IsZero() {
			fields[at+"checked_at"] = "Send when the check ran."
		}
		status := check.Status(r.Status)
		if status != check.Up && status != check.Down {
			fields[at+"status"] = "Use up or down."
		}
		if r.LatencyMs != nil && *r.LatencyMs < 0 {
			fields[at+"latency_ms"] = "Use 0 or more milliseconds."
		}
		checked := r.CheckedAt
		if checked.After(now) {
			checked = now
		}
		out[i] = monitor.AgentResult{
			MonitorID: r.MonitorID, CheckedAt: checked, Status: status, LatencyMs: r.LatencyMs,
			Message: check.Message(r.Message), NotifiedLocally: r.NotifiedLocally, Metrics: r.Metrics,
		}
	}
	if len(fields) > 0 {
		return nil, fields
	}
	return out, nil
}

// storeBatch stores a batch in one transaction, unless it was stored
// before. It returns the highest batch number stored and how many results
// were recorded, or -1 for a resend.
func (s *Service) storeBatch(ctx context.Context, agentID, seq int64, results []monitor.AgentResult, now time.Time) (acked int64, recorded int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Locking the agent makes a second copy of the batch wait for the
		// first, and then find it stored.
		lock, err := q.LockAgentResults(ctx, agentID)
		if err != nil {
			return notFound(err)
		}
		if seq <= lock.AckedSeq {
			acked, recorded = lock.AckedSeq, -1
			return nil
		}
		var localChannels []int64
		if lock.AllowLocalAlerts {
			localChannels = lock.LocalAlertChannelIds
		}
		if recorded, err = s.monitors.RecordAgentResults(ctx, q, agentID, localChannels, results, now); err != nil {
			return fmt.Errorf("record results: %w", err)
		}
		acked = seq
		return q.SetAgentAckedSeq(ctx, store.SetAgentAckedSeqParams{ID: agentID, AckedSeq: seq})
	})
	return acked, recorded, err
}

// stateNotice is the payload of NOTIFY agent_state.
type stateNotice struct {
	AgentID int64     `json:"agent_id"`
	Name    string    `json:"name"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	At      time.Time `json:"at"`
}

// spell is an offline spell of an agent: since when, and what the check
// of its host saw (the host_probe column).
type spell struct {
	since     *time.Time
	hostProbe string
}

// changed records that an agent's status went from one to another, in q's
// transaction: an event in the agent's history, NOTIFY agent_state, and
// an alert when it went offline or came back from offline. The alert goes
// to the channels of the agent's monitors, like a maintenance window's. An
// agent that comes online counts toward its monitors' rules again, so
// their statuses are derived again. A status that stayed the same changes
// nothing.
//
// off is the offline spell that begins (to offline) or ends (back from
// offline). An agent whose host is being checked gets its offline alert
// once the answer is in (resolveHostProbe), so it holds it back here; one
// that comes back before the answer gets the plain offline alert first,
// so the two alerts still pair up. The alert that it is back says how long
// it was offline and what the check of its host saw.
func (s *Service) changed(ctx context.Context, q *store.Queries, a agentapi.Agent, from, to string, at time.Time, off spell) error {
	if from == to {
		return nil
	}
	if to == StatusOnline {
		if err := monitor.AgentOnline(ctx, q, a.ID, at); err != nil {
			return fmt.Errorf("derive monitor statuses: %w", err)
		}
	}
	err := q.InsertAgentEvent(ctx, store.InsertAgentEventParams{AgentID: a.ID, Kind: to, At: at})
	if err != nil {
		return err
	}
	payload, err := json.Marshal(stateNotice{AgentID: a.ID, Name: a.Name, From: from, To: to, At: at})
	if err != nil {
		return err
	}
	if err := q.NotifyAgentState(ctx, string(payload)); err != nil {
		return err
	}
	agent := &notify.Agent{ID: a.ID, Name: a.Name}
	var events []notify.Event
	switch {
	case to == StatusOffline && off.hostProbe == probePending:
		return nil // resolveHostProbe sends it
	case to == StatusOffline:
		events = append(events, notify.Event{Kind: notify.AgentOffline, At: at, Agent: agent})
	case from == StatusOffline && to == StatusOnline:
		back := notify.Event{Kind: notify.AgentOnline, At: at, Agent: agent}
		if off.since != nil {
			back.OfflineSeconds = int64(at.Sub(*off.since).Round(time.Second) / time.Second)
			if off.hostProbe == probePending {
				events = append(events, notify.Event{Kind: notify.AgentOffline, At: *off.since, Agent: agent})
			}
		}
		switch off.hostProbe {
		case probeReachable:
			back.Host = notify.HostReachable
		case probeUnreachable:
			back.Host = notify.HostUnreachable
		}
		events = append(events, back)
	default:
		return nil // enrolling is no news
	}
	return s.queueAgentEvents(ctx, q, a.ID, events...)
}

// queueAgentEvents queues alerts about an agent, in q's transaction, to
// the channels of its monitors.
func (s *Service) queueAgentEvents(ctx context.Context, q *store.Queries, agentID int64, events ...notify.Event) error {
	ids, err := monitor.AgentMonitorIDs(ctx, q, agentID)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if err := notification.QueueChannelsEvent(ctx, q, ids, ev); err != nil {
			return err
		}
	}
	return nil
}

// MarkOffline takes every online agent that missed three polls offline,
// each in its own transaction: its monitors become pending rather than
// down, browsers get agent_state, and the alert is queued, or held back
// until the check of its host answers (ProbeHosts). The next call of the
// agent brings it back online. The mark_agents_offline
// housekeeping job runs it.
func (s *Service) MarkOffline(ctx context.Context) error {
	now := s.now()
	cutoff := now.Add(-OfflineAfter)
	ids, err := s.q.ListStaleAgents(ctx, cutoff)
	if err != nil {
		return fmt.Errorf("list silent agents: %w", err)
	}
	var errs []error
	for _, id := range ids {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			row, err := q.MarkAgentOffline(ctx, store.MarkAgentOfflineParams{ID: id, Cutoff: cutoff, Now: now})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // it called meanwhile
			}
			if err != nil {
				return err
			}
			if _, err := monitor.AgentOffline(ctx, q, id, now, offlineMessage); err != nil {
				return fmt.Errorf("set monitors pending: %w", err)
			}
			s.log.InfoContext(ctx, "agent offline", "agent_id", row.ID, "name", row.Name)
			off := spell{since: &now, hostProbe: row.HostProbe}
			return s.changed(ctx, q, agentapi.Agent{ID: row.ID, Name: row.Name}, StatusOnline, StatusOffline, now, off)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("agent %d: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// Summary is an agent as every signed-in user may see it: enough to name
// the places monitors run from.
type Summary struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	// HostMonitorID and HostStatus are the monitor that checks the agent's
	// host from outside and its status, or nil when it has none.
	HostMonitorID *int64  `json:"host_monitor_id"`
	HostStatus    *string `json:"host_status"`
}

// UserRoutes returns the agent routes for every signed-in user: GET
// /api/agents, the agents by name without anything only admins may see,
// GET /api/agents/{id}/containers, the Docker containers an agent
// reported, and GET /api/agents/{id}/events, its history.
func (s *Service) UserRoutes(a *auth.Auth) map[string]http.Handler {
	member := func(h http.HandlerFunc) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/agents": member(func(w http.ResponseWriter, r *http.Request) {
			rows, err := s.q.ListAgentSummaries(r.Context())
			if err != nil {
				s.internalError(w, r, fmt.Errorf("list agents: %w", err))
				return
			}
			agents := make([]Summary, len(rows))
			for i, row := range rows {
				agents[i] = Summary(row)
			}
			writeJSON(w, http.StatusOK, map[string][]Summary{"agents": agents})
		}),
		"GET /api/agents/{id}/containers": member(s.serveAgentContainers),
		"GET /api/agents/{id}/events":     member(s.serveAgentEvents),
	}
}
