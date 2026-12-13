package display

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The events of a display's stream, after "hello":
//
//   - monitor: a monitor's status changed. {key, status, at}; a token
//     display adds from and message.
//   - server: a server (agent) went online or offline. {key, status, from,
//     at}.
//   - check (token displays only): a check result of a monitor at one
//     location. {key, location, checked_at, status, latency_ms, message,
//     maintenance, monitor_down}.
//   - server_sample (token displays only): a server sent new metrics, or,
//     on a server wall, a monitor of it changed status; the screen reads
//     the data again. {key, checked_at}.
//   - notices: an incident or a maintenance window changed; the screen
//     reads the data again for its incidents and maintenance. {}.
//   - changed: the display changed or the token was revoked; the stream
//     ends.
//   - ping: the keep-alive, every 25 s. {}.

// The channels of incident and maintenance window writes (internal/incident,
// internal/maintenance). Their payloads are empty: the screens read their
// notices again, as which displays a change concerns isn't known here.
const (
	incidentsChannel   = "incidents_changed"
	maintenanceChannel = "maintenance_changed"
)

// filter turns the hub's notifications into a display's events: only those
// of its monitors and servers, named by their keys, with what its access
// allows.
type filter struct {
	displayID int64
	tokenID   int64
	internal  bool
	// monitors and agents give the key of each monitor and server.
	monitors map[int64]int
	agents   map[int64]int
	// serverMonitors gives the server key of each server monitor, for
	// token displays.
	serverMonitors map[int64]int
	// onServers gives a server key of each monitor of a server, for a
	// server wall, which shows them.
	onServers map[int64]int
}

// newFilter reads the keys of an opened display's monitors and servers,
// in the order its data gives them.
func (s *Service) newFilter(ctx context.Context, o opened) (*filter, error) {
	f := &filter{
		displayID: o.row.ID, tokenID: o.tokenID, internal: internal(o.row),
		monitors: map[int64]int{}, agents: map[int64]int{}, serverMonitors: map[int64]int{},
		onServers: map[int64]int{},
	}
	groups, err := s.q.ListDisplayGroups(ctx, o.row.ID)
	if err != nil {
		return nil, fmt.Errorf("list display groups: %w", err)
	}
	for _, g := range groups {
		if g.MonitorID != nil {
			f.monitors[*g.MonitorID] = len(f.monitors)
		}
	}
	servers, err := s.q.ListDisplayServers(ctx, o.row.ID)
	if err != nil {
		return nil, fmt.Errorf("list display servers: %w", err)
	}
	for i, srv := range servers {
		f.agents[srv.AgentID] = i
	}
	if !f.internal || len(servers) == 0 {
		return f, nil
	}
	if Template(o.row.Template) == TemplateServerWall {
		rows, err := s.q.ListDisplayServerMonitors(ctx, store.ListDisplayServerMonitorsParams{
			DisplayID: o.row.ID, ServerType: servercheck.Type,
		})
		if err != nil {
			return nil, fmt.Errorf("list display server monitors: %w", err)
		}
		for _, r := range rows {
			f.onServers[r.MonitorID] = f.agents[r.AgentID]
		}
	}
	monitors, err := s.q.ListServerMonitorsOnAgents(ctx, servercheck.Type)
	if err != nil {
		return nil, fmt.Errorf("list server monitors: %w", err)
	}
	seen := map[int64]bool{}
	for _, m := range monitors {
		agentID, err := strconv.ParseInt(m.Location, 10, 64)
		if err != nil || seen[agentID] {
			// The oldest one wins, as on the servers page.
			continue
		}
		seen[agentID] = true
		if key, ok := f.agents[agentID]; ok {
			f.serverMonitors[m.ID] = key
		}
	}
	return f, nil
}

// The notifications' payloads (internal/monitor, internal/agents).
type (
	checkNotice struct {
		MonitorID   int64     `json:"monitor_id"`
		Location    string    `json:"location"`
		CheckedAt   time.Time `json:"checked_at"`
		Status      string    `json:"status"`
		LatencyMs   *int32    `json:"latency_ms"`
		Message     string    `json:"message"`
		Maintenance bool      `json:"maintenance"`
		MonitorDown bool      `json:"monitor_down"`
	}
	monitorNotice struct {
		MonitorID int64     `json:"monitor_id"`
		From      string    `json:"from"`
		To        string    `json:"to"`
		At        time.Time `json:"at"`
		Message   string    `json:"message"`
	}
	agentNotice struct {
		AgentID int64     `json:"agent_id"`
		From    string    `json:"from"`
		To      string    `json:"to"`
		At      time.Time `json:"at"`
	}
)

