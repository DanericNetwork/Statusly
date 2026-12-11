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
	// PollInterval is the longest a config poll waits for a change, so an
	// agent that runs calls at least this often.
	PollInterval = time.Minute
	// OfflineAfter is how long an agent may be silent, three missed polls,
	// before the mark_agents_offline job takes it offline.
	OfflineAfter = 3 * PollInterval
	// MaxBatch is the most results one batch may carry.
	MaxBatch = 500
	// maxBatchBody bounds a batch's body: 500 results with a full message
	// each fit with room to spare.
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

// Run listens for changes to the agents' monitors until ctx ends, and wakes
// every waiting config poll on each one; a poll whose config didn't change
// goes back to waiting. The listener also wakes them whenever it starts
// listening again, since a change may have been missed meanwhile. One
// connection serves every poll, so waiting agents hold no connections.
func (s *Service) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	var listening sync.WaitGroup
	listening.Go(func() { queue.Listen(ctx, s.pool, ConfigChangedChannel, wake, s.log.With("worker", "agent_config")) })
	defer listening.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			s.configs.fire()
		}
	}
}

// agentConfig is the answer of GET /api/agent/v1/config. Revision changes
// exactly when the monitors do.
type agentConfig struct {
	Revision string                 `json:"revision"`
	Monitors []monitor.AgentMonitor `json:"monitors"`
}

// config reads an agent's monitors and their revision: a hash of them, so
// it changes exactly when anything the agent needs changes, and needs no
// counter to keep in step.
func (s *Service) config(ctx context.Context, agentID int64) (agentConfig, error) {
	monitors, err := s.monitors.AgentMonitors(ctx, agentID)
	if err != nil {
		return agentConfig{}, fmt.Errorf("read agent monitors: %w", err)
	}
	raw, err := json.Marshal(monitors)
	if err != nil {
		return agentConfig{}, err
	}
	sum := sha256.Sum256(raw)
	return agentConfig{Revision: hex.EncodeToString(sum[:16]), Monitors: monitors}, nil
}

// serveConfig answers an agent's monitors with their revision as the ETag.
// With If-None-Match set to the current revision it answers 304; with
// ?wait= (a Go duration such as 60s, at most PollInterval) it first waits
// for the revision to change, and answers 304 only when the wait runs out.
func (s *Service) serveConfig(w http.ResponseWriter, r *http.Request, a Enrolled) {
	wait, ok := parseWait(r.URL.Query().Get("wait"))
	if !ok {
		writeError(w, http.StatusBadRequest, apiError{
			Error:  "Use wait=<duration>, such as wait=60s, of at most " + PollInterval.String() + ".",
			Fields: map[string]string{"wait": "Use a duration such as 60s."},
		})
		return
	}
	known := etagRevision(r.Header.Get("If-None-Match"))
	ctx := r.Context()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		changed := s.configs.next()
		cfg, err := s.config(ctx, a.ID)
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

// parseWait reads ?wait=: empty is no wait, more than PollInterval is
// PollInterval.
func parseWait(raw string) (time.Duration, bool) {
	if raw == "" {
		return 0, true
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, false
	}
	return min(d, PollInterval), true
}

// etagRevision reads the revision out of an If-None-Match header: one
// entity tag, quoted, maybe weak.
func etagRevision(header string) string {
	tag := strings.TrimPrefix(strings.TrimSpace(header), "W/")
	return strings.Trim(tag, `"`)
}

// batch is the body of POST /api/agent/v1/results.
type batch struct {
	// Seq numbers the agent's batches, from 1 up. A batch is stored once:
	// one whose seq is not above the newest stored one is a resend.
	Seq     int64         `json:"seq"`
	Results []batchResult `json:"results"`
}

// batchResult is one check an agent ran. NotifiedLocally says the agent
// already sent the alert of the change this result makes, because it
// couldn't reach the master at the time.
type batchResult struct {
	MonitorID       int64     `json:"monitor_id"`
	CheckedAt       time.Time `json:"checked_at"`
	Status          string    `json:"status"`
	LatencyMs       *int32    `json:"latency_ms"`
	Message         string    `json:"message"`
	NotifiedLocally bool      `json:"notified_locally"`
}

// serveResults stores a batch of an agent's results and answers the
// highest batch number stored, {"acked_seq"}; the agent can drop every
// batch up to it. Sending a stored batch again stores nothing and answers
// the same. A result that names a monitor that doesn't run on this agent
// is skipped.
func (s *Service) serveResults(w http.ResponseWriter, r *http.Request, a Enrolled) {
	var in batch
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
	writeJSON(w, http.StatusOK, map[string]int64{"acked_seq": acked})
}

// checkBatch validates a batch and turns its results into the monitor
// package's. A checked_at in the future (the agent's clock is ahead) is
// taken as now, so the result still counts.
func checkBatch(in batch, now time.Time) ([]monitor.AgentResult, map[string]string) {
	fields := map[string]string{}
	if in.Seq < 1 {
		fields["seq"] = "Number the batches from 1 up."
	}
	if len(in.Results) > MaxBatch {
		fields["results"] = "Send at most " + strconv.Itoa(MaxBatch) + " results per batch."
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
			Message: check.Message(r.Message), NotifiedLocally: r.NotifiedLocally,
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
		stored, err := q.LockAgentResults(ctx, agentID)
		if err != nil {
			return notFound(err)
		}
		if seq <= stored {
			acked, recorded = stored, -1
			return nil
		}
		if recorded, err = s.monitors.RecordAgentResults(ctx, q, agentID, results, now); err != nil {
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

// changed records that an agent's status went from one to another, in q's
// transaction: NOTIFY agent_state, and an alert when it went offline or
// came back from offline. The alert goes to the channels of the agent's
// monitors, like a maintenance window's. A status that stayed the same
// changes nothing.
func (s *Service) changed(ctx context.Context, q *store.Queries, a Enrolled, from, to string, at time.Time) error {
	if from == to {
		return nil
	}
	payload, err := json.Marshal(stateNotice{AgentID: a.ID, Name: a.Name, From: from, To: to, At: at})
	if err != nil {
		return err
	}
	if err := q.NotifyAgentState(ctx, string(payload)); err != nil {
		return err
	}
	ev := notify.Event{At: at, Agent: &notify.Agent{ID: a.ID, Name: a.Name}}
	switch {
	case to == StatusOffline:
		ev.Kind = notify.AgentOffline
	case from == StatusOffline && to == StatusOnline:
		ev.Kind = notify.AgentOnline
	default:
		return nil // enrolling is no news
	}
	ids, err := monitor.AgentMonitorIDs(ctx, q, a.ID)
	if err != nil {
		return err
	}
	return notification.QueueChannelsEvent(ctx, q, ids, ev)
}

// MarkOffline takes every online agent that missed three polls offline,
// each in its own transaction: its monitors become pending rather than
// down, browsers get agent_state, and the alert is queued. The next call
// of the agent brings it back online. The mark_agents_offline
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
			row, err := q.MarkAgentOffline(ctx, store.MarkAgentOfflineParams{ID: id, Cutoff: cutoff})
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
			return s.changed(ctx, q, Enrolled{ID: row.ID, Name: row.Name}, StatusOnline, StatusOffline, now)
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
}

// UserRoutes returns GET /api/agents for every signed-in user: the agents
// by name, without anything only admins may see.
func (s *Service) UserRoutes(a *auth.Auth) map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/agents": a.RequireUser(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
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
	}
}
