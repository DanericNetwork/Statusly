package display

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// What a screen gets. The display's access says how much: a display whose
// access is "public" shows only what a public status page shows, whoever
// asks, while a display whose access is "token" may show internal details:
// monitor URLs and hosts, the last error messages, each location's state,
// and server metrics. So a token of a display that was made public reads
// the public data, and the public link of a token display doesn't exist.
//
// Monitors and servers are named by a key, their place on the display
// (0, 1, 2, ... in order), never by their ids. The stream names them the
// same way; a change of the contents ends the stream, so the keys a screen
// holds always match its data.

// accessPublic is the access of a display anyone may see.
const accessPublic = "public"

// ServerReader reads servers with their newest metrics: the monitor
// service.
type ServerReader interface {
	ServersOf(ctx context.Context, ids []int64) (map[int64]monitor.Server, error)
}

// ScreenSettings are the settings a screen runs by. UpdatedAt changes with
// every change of the settings or contents; the stream's first event names
// it, so a screen that read older data reads it again.
type ScreenSettings struct {
	Slug        string       `json:"slug"`
	Name        string       `json:"name"`
	Template    string       `json:"template"`
	Access      string       `json:"access"`
	Theme       string       `json:"theme"`
	LowPower    bool         `json:"low_power"`
	PixelShift  bool         `json:"pixel_shift"`
	DimSchedule *DimSchedule `json:"dim_schedule"`
	// Alert and AlertRepeatMinutes are Display's.
	Alert              string    `json:"alert"`
	AlertRepeatMinutes int32     `json:"alert_repeat_minutes"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func settingsFrom(row store.Display) ScreenSettings {
	return ScreenSettings{
		Slug: row.Slug, Name: row.Name, Template: row.Template, Access: row.Access, Theme: row.Theme,
		LowPower: row.LowPower, PixelShift: row.PixelShift, DimSchedule: scheduleFrom(row), UpdatedAt: row.UpdatedAt,
		Alert: row.Alert, AlertRepeatMinutes: row.AlertRepeatMinutes,
	}
}

// PublicScreen is a public display's data: what a public status page
// would show of its monitors, and its servers' names and status. Status is
// the overall state of the monitors and the open incidents, by the status
// pages' rule. Groups without monitors are left out. Incidents are the
// open ones published on a status page.
type PublicScreen struct {
	Display     ScreenSettings       `json:"display"`
	Status      statuspage.Overall   `json:"status"`
	Groups      []PublicScreenGroup  `json:"groups"`
	Servers     []PublicScreenServer `json:"servers"`
	Incidents   []ScreenIncident     `json:"incidents"`
	Maintenance []ScreenMaintenance  `json:"maintenance"`
}

// PublicScreenGroup is a group of a public display, in order.
type PublicScreenGroup struct {
	Name     string                `json:"name"`
	Monitors []PublicScreenMonitor `json:"monitors"`
}

// PublicScreenMonitor is a monitor by its display name, or its own name
// when the display sets none, with when its status began.
type PublicScreenMonitor struct {
	Key         int        `json:"key"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	StatusSince *time.Time `json:"status_since"`
}

