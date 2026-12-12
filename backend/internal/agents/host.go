package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// A "publicly reachable" agent has a host monitor (see monitor.HostCheck)
// that checks its host from outside. When the agent goes offline, its
// offline alert waits for that check: the master probes the host at once,
// with the monitor's retries, and the locations that checked it after the
// agent went silent have their say. The answer makes one alert, "agent
// offline, host still reachable" or "host unreachable", and an event in
// the agent's history. The agent itself still opens no port: the check
// targets the host or a service on it.

// The values of agents.host_probe.
const (
	probePending     = "pending"
	probeReachable   = "reachable"
	probeUnreachable = "unreachable"
	probeUnknown     = "unknown"
)

const (
	// probeConcurrency bounds the hosts ProbeHosts checks at once.
	probeConcurrency = 4
	// probeGrace is how long, past one interval of the host monitor, the
	// answer of a host monitor that doesn't run from the master waits for
	// its agents' results, which arrive in batches.
	probeGrace = 2 * time.Minute
	// maxEvents is how many events GET /api/agents/{id}/events returns.
	maxEvents = 50
)

// The methods of a host check, and the monitor type of each.
const (
	methodPing = "ping"
	methodTCP  = "tcp"
	methodHTTP = "http"
)

// defaultExpectedStatus is the status an HTTP host check expects when
// none is sent.
const defaultExpectedStatus = 200

// HostCheck is how an agent's host is checked from outside, as the admin
// API shows it: ping or a TCP port on Address, or an HTTP URL that answers
// ExpectedStatus, from Locations (the master and other agents). Status is
// its monitor's status.
type HostCheck struct {
	MonitorID      int64     `json:"monitor_id"`
	Method         string    `json:"method"`
	Address        string    `json:"address"`
	Port           int       `json:"port,omitempty"`
	URL            string    `json:"url,omitempty"`
	ExpectedStatus int       `json:"expected_status,omitempty"`
	Locations      []string  `json:"locations"`
	Status         string    `json:"status"`
	StatusSince    time.Time `json:"status_since"`
}

// hostCheckInput is the host_check of a PATCH: what to check, and from
// where (the master when Locations is missing).
type hostCheckInput struct {
	Method         string    `json:"method"`
	Address        string    `json:"address"`
	Port           int       `json:"port"`
	URL            string    `json:"url"`
	ExpectedStatus int       `json:"expected_status"`
	Locations      *[]string `json:"locations"`
}

// monitorCheck turns in into the host monitor's settings. Fields its
// checker validates (the address, port and URL) are checked when the
// monitor is written; those errors come back under the config's names.
func (in hostCheckInput) monitorCheck() (*monitor.HostCheck, map[string]string) {
	fields := map[string]string{}
	h := &monitor.HostCheck{Locations: []string{monitor.LocationMaster}}
	if in.Locations != nil {
		h.Locations = *in.Locations
	}
	var config any
	address := strings.TrimSpace(in.Address)
	switch in.Method {
	case methodPing:
		h.Type, config = "ping", map[string]any{"host": address}
	case methodTCP:
		h.Type, config = "tcp", map[string]any{"host": address, "port": in.Port}
	case methodHTTP:
		status := in.ExpectedStatus
		if status == 0 {
			status = defaultExpectedStatus
		}
		if status < 100 || status > 599 {
			fields["host_check.expected_status"] = "Enter a status code from 100 to 599."
		}
		h.Type = "http"
		config = map[string]any{"url": strings.TrimSpace(in.URL), "accepted_statuses": []string{strconv.Itoa(status)}}
	default:
		fields["host_check.method"] = "Choose ping, TCP or HTTP."
	}
	if len(fields) > 0 {
		return nil, fields
	}
	h.Config, _ = json.Marshal(config) //nolint:errchkjson // maps of strings and ints
	return h, nil
}

// hostFields renames the problems of a host monitor's write to the
// fields of host_check.
func hostFields(fields map[string]string) map[string]string {
	names := map[string]string{
		"type": "method", "locations": "locations", "config.host": "address",
		"config.port": "port", "config.url": "url", "config.accepted_statuses": "expected_status",
	}
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		name, ok := names[k]
		if !ok {
			name = "method"
		}
		out["host_check."+name] = v
	}
	return out
}