// The events' data.
type (
	publicMonitorEvent struct {
		Key    int       `json:"key"`
		Status string    `json:"status"`
		At     time.Time `json:"at"`
	}
	privateMonitorEvent struct {
		Key     int       `json:"key"`
		Status  string    `json:"status"`
		From    string    `json:"from"`
		At      time.Time `json:"at"`
		Message string    `json:"message"`
	}
	serverEvent struct {
		Key    int       `json:"key"`
		Status string    `json:"status"`
		From   string    `json:"from"`
		At     time.Time `json:"at"`
	}
	checkEvent struct {
		Key         int       `json:"key"`
		Location    string    `json:"location"`
		CheckedAt   time.Time `json:"checked_at"`
		Status      string    `json:"status"`
		LatencyMs   *int32    `json:"latency_ms"`
		Message     string    `json:"message"`
		Maintenance bool      `json:"maintenance"`
		MonitorDown bool      `json:"monitor_down"`
	}
	sampleEvent struct {
		Key       int       `json:"key"`
		CheckedAt time.Time `json:"checked_at"`
	}
)

// apply returns the event a notification makes, if any (name ""), and
// whether the stream ends after it. A payload that doesn't parse makes
// none.
func (f *filter) apply(n events.Notification) (name string, data []byte, end bool) {
	var v any
	switch n.Channel {
	case ChangedChannel:
		var c changeNotice
		if json.Unmarshal([]byte(n.Payload), &c) != nil || c.DisplayID != f.displayID {
			return "", nil, false
		}
		if c.TokenID != 0 && c.TokenID != f.tokenID {
			return "", nil, false
		}
		return "changed", []byte("{}"), true
	case incidentsChannel, maintenanceChannel:
		if len(f.monitors) == 0 {
			return "", nil, false
		}
		return "notices", []byte("{}"), false
	case "monitor_state":
		var m monitorNotice
		if json.Unmarshal([]byte(n.Payload), &m) != nil {
			return "", nil, false
		}
		// A server wall shows a server's monitors, not the display's: the
		// screen reads the server's data again.
		if key, ok := f.onServers[m.MonitorID]; ok {
			name, v = "server_sample", sampleEvent{Key: key, CheckedAt: m.At}
			break
		}
		key, ok := f.monitors[m.MonitorID]
		if !ok {
			return "", nil, false
		}
		name = "monitor"
		if f.internal {
			v = privateMonitorEvent{Key: key, Status: m.To, From: m.From, At: m.At, Message: m.Message}
		} else {
			v = publicMonitorEvent{Key: key, Status: m.To, At: m.At}
		}
	case "agent_state":
		var a agentNotice
		if json.Unmarshal([]byte(n.Payload), &a) != nil {
			return "", nil, false
		}
		key, ok := f.agents[a.AgentID]
		if !ok {
			return "", nil, false
		}
		name, v = "server", serverEvent{Key: key, Status: a.To, From: a.From, At: a.At}
	case "check_result":
		if !f.internal {
			return "", nil, false
		}
		var c checkNotice
		if json.Unmarshal([]byte(n.Payload), &c) != nil {
			return "", nil, false
		}
		if key, ok := f.monitors[c.MonitorID]; ok {
			name, v = "check", checkEvent{
				Key: key, Location: c.Location, CheckedAt: c.CheckedAt, Status: c.Status, LatencyMs: c.LatencyMs,
				Message: c.Message, Maintenance: c.Maintenance, MonitorDown: c.MonitorDown,
			}
		} else if key, ok := f.serverMonitors[c.MonitorID]; ok {
			name, v = "server_sample", sampleEvent{Key: key, CheckedAt: c.CheckedAt}
		} else {
			return "", nil, false
		}
	default:
		return "", nil, false
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", nil, false
	}
	return name, data, false
}
