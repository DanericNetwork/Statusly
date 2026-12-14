package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Monitors that run from an agent: the agent fetches them with their
// config (internal/agents serves GET /api/agent/v1/config), checks them
// itself and sends the results back in batches, which go through the same
// state machine as the master's own checks. The master never checks an
// agent's monitors: its check engine claims only the master location.

// lateResult is how old a result may be when it is recorded and still be
// rolled up by the regular builds: those rebuild from the longest timeout
// plus rollupSlack before they run, and the next one runs within
// RollupEvery and a tick. An older result asks for a backfill.
const lateResult = recordTimeout + time.Minute

// agentOnlyMessage is the result of an agent-only monitor (check.AgentOnly)
// at the master's location, which only a revoked agent leaves there: the
// master doesn't check it, since it would check the wrong server.
const agentOnlyMessage = "this monitor type runs from an agent; choose one in its settings"

// agentOnly reports whether a type checks the server it runs on, so it
// runs only from an agent.
func (s *Service) agentOnly(typ string) bool {
	c, ok := s.checks.Lookup(typ)
	if !ok {
		return false
	}
	_, only := c.(check.AgentOnly)
	return only
}

// AgentMonitors returns the monitors an agent runs, by id, with their
// secrets in the clear. Paused monitors are left out, since nobody checks
// them. A monitor whose stored secret doesn't decrypt (another
// APP_SECRET_KEY) is left out with a warning, rather than sent without its
// secret.
func (s *Service) AgentMonitors(ctx context.Context, agentID int64) ([]agentapi.Monitor, error) {
	rows, err := s.q.ListAgentMonitors(ctx, AgentLocation(agentID))
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.Monitor, 0, len(rows))
	for _, row := range rows {
		config, err := s.open(row.Type, row.Config)
		if err != nil {
			s.log.WarnContext(ctx, "left a monitor out of an agent's config", "monitor_id", row.ID, "agent_id", agentID, "error", err)
			continue
		}
		out = append(out, agentapi.Monitor{
			ID: row.ID, Name: row.Name, Type: row.Type, Config: config,
			IntervalSeconds: row.IntervalSeconds, TimeoutSeconds: row.TimeoutSeconds, Retries: row.Retries,
			Locations: row.Locations,
		})
	}
	return out, nil
}

// AgentResult is one check an agent ran. NotifiedLocally says that the
// agent already sent the alerts of the change this result makes, because
// it couldn't reach the master at the time. Metrics is what the check
// measured besides its status; it is kept only for server monitors.
type AgentResult struct {
	MonitorID       int64
	CheckedAt       time.Time
	Status          check.Status
	LatencyMs       *int32
	Message         string
	NotifiedLocally bool
	Metrics         json.RawMessage
}

// RecordAgentResults records an agent's results, in q's transaction, in
// checked_at order, so results the agent held back while it couldn't reach
// the master replay as they happened. A result counts only for a monitor
// that runs on this agent and isn't paused; the others are skipped, so an
// agent can't write to monitors that aren't its own. localChannels are the
// agent's local alert channels (nil when local alerts are off): the
// alerts of a change it notified locally count as sent to those. The
// metrics of a server monitor's result are stored with it, and its status
// and server alerts worked out from them (assessServer); metrics that
// don't pass servercheck.ParseMetrics are skipped with a warning, and the
// result counts as the agent sent it. It returns how many results it
// recorded.
func (s *Service) RecordAgentResults(ctx context.Context, q *store.Queries, agentID int64, localChannels []int64, results []AgentResult, now time.Time) (int, error) {
	if len(results) == 0 {
		return 0, nil
	}
	location := AgentLocation(agentID)
	sorted := slices.Clone(results)
	slices.SortStableFunc(sorted, func(a, b AgentResult) int { return a.CheckedAt.Compare(b.CheckedAt) })

	// Every monitor first, in id order, then their locations as the results
	// come: the order the other writes lock them in.
	ids := make([]int64, len(sorted))
	for i, r := range sorted {
		ids[i] = r.MonitorID
	}
	slices.Sort(ids)
	if _, err := q.LockMonitorsForUpdate(ctx, slices.Compact(ids)); err != nil {
		return 0, err
	}

	recorded := 0
	oldest := sorted[0].CheckedAt
	for _, r := range sorted {
		// Read again for every result: the one before may have changed
		// the status.
		m, err := q.GetMonitor(ctx, r.MonitorID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Paused) {
			continue
		}
		if err != nil {
			return recorded, err
		}
		loc, err := q.GetMonitorLocationForUpdate(ctx, store.GetMonitorLocationForUpdateParams{MonitorID: m.ID, Location: location})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return recorded, err
		}
		res := outcome{at: r.CheckedAt, status: r.Status, message: r.Message, latency: r.LatencyMs}
		if r.NotifiedLocally {
			res.sent = &notification.SentLocally{By: location, Channels: localChannels}
		}
		var sample *servercheck.Metrics
		var alerts []notify.Event
		if m.Type == servercheck.Type && present(r.Metrics) {
			if metrics, ok := s.serverSample(ctx, m.ID, agentID, r.Metrics); ok {
				sample = &metrics
				if res, alerts, err = s.assessServer(ctx, q, m, location, metrics, res); err != nil {
					return recorded, err
				}
			}
		}
		if err := s.apply(ctx, q, m, loc, res); err != nil {
			return recorded, err
		}
		if sample != nil {
			if err := storeServerMetrics(ctx, q, m.ID, r.CheckedAt, *sample); err != nil {
				return recorded, err
			}
		}
		if err := queueServerAlerts(ctx, q, m.ID, alerts); err != nil {
			return recorded, err
		}
		recorded++
	}
	if recorded > 0 && oldest.Before(now.Add(-lateResult)) {
		if err := q.AddRollupBackfill(ctx, oldest); err != nil {
			return recorded, err
		}
	}
	return recorded, nil
}

