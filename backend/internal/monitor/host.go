package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Host monitors check an agent's host from outside: a ping, a TCP port or
// a URL on it, from the master and optionally other agents. The agent's
// settings own the monitor (the monitor routes refuse to change it), and
// it goes when the agent goes. It runs all the time at a low pace, so the
// host has uptime history, and when the agent goes offline the master
// checks the host at once (ProbeHost) to tell a server that is down from
// an agent that stopped. Its own alerts are folded into the agent's: it
// links no notification channels and queues no alerts of its own.
const (
	HostInterval = 5 * 60
	HostTimeout  = DefaultTimeout
	HostRetries  = 2
	// hostRule takes the host for down only when every location that
	// counts finds it down, so the master's own network trouble doesn't
	// blame the host.
	hostRule = state.All
	// probePause is the wait between the tries of ProbeHost.
	probePause = 3 * time.Second
)

// HostCheck is how a host monitor checks an agent's host: a monitor type
// ("ping", "tcp" or "http"), that type's config, and where it runs from.
type HostCheck struct {
	Type      string
	Config    json.RawMessage
	Locations []string
}

// HostTypes are the monitor types a host monitor may have.
var HostTypes = []string{"ping", "tcp", "http"}

// hostMonitorName is the name of the monitor that checks an agent's host.
func hostMonitorName(agentName string) string {
	name := "Host of " + agentName
	for utf8.RuneCountInString(name) > MaxNameLength {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

// InvalidFields returns the problems of a write that failed validation,
// keyed by field ("type", "locations", or "config.<setting>"), if err is
// one.
func InvalidFields(err error) (map[string]string, bool) {
	if inv, ok := errors.AsType[*invalidError](err); ok {
		return inv.fields, true
	}
	return nil, false
}

// SetHostMonitor creates, changes or, with h nil, deletes the monitor that
// checks an agent's host, in q's transaction; agentName names it. The
// caller holds the agent's row lock. A validation problem is an error
// InvalidFields reads.
func (s *Service) SetHostMonitor(ctx context.Context, q *store.Queries, agentID int64, agentName string, h *HostCheck, now time.Time) error {
	old, err := q.GetAgentHostMonitor(ctx, &agentID)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if h == nil {
		if !exists {
			return nil
		}
		if err := notifyChanged(ctx, q, old.ID); err != nil {
			return err
		}
		_, err := q.DeleteMonitor(ctx, old.ID)
		return err
	}
	if !slices.Contains(HostTypes, h.Type) {
		return &invalidError{fields: map[string]string{"type": "Choose ping, TCP or HTTP."}}
	}
	locations := cleanLocations(h.Locations)
	if slices.Contains(locations, AgentLocation(agentID)) {
		return &invalidError{fields: map[string]string{"locations": "An agent can't check its own host."}}
	}
	name := hostMonitorName(agentName)
	if !exists {
		v := values{
			name: name, typ: h.Type, config: h.Config,
			interval: HostInterval, timeout: HostTimeout, retries: HostRetries,
			tags: []string{}, locations: locations, confirmation: hostRule,
			channelIDs: &[]int64{},
		}
		if fields := s.validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		row, err := s.createIn(ctx, q, v, now)
		if err != nil {
			return err
		}
		return q.SetMonitorHostOfAgent(ctx, store.SetMonitorHostOfAgentParams{ID: row.ID, AgentID: &agentID})
	}
	m, err := lock(ctx, q, old.ID)
	if err != nil {
		return err
	}
	_, err = s.updateIn(ctx, q, m, input{Name: &name, Type: &h.Type, Config: h.Config, Locations: &locations}, now)
	return err
}

// RenameHostMonitor gives the monitor that checks an agent's host the
// agent's new name, in q's transaction, if the agent has one.
func (s *Service) RenameHostMonitor(ctx context.Context, q *store.Queries, agentID int64, agentName string, now time.Time) error {
	old, err := q.GetAgentHostMonitor(ctx, &agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	name := hostMonitorName(agentName)
	if old.Name == name {
		return nil
	}
	m, err := lock(ctx, q, old.ID)
	if err != nil {
		return err
	}
	_, err = s.updateIn(ctx, q, m, input{Name: &name}, now)
	return err
}

// HostConfig returns a host monitor's config with its secrets masked, as
// the API shows configs.
func (s *Service) HostConfig(typ string, config json.RawMessage) json.RawMessage {
	return s.masked(typ, config)
}

// ProbeHost checks a host monitor's target from the master at once: up to
// retries+1 tries, a few seconds apart, until one succeeds. Each try is
// recorded as a check of the master location, so the monitor's status and
// history follow as with any check. It does nothing for a paused monitor,
// or one that doesn't run from the master; probed reports whether it ran.
func (s *Service) ProbeHost(ctx context.Context, id int64) (probed bool, err error) {
	m, err := s.q.GetMonitor(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	locations, err := s.q.ListMonitorLocations(ctx, id)
	if err != nil {
		return false, err
	}
	if m.Paused || !slices.Contains(locations, LocationMaster) {
		return false, nil
	}
	c, known := s.checks.Lookup(m.Type)
	if !known {
		return false, fmt.Errorf("unknown monitor type %q", m.Type)
	}
	config, err := s.open(m.Type, m.Config)
	if err != nil {
		return false, fmt.Errorf("open the config: %w", err)
	}
	log := s.log.With("monitor_id", id, "type", m.Type)
	for try := 0; try <= int(m.Retries); try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return true, ctx.Err()
			case <-time.After(probePause):
			}
		}
		at := s.now()
		res := check.Run(ctx, c, config, time.Duration(m.TimeoutSeconds)*time.Second, log)
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		ms := int32(min(res.Latency.Milliseconds(), math.MaxInt32)) //nolint:gosec // bounded by min
		err := s.inTx(ctx, func(q *store.Queries) error {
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
			return s.apply(ctx, q, m, loc, outcome{at: at, status: res.Status, message: res.Message, latency: &ms})
		})
		if err != nil {
			return true, fmt.Errorf("record the probe: %w", err)
		}
		if res.Status == check.Up {
			break
		}
	}
	return true, nil
}