// PublicScreenServer is a server of a public display: its name and
// whether its agent is online.
type PublicScreenServer struct {
	Key    int    `json:"key"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// PrivateScreen is a token display's data, internal details included.
type PrivateScreen struct {
	Display     ScreenSettings        `json:"display"`
	Status      statuspage.Overall    `json:"status"`
	Groups      []PrivateScreenGroup  `json:"groups"`
	Servers     []PrivateScreenServer `json:"servers"`
	Incidents   []ScreenIncident      `json:"incidents"`
	Maintenance []ScreenMaintenance   `json:"maintenance"`
}

// PrivateScreenGroup is a group of a token display, in order.
type PrivateScreenGroup struct {
	Name     string                 `json:"name"`
	Monitors []PrivateScreenMonitor `json:"monitors"`
}

// PrivateScreenMonitor adds to the public monitor its type, what it checks
// (Target: a URL without its credentials and query, a host, a host:port, a
// container; "" for types that check nothing of their own), its newest result from any location, and each location.
type PrivateScreenMonitor struct {
	Key           int              `json:"key"`
	Name          string           `json:"name"`
	Status        string           `json:"status"`
	StatusSince   *time.Time       `json:"status_since"`
	Type          string           `json:"type"`
	Target        string           `json:"target"`
	LastCheckedAt *time.Time       `json:"last_checked_at"`
	LastLatencyMs *int32           `json:"last_latency_ms"`
	LastMessage   string           `json:"last_message"`
	Locations     []ScreenLocation `json:"locations"`
}

// ScreenLocation is one location of a monitor: Location is "master" or an
// agent's id, as the stream's check results name it, and Name is what to
// show for it ("" for the master).
type ScreenLocation struct {
	Location      string     `json:"location"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	Offline       bool       `json:"offline"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	LastStatus    *string    `json:"last_status"`
	LastLatencyMs *int32     `json:"last_latency_ms"`
	LastMessage   string     `json:"last_message"`
}

// PrivateScreenServer is a server with its host and newest metrics. Latest
// is null without a server monitor or before its first sample.
type PrivateScreenServer struct {
	Key        int                   `json:"key"`
	Name       string                `json:"name"`
	Status     string                `json:"status"`
	LastSeenAt *time.Time            `json:"last_seen_at"`
	Hostname   string                `json:"hostname"`
	OS         string                `json:"os"`
	Arch       string                `json:"arch"`
	Latest     *monitor.ServerSample `json:"latest"`
	Breaches   []servercheck.Breach  `json:"breaches"`
	// Thresholds are the server monitor's, null without one.
	Thresholds *monitor.ServerThresholds `json:"thresholds"`
	// Monitors are those of the server: the ones that run on its agent and
	// the one that checks its host.
	Monitors []ScreenServerMonitor `json:"monitors"`
}

// ScreenServerMonitor is a monitor of a server.
type ScreenServerMonitor struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// internal reports whether a display's data may show internal details.
func internal(row store.Display) bool {
	return row.Access != accessPublic
}

// screen reads a display's data for a screen: a PrivateScreen when its
// access allows internal details, else a PublicScreen.
func (s *Service) screen(ctx context.Context, row store.Display) (any, error) {
	if internal(row) {
		return s.privateScreen(ctx, row)
	}
	return s.publicScreen(ctx, row)
}

func (s *Service) publicScreen(ctx context.Context, row store.Display) (PublicScreen, error) {
	rows, err := s.q.ListDisplayMonitorStates(ctx, row.ID)
	if err != nil {
		return PublicScreen{}, fmt.Errorf("list display monitors: %w", err)
	}
	out := PublicScreen{Display: settingsFrom(row), Groups: []PublicScreenGroup{}, Servers: []PublicScreenServer{}}
	var statuses []string
	keys := map[int64][]int{}
	key := 0
	for _, g := range groupRows(rows) {
		group := PublicScreenGroup{Name: g.name, Monitors: make([]PublicScreenMonitor, len(g.monitors))}
		for i, m := range g.monitors {
			group.Monitors[i] = PublicScreenMonitor{
				Key: key, Name: monitorName(m), Status: deref(m.MonitorStatus), StatusSince: m.MonitorStatusSince,
			}
			statuses = append(statuses, deref(m.MonitorStatus))
			keys[*m.MonitorID] = append(keys[*m.MonitorID], key)
			key++
		}
		out.Groups = append(out.Groups, group)
	}
	notices, err := s.notices(ctx, row, keys)
	if err != nil {
		return PublicScreen{}, err
	}
	out.Incidents, out.Maintenance = notices.incidents, notices.maintenance
	out.Status = worsened(statuspage.OverallOf(statuses), out.Incidents)
	servers, err := s.q.ListDisplayServerStates(ctx, row.ID)
	if err != nil {
		return PublicScreen{}, fmt.Errorf("list display servers: %w", err)
	}
	for i, srv := range servers {
		out.Servers = append(out.Servers, PublicScreenServer{Key: i, Name: srv.AgentName, Status: srv.AgentStatus})
	}
	return out, nil
}

func (s *Service) privateScreen(ctx context.Context, row store.Display) (PrivateScreen, error) {
	rows, err := s.q.ListDisplayMonitorStates(ctx, row.ID)
	if err != nil {
		return PrivateScreen{}, fmt.Errorf("list display monitors: %w", err)
	}
	locRows, err := s.q.ListDisplayMonitorLocations(ctx, row.ID)
	if err != nil {
		return PrivateScreen{}, fmt.Errorf("list display monitor locations: %w", err)
	}
	locations := map[int64][]ScreenLocation{}
	for _, l := range locRows {
		locations[l.MonitorID] = append(locations[l.MonitorID], ScreenLocation{
			Location: l.Location, Name: deref(l.AgentName), Status: l.Status, Offline: l.Offline,
			LastCheckedAt: l.LastCheckedAt, LastStatus: l.LastStatus, LastLatencyMs: l.LastLatencyMs, LastMessage: deref(l.LastMessage),
		})
	}
	out := PrivateScreen{Display: settingsFrom(row), Groups: []PrivateScreenGroup{}, Servers: []PrivateScreenServer{}}
	var statuses []string
	keys := map[int64][]int{}
	key := 0
	for _, g := range groupRows(rows) {
		group := PrivateScreenGroup{Name: g.name, Monitors: make([]PrivateScreenMonitor, len(g.monitors))}
		for i, m := range g.monitors {
			locs := locations[*m.MonitorID]
			if locs == nil {
				locs = []ScreenLocation{}
			}
			typ := deref(m.MonitorType)
			group.Monitors[i] = PrivateScreenMonitor{
				Key: key, Name: monitorName(m), Status: deref(m.MonitorStatus), StatusSince: m.MonitorStatusSince,
				Type: typ, Target: target(typ, m.MonitorConfig),
				LastCheckedAt: m.LastCheckedAt, LastLatencyMs: m.LastLatencyMs, LastMessage: deref(m.LastMessage),
				Locations: locs,
			}
			statuses = append(statuses, deref(m.MonitorStatus))
			keys[*m.MonitorID] = append(keys[*m.MonitorID], key)
			key++
		}
		out.Groups = append(out.Groups, group)
	}
	notices, err := s.notices(ctx, row, keys)
	if err != nil {
		return PrivateScreen{}, err
	}
	out.Incidents, out.Maintenance = notices.incidents, notices.maintenance
	out.Status = worsened(statuspage.OverallOf(statuses), out.Incidents)

	servers, err := s.q.ListDisplayServerStates(ctx, row.ID)
	if err != nil {
		return PrivateScreen{}, fmt.Errorf("list display servers: %w", err)
	}
	ids := make([]int64, len(servers))
	for i, srv := range servers {
		ids[i] = srv.AgentID
	}
	details, err := s.serverDetails(ctx, ids)
	if err != nil {
		return PrivateScreen{}, err
	}
	monitorRows, err := s.q.ListDisplayServerMonitors(ctx, store.ListDisplayServerMonitorsParams{
		DisplayID: row.ID, ServerType: servercheck.Type,
	})
	if err != nil {
		return PrivateScreen{}, fmt.Errorf("list display server monitors: %w", err)
	}
	monitors := map[int64][]ScreenServerMonitor{}
	for _, m := range monitorRows {
		monitors[m.AgentID] = append(monitors[m.AgentID], ScreenServerMonitor{Name: m.Name, Status: m.Status})
	}
	for i, srv := range servers {
		server := privateServer(i, srv, details)
		if of := monitors[srv.AgentID]; of != nil {
			server.Monitors = of
		}
		out.Servers = append(out.Servers, server)
	}
	return out, nil
}

// privateServer is a server of a token display: its name and status, and
// its host and metrics when details has them.
func privateServer(key int, srv store.ListDisplayServerStatesRow, details map[int64]monitor.Server) PrivateScreenServer {
	out := PrivateScreenServer{Key: key, Name: srv.AgentName, Status: srv.AgentStatus,
		Breaches: []servercheck.Breach{}, Monitors: []ScreenServerMonitor{}}
	d, ok := details[srv.AgentID]
	if !ok {
		return out
	}
	out.LastSeenAt, out.Hostname, out.OS, out.Arch, out.Latest = d.LastSeenAt, d.Hostname, d.OS, d.Arch, d.Latest
	out.Thresholds = d.Thresholds
	if d.Breaches != nil {
		out.Breaches = d.Breaches
	}
	return out
}

// serverDetails reads servers through the ServerReader, or nothing
// without one.
func (s *Service) serverDetails(ctx context.Context, ids []int64) (map[int64]monitor.Server, error) {
	if s.servers == nil || len(ids) == 0 {
		return map[int64]monitor.Server{}, nil
	}
	out, err := s.servers.ServersOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read display servers: %w", err)
	}
	return out, nil
}

// screenGroup is a group of ListDisplayMonitorStates rows with its
// monitors.
type screenGroup struct {
	name     string
	monitors []store.ListDisplayMonitorStatesRow
}

// groupRows puts the rows of ListDisplayMonitorStates together by group,
// leaving out the groups without monitors.
func groupRows(rows []store.ListDisplayMonitorStatesRow) []screenGroup {
	var out []screenGroup
	var last int64
	for _, r := range rows {
		if r.MonitorID == nil {
			continue
		}
		if len(out) == 0 || r.GroupID != last {
			out = append(out, screenGroup{name: r.GroupName})
			last = r.GroupID
		}
		out[len(out)-1].monitors = append(out[len(out)-1].monitors, r)
	}
	return out
}

func monitorName(m store.ListDisplayMonitorStatesRow) string {
	if m.DisplayName != nil {
		return *m.DisplayName
	}
	return deref(m.MonitorName)
}

// target is what a monitor checks, for a token display: an http monitor's
// URL without its user info, query or fragment, which may hold
// credentials; a tcp monitor's host:port; a ping monitor's host; a dns
// monitor's hostname; a docker monitor's container. Other types, and a
// config that doesn't parse, give "".
func target(typ string, config []byte) string {
	var c struct {
		URL       string `json:"url"`
		Host      string `json:"host"`
		Port      int    `json:"port"`
		Hostname  string `json:"hostname"`
		Container string `json:"container"`
	}
	if json.Unmarshal(config, &c) != nil {
		return ""
	}
	switch typ {
	case "http":
		u, err := url.Parse(c.URL)
		if err != nil || u.Host == "" {
			return ""
		}
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		return u.String()
	case "tcp":
		if c.Host == "" {
			return ""
		}
		return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	case "ping":
		return c.Host
	case "dns":
		return c.Hostname
	case "docker":
		return c.Container
	}
	return ""
}