// hostCheckFrom shows a stored host monitor as a HostCheck.
func (s *Service) hostCheckFrom(row store.ListHostMonitorsRow, locations []string) *HostCheck {
	h := &HostCheck{MonitorID: row.ID, Method: row.Type, Locations: locations, Status: row.Status, StatusSince: row.StatusSince}
	if h.Locations == nil {
		h.Locations = []string{}
	}
	var config struct {
		Host             string   `json:"host"`
		Port             int      `json:"port"`
		URL              string   `json:"url"`
		AcceptedStatuses []string `json:"accepted_statuses"`
	}
	_ = json.Unmarshal(s.monitors.HostConfig(row.Type, row.Config), &config)
	h.Address, h.Port, h.URL = config.Host, config.Port, config.URL
	if row.Type == methodHTTP {
		if u, err := url.Parse(config.URL); err == nil {
			h.Address = u.Hostname()
		}
		if len(config.AcceptedStatuses) == 1 {
			h.ExpectedStatus, _ = strconv.Atoi(config.AcceptedStatuses[0])
		}
	}
	return h
}

// hostChecks returns every agent's host check, by agent id.
func (s *Service) hostChecks(ctx context.Context, q *store.Queries) (map[int64]*HostCheck, error) {
	rows, err := q.ListHostMonitors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list host monitors: %w", err)
	}
	checks := make(map[int64]*HostCheck, len(rows))
	for _, row := range rows {
		locations, err := q.ListMonitorLocations(ctx, row.ID)
		if err != nil {
			return nil, fmt.Errorf("list host monitor locations: %w", err)
		}
		checks[row.AgentID] = s.hostCheckFrom(row, locations)
	}
	return checks, nil
}

// setHostCheck applies the host_check of a PATCH to the locked agent cur,
// in q's transaction: null turns the check off (its monitor goes), an
// object turns it on or changes it. name is the agent's name after the
// PATCH. A problem is an *invalidError.
func (s *Service) setHostCheck(ctx context.Context, q *store.Queries, cur store.Agent, name string, raw json.RawMessage) error {
	now := s.now()
	if string(raw) == "null" {
		return s.monitors.SetHostMonitor(ctx, q, cur.ID, name, nil, now)
	}
	var in hostCheckInput
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return &invalidError{fields: map[string]string{"host_check": "Send the check as an object."}}
	}
	h, fields := in.monitorCheck()
	if fields != nil {
		return &invalidError{fields: fields}
	}
	err := s.monitors.SetHostMonitor(ctx, q, cur.ID, name, h, now)
	if fields, ok := monitor.InvalidFields(err); ok {
		return &invalidError{fields: hostFields(fields)}
	}
	return err
}

// ProbeHosts answers, for every offline agent whose offline alert waits
// for the check of its host, whether the host is still reachable, a few
// at a time, and sends the alert. An answer that can't be given yet (the
// monitor runs only from agents that haven't checked since) waits for a
// later run. The probe_agent_hosts housekeeping job runs it right after
// mark_agents_offline.
func (s *Service) ProbeHosts(ctx context.Context) error {
	ids, err := s.q.ListPendingHostProbes(ctx)
	if err != nil {
		return fmt.Errorf("list pending host probes: %w", err)
	}
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	slots := make(chan struct{}, probeConcurrency)
	for _, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := s.probeHost(ctx, id); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("agent %d: %w", id, err))
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// probeHost answers for one agent: the master probes the host (outside a
// transaction, as that takes a while), then the answer is worked out and
// stored with the agent locked, unless the agent came back meanwhile.
func (s *Service) probeHost(ctx context.Context, id int64) error {
	row, err := s.q.GetAgentHostProbe(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.Status != StatusOffline || row.HostProbe != probePending {
		return nil
	}
	probed := false
	if row.MonitorID != nil {
		if probed, err = s.monitors.ProbeHost(ctx, *row.MonitorID); err != nil {
			return fmt.Errorf("probe the host: %w", err)
		}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetAgentHostProbeForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.Status != StatusOffline || row.HostProbe != probePending || row.OfflineSince == nil {
			return nil // it came back, and its alerts went with that
		}
		now := s.now()
		var seen []seenFrom
		deadline := now
		if row.MonitorID != nil {
			m, err := q.GetMonitor(ctx, *row.MonitorID)
			if err != nil {
				return err
			}
			deadline = row.OfflineSince.Add(time.Duration(m.IntervalSeconds)*time.Second + probeGrace)
			since := *row.OfflineSince
			if row.LastSeenAt != nil {
				since = *row.LastSeenAt
			}
			results, err := q.ListHostProbeResults(ctx, store.ListHostProbeResultsParams{MonitorID: m.ID, Since: since})
			if err != nil {
				return err
			}
			for _, r := range results {
				seen = append(seen, seenFrom{location: r.Location, offline: r.Offline, status: r.ResultStatus, message: r.ResultMessage})
			}
		}
		answer, reason := hostAnswer(seen, probed, !now.Before(deadline))
		if answer == probePending {
			return nil
		}
		return s.resolveHostProbe(ctx, q, row, answer, reason, now)
	})
}