// AgentOffline starts the agent's location of every monitor that runs on
// it over, in q's transaction, because nothing checks it there any more:
// the location is pending with no failed checks counted, and the monitor's
// status follows with message as the reason. Call it once the agent is
// marked offline: an offline agent's location doesn't count toward the
// monitor's rule, so a monitor that runs only there becomes pending rather
// than down, and an agent that stops calling sends no down alerts for its
// monitors. A paused monitor, and one in maintenance, keeps its status. It
// returns the monitors.
func AgentOffline(ctx context.Context, q *store.Queries, agentID int64, at time.Time, message string) ([]int64, error) {
	location := AgentLocation(agentID)
	ids, err := q.LockLocationMonitors(ctx, location)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		m, err := q.GetMonitor(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := setLocationState(ctx, q, id, location, state.Location{State: state.Pending}); err != nil {
			return nil, err
		}
		if m.Paused || m.Status == StatusMaintenance {
			continue
		}
		if err := settle(ctx, q, m, at, message, nil); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// AgentOnline derives the status of every monitor that runs on an agent
// again, in q's transaction, once the agent is marked online: its location
// counts toward the monitor's rule again, which can change how many
// locations the rule needs. A paused monitor, and one in maintenance,
// keeps its status.
func AgentOnline(ctx context.Context, q *store.Queries, agentID int64, at time.Time) error {
	ids, err := q.LockLocationMonitors(ctx, AgentLocation(agentID))
	if err != nil {
		return err
	}
	for _, id := range ids {
		m, err := q.GetMonitor(ctx, id)
		if err != nil {
			return err
		}
		if m.Paused || m.Status == StatusMaintenance {
			continue
		}
		if err := settle(ctx, q, m, at, "", nil); err != nil {
			return err
		}
	}
	return nil
}

// AgentMonitorIDs returns the monitors that run on an agent.
func AgentMonitorIDs(ctx context.Context, q *store.Queries, agentID int64) ([]int64, error) {
	return q.ListLocationMonitorIDs(ctx, AgentLocation(agentID))
}

// MoveAgentMonitors takes an agent that is being revoked out of every
// monitor that runs on it, in q's transaction, so they go on being
// checked: a monitor that also runs from another location goes on there,
// and one that ran only on the agent moves to the master, where it starts
// over, pending and due at once. The results the agent sent stay. Each
// monitor's status follows with message as the reason; a paused monitor,
// and one in maintenance, keeps its status.
func MoveAgentMonitors(ctx context.Context, q *store.Queries, agentID int64, now time.Time, message string) error {
	location := AgentLocation(agentID)
	if _, err := q.LockLocationMonitors(ctx, location); err != nil {
		return err
	}
	dropped, err := q.DropSharedLocation(ctx, location)
	if err != nil {
		return err
	}
	moved, err := q.MoveLocation(ctx, store.MoveLocationParams{ToLocation: LocationMaster, NextRunAt: now, FromLocation: location})
	if err != nil {
		return err
	}
	moved = append(moved, dropped...)
	slices.Sort(moved)
	for _, id := range moved {
		m, err := q.GetMonitor(ctx, id)
		if err != nil {
			return err
		}
		if err := q.NotifyMonitorsChanged(ctx, strconv.FormatInt(id, 10)); err != nil {
			return err
		}
		// The agents it still runs on hear that it has fewer locations.
		if err := q.NotifyAgentConfigChanged(ctx, id); err != nil {
			return err
		}
		if m.Paused || m.Status == StatusMaintenance {
			continue
		}
		if err := settle(ctx, q, m, now, message, nil); err != nil {
			return err
		}
	}
	return nil
}