// seenFrom is what one location of a host monitor saw after the agent
// went silent: its newest result since then, if any.
type seenFrom struct {
	location string
	offline  bool
	status   *string
	message  *string
}

// hostAnswer works out whether an offline agent's host is reachable from
// what its monitor's locations saw since the agent went silent. probed
// says the master just probed it (its result is among them); expired
// says the wait for the other locations is over. One location that
// reaches the host is enough: the host is up, and the agent stopped. The
// master's probe that failed every try settles that it isn't. Without the
// master, the answer waits until every location that counts has checked,
// or the time is up; with no result at all it is probeUnknown. reason is
// a failed check's message for the alert.
func hostAnswer(seen []seenFrom, probed, expired bool) (answer, reason string) {
	counted, checked, down := 0, 0, ""
	for _, l := range seen {
		if l.offline {
			continue
		}
		counted++
		if l.status == nil {
			continue
		}
		checked++
		if check.Status(*l.status) == check.Up {
			return probeReachable, ""
		}
		if l.message != nil && (down == "" || l.location == monitor.LocationMaster) {
			down = *l.message
		}
	}
	switch {
	case probed, counted > 0 && checked == counted:
		return probeUnreachable, down
	case !expired:
		return probePending, ""
	case checked > 0:
		return probeUnreachable, down
	default:
		return probeUnknown, ""
	}
}

// resolveHostProbe stores the answer of the check of an offline agent's
// host, in q's transaction with the agent locked: in host_probe, as an
// event in the agent's history, and as the offline alert it held back.
func (s *Service) resolveHostProbe(ctx context.Context, q *store.Queries, row store.GetAgentHostProbeForUpdateRow, answer, reason string, now time.Time) error {
	if err := q.SetAgentHostProbe(ctx, store.SetAgentHostProbeParams{ID: row.ID, HostProbe: answer}); err != nil {
		return err
	}
	err := q.InsertAgentEvent(ctx, store.InsertAgentEventParams{AgentID: row.ID, Kind: "host_" + answer, At: now, Message: reason})
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "agent host checked", "agent_id", row.ID, "name", row.Name, "host", answer)
	ev := notify.Event{At: *row.OfflineSince, Agent: &notify.Agent{ID: row.ID, Name: row.Name}}
	switch answer {
	case probeReachable:
		ev.Kind = notify.AgentOfflineHostReachable
	case probeUnreachable:
		ev.Kind, ev.Reason = notify.AgentOfflineHostUnreachable, reason
	default:
		ev.Kind = notify.AgentOffline
	}
	return s.queueAgentEvents(ctx, q, row.ID, ev)
}

// Event is one entry of an agent's history: it came online or went
// offline, or the check of its host answered (host_reachable,
// host_unreachable, host_unknown) with the check's message.
type Event struct {
	ID      int64     `json:"id"`
	Kind    string    `json:"kind"`
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// serveAgentEvents answers GET /api/agents/{id}/events: the agent's
// newest events first.
func (s *Service) serveAgentEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := s.q.GetAgent(r.Context(), id); s.writeFailure(w, r, notFound(err)) {
		return
	}
	rows, err := s.q.ListAgentEvents(r.Context(), store.ListAgentEventsParams{AgentID: id, MaxEvents: maxEvents})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list agent events: %w", err))
		return
	}
	events := make([]Event, len(rows))
	for i, row := range rows {
		events[i] = Event(row)
	}
	writeJSON(w, http.StatusOK, map[string][]Event{"events": events})
}
