package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Servers: every agent runs on a server, and the agent's server monitor
// (at most one, check.OnePerAgent) reports that server's health. The
// /api/servers routes show each agent as a server with its newest sample,
// the thresholds of its server monitor and which of them the sample is
// past, and its history per range. An agent without a server monitor is a
// server without metrics. A server monitor that runs on the master (its
// agent was revoked) belongs to no server; its monitor page still shows its
// metrics.

// serverRanges are the windows the server charts offer. 1h and 24h are
// every sample; 7d and 30d are hourly rollups, so 30 days of a sample a
// minute is 720 points rather than 43,200.
var serverRanges = map[string]statsRange{
	"1h":  {length: time.Hour, period: PeriodHour, raw: true},
	"24h": {length: day, period: PeriodHour, raw: true},
	"7d":  {length: 7 * day, period: PeriodHour},
	"30d": {length: 30 * day, period: PeriodHour},
}

// Server is an agent's server as the API shows it. Monitor, Thresholds and
// Latest are null without a server monitor, Latest also before its first
// sample. Breaches are the thresholds Latest is past.
type Server struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	Hostname   string     `json:"hostname"`
	OS         string     `json:"os"`
	Arch       string     `json:"arch"`
	Version    string     `json:"version"`
	// HostMonitorID and HostStatus are the monitor that checks the agent's
	// host from outside and its status, nil when it has none; HostProbe is
	// what that check answered since the agent went offline ("pending",
	// "reachable", "unreachable", "unknown"), "" while it is online.
	HostMonitorID *int64               `json:"host_monitor_id"`
	HostStatus    *string              `json:"host_status"`
	HostProbe     string               `json:"host_probe"`
	Monitor       *ServerMonitor       `json:"monitor"`
	Thresholds    *ServerThresholds    `json:"thresholds"`
	Latest        *ServerSample        `json:"latest"`
	Breaches      []servercheck.Breach `json:"breaches"`
}

// ServerMonitor is the server monitor that reports a server.
type ServerMonitor struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Status          string    `json:"status"`
	StatusSince     time.Time `json:"status_since"`
	IntervalSeconds int32     `json:"interval_seconds"`
}

// ServerThresholds are a server monitor's thresholds with the defaults
// filled in; one that is off (0, or its metric's alert action is off) is
// null. DiskPercent applies to every mount without an entry in Disks.
type ServerThresholds struct {
	CPUPercent    *float64         `json:"cpu_percent"`
	MemoryPercent *float64         `json:"memory_percent"`
	SwapPercent   *float64         `json:"swap_percent"`
	DiskPercent   *float64         `json:"disk_percent"`
	Load          *float64         `json:"load"`
	Disks         []MountThreshold `json:"disks"`
}

// MountThreshold is the threshold of one mount; null ignores the mount.
type MountThreshold struct {
	Mount   string   `json:"mount"`
	Percent *float64 `json:"percent"`
}

func thresholdsFrom(cfg servercheck.Config) *ServerThresholds {
	// threshold is a metric's threshold v, or nil when it is off.
	threshold := func(metric string, v float64) *float64 {
		if v <= 0 || cfg.Alert(metric).Action == servercheck.ActionOff {
			return nil
		}
		return &v
	}
	t := &ServerThresholds{
		CPUPercent:    threshold(servercheck.MetricCPU, *cfg.CPUPercent),
		MemoryPercent: threshold(servercheck.MetricMemory, *cfg.MemoryPercent),
		SwapPercent:   threshold(servercheck.MetricSwap, *cfg.SwapPercent),
		DiskPercent:   threshold(servercheck.MetricDisk, *cfg.DiskPercent),
		Load:          threshold(servercheck.MetricLoad, *cfg.Load),
		Disks:         make([]MountThreshold, len(cfg.Disks)),
	}
	for i, d := range cfg.Disks {
		t.Disks[i] = MountThreshold{Mount: d.Mount, Percent: threshold(servercheck.MetricDisk, *d.Percent)}
	}
	return t
}

// serverMonitorRow is a server monitor with where it runs, as both
// queries read it.
type serverMonitorRow = store.ListServerMonitorsOnAgentsRow

// server puts an agent and its server monitor, if any, together with the
// monitor's newest sample.
func (s *Service) server(ctx context.Context, agent store.ListServerAgentsRow, m *serverMonitorRow) (Server, error) {
	out := Server{
		ID: agent.ID, Name: agent.Name, Status: agent.Status, LastSeenAt: agent.LastSeenAt,
		Hostname: agent.Hostname, OS: agent.Os, Arch: agent.Arch, Version: agent.Version,
		HostMonitorID: agent.HostMonitorID, HostStatus: agent.HostStatus, HostProbe: agent.HostProbe,
		Breaches: []servercheck.Breach{},
	}
	if m == nil {
		return out, nil
	}
	out.Monitor = &ServerMonitor{ID: m.ID, Name: m.Name, Status: m.Status, StatusSince: m.StatusSince, IntervalSeconds: m.IntervalSeconds}
	// The config was checked when it was saved, so this fails only for a
	// config an older version stored; the server then shows no thresholds.
	cfg, cfgErr := servercheck.ParseConfig(m.Config)
	if cfgErr != nil {
		s.log.WarnContext(ctx, "server monitor config doesn't parse", "monitor_id", m.ID, "error", cfgErr)
	} else {
		out.Thresholds = thresholdsFrom(cfg)
	}
	at, metrics, ok, err := s.latestServerSample(ctx, m.ID)
	if err != nil || !ok {
		return out, err
	}
	sample := serverSampleFrom(at, metrics)
	out.Latest = &sample
	if cfgErr == nil {
		out.Breaches = servercheck.Breaches(cfg, metrics)
	}
	return out, nil
}

func (s *Service) serveServers(w http.ResponseWriter, r *http.Request, _ auth.User) {
	servers, err := s.servers(r.Context(), nil)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]Server{"servers": servers})
}

// ServersOf returns the servers of the agents ids as GET /api/servers shows
// them, by agent id; an id without an agent is left out. Displays use it.
func (s *Service) ServersOf(ctx context.Context, ids []int64) (map[int64]Server, error) {
	out := map[int64]Server{}
	if len(ids) == 0 {
		return out, nil
	}
	servers, err := s.servers(ctx, func(id int64) bool { return slices.Contains(ids, id) })
	if err != nil {
		return nil, err
	}
	for _, srv := range servers {
		out[srv.ID] = srv
	}
	return out, nil
}

// servers returns every server, or those whose agent id keep says to.
func (s *Service) servers(ctx context.Context, keep func(int64) bool) ([]Server, error) {
	agents, err := s.q.ListServerAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	monitors, err := s.q.ListServerMonitorsOnAgents(ctx, servercheck.Type)
	if err != nil {
		return nil, fmt.Errorf("list server monitors: %w", err)
	}
	byAgent := map[int64]*serverMonitorRow{}
	for i := range monitors {
		// The oldest one wins, should an agent have two.
		if id, ok := agentOf(monitors[i].Location); ok && byAgent[id] == nil {
			byAgent[id] = &monitors[i]
		}
	}
	servers := make([]Server, 0, len(agents))
	for _, a := range agents {
		if keep != nil && !keep(a.ID) {
			continue
		}
		srv, err := s.server(ctx, a, byAgent[a.ID])
		if err != nil {
			return nil, err
		}
		servers = append(servers, srv)
	}
	return servers, nil
}

// lookUpServer reads the {id} agent and its server monitor (nil without
// one), or answers 404 and returns false.
func (s *Service) lookUpServer(w http.ResponseWriter, r *http.Request) (store.ListServerAgentsRow, *serverMonitorRow, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeServerNotFound(w)
		return store.ListServerAgentsRow{}, nil, false
	}
	agent, err := s.q.GetServerAgent(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeServerNotFound(w)
		return store.ListServerAgentsRow{}, nil, false
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("get agent: %w", err))
		return store.ListServerAgentsRow{}, nil, false
	}
	m, err := s.q.GetServerMonitorOnAgent(r.Context(), store.GetServerMonitorOnAgentParams{
		Type: servercheck.Type, Location: AgentLocation(id),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return store.ListServerAgentsRow(agent), nil, true
	case err != nil:
		s.internalError(w, r, fmt.Errorf("get server monitor: %w", err))
		return store.ListServerAgentsRow{}, nil, false
	}
	row := serverMonitorRow(m)
	return store.ListServerAgentsRow(agent), &row, true
}

func writeServerNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This server doesn't exist."})
}

func (s *Service) serveServer(w http.ResponseWriter, r *http.Request, _ auth.User) {
	agent, m, ok := s.lookUpServer(w, r)
	if !ok {
		return
	}
	out, err := s.server(r.Context(), agent, m)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]Server{"server": out})
}

// ServerHistory is the answer to GET /api/servers/{id}/metrics: the series
// of the whole server, and one per mount and per network interface, over
// the range. A raw point is one sample; an hourly one a bucket.
type ServerHistory struct {
	Range      string            `json:"range"`
	From       time.Time         `json:"from"`
	To         time.Time         `json:"to"`
	Resolution string            `json:"resolution"`
	Series     []ServerPoint     `json:"series"`
	Disks      []MountSeries     `json:"disks"`
	Interfaces []InterfaceSeries `json:"interfaces"`
}

// MountSeries is one mount over the range, oldest first.
type MountSeries struct {
	Mount  string       `json:"mount"`
	Points []MountPoint `json:"points"`
}

// MountPoint is how full a mount was: in a bucket on average and at its
// fullest, in a sample both the same.
type MountPoint struct {
	At             time.Time `json:"at"`
	UsedPercent    float64   `json:"used_percent"`
	UsedPercentMax float64   `json:"used_percent_max"`
}

// InterfaceSeries is one network interface over the range, oldest first.
type InterfaceSeries struct {
	Name   string           `json:"name"`
	Points []InterfacePoint `json:"points"`
}

// InterfacePoint is an interface's traffic: in a bucket the average rates.
type InterfacePoint struct {
	At               time.Time `json:"at"`
	RxBytesPerSecond float64   `json:"rx_bytes_per_second"`
	TxBytesPerSecond float64   `json:"tx_bytes_per_second"`
}

// serverHistory reads one server monitor's history over rng, ending now.
func (s *Service) serverHistory(ctx context.Context, id int64, name string, rng statsRange) (ServerHistory, error) {
	now := s.now()
	from := rangeStart(now, rng)
	out := ServerHistory{Range: name, From: from, To: now.UTC(), Resolution: resolution(rng)}
	var err error
	if out.Series, err = s.serverSeries(ctx, id, rng, from); err != nil {
		return ServerHistory{}, err
	}
	if rng.raw {
		out.Disks, out.Interfaces, err = s.rawServerDetails(ctx, id, from)
	} else {
		// Every non-raw server range is hourly (serverRanges).
		out.Disks, out.Interfaces, err = s.serverDetailRollups(ctx, id, from)
	}
	if err != nil {
		return ServerHistory{}, err
	}
	return out, nil
}

// rawServerDetails splits every sample after from into a series per mount
// and per interface, each by name.
func (s *Service) rawServerDetails(ctx context.Context, id int64, from time.Time) ([]MountSeries, []InterfaceSeries, error) {
	rows, err := s.q.ListServerMetricDetailsSince(ctx, store.ListServerMetricDetailsSinceParams{MonitorID: id, Since: from})
	if err != nil {
		return nil, nil, fmt.Errorf("list server metric details: %w", err)
	}
	mounts := map[string][]MountPoint{}
	interfaces := map[string][]InterfacePoint{}
	for _, row := range rows {
		var disks []servercheck.Disk
		if err := json.Unmarshal(row.Disks, &disks); err != nil {
			return nil, nil, fmt.Errorf("stored disks: %w", err)
		}
		var nics []servercheck.Interface
		if err := json.Unmarshal(row.Interfaces, &nics); err != nil {
			return nil, nil, fmt.Errorf("stored interfaces: %w", err)
		}
		at := row.CheckedAt.UTC()
		for _, d := range disks {
			p := d.UsedPercent()
			mounts[d.Mount] = append(mounts[d.Mount], MountPoint{At: at, UsedPercent: p, UsedPercentMax: p})
		}
		for _, n := range nics {
			interfaces[n.Name] = append(interfaces[n.Name], InterfacePoint{At: at, RxBytesPerSecond: n.RxBytesPerSecond, TxBytesPerSecond: n.TxBytesPerSecond})
		}
	}
	disks := make([]MountSeries, 0, len(mounts))
	for mount, points := range mounts {
		disks = append(disks, MountSeries{Mount: mount, Points: points})
	}
	slices.SortFunc(disks, func(a, b MountSeries) int { return strings.Compare(a.Mount, b.Mount) })
	nics := make([]InterfaceSeries, 0, len(interfaces))
	for name, points := range interfaces {
		nics = append(nics, InterfaceSeries{Name: name, Points: points})
	}
	slices.SortFunc(nics, func(a, b InterfaceSeries) int { return strings.Compare(a.Name, b.Name) })
	return disks, nics, nil
}

// serverDetailRollups reads the hourly buckets from from on per mount and
// per interface. The queries sort by name, then time.
func (s *Service) serverDetailRollups(ctx context.Context, id int64, from time.Time) ([]MountSeries, []InterfaceSeries, error) {
	diskRows, err := s.q.ListServerDiskRollups(ctx, store.ListServerDiskRollupsParams{MonitorID: id, Since: from})
	if err != nil {
		return nil, nil, fmt.Errorf("list server disk rollups: %w", err)
	}
	disks := []MountSeries{}
	for _, r := range diskRows {
		if len(disks) == 0 || disks[len(disks)-1].Mount != r.Mount {
			disks = append(disks, MountSeries{Mount: r.Mount})
		}
		last := &disks[len(disks)-1]
		last.Points = append(last.Points, MountPoint{At: r.BucketStart.UTC(), UsedPercent: r.UsedPercentAvg, UsedPercentMax: r.UsedPercentMax})
	}
	nicRows, err := s.q.ListServerInterfaceRollups(ctx, store.ListServerInterfaceRollupsParams{MonitorID: id, Since: from})
	if err != nil {
		return nil, nil, fmt.Errorf("list server interface rollups: %w", err)
	}
	nics := []InterfaceSeries{}
	for _, r := range nicRows {
		if len(nics) == 0 || nics[len(nics)-1].Name != r.Name {
			nics = append(nics, InterfaceSeries{Name: r.Name})
		}
		last := &nics[len(nics)-1]
		last.Points = append(last.Points, InterfacePoint{At: r.BucketStart.UTC(), RxBytesPerSecond: r.RxAvg, TxBytesPerSecond: r.TxAvg})
	}
	return disks, nics, nil
}

// serveServerHistory answers a server's history over ?range=, 24h by
// default. A server without a server monitor has none: 404 with code
// no_monitor.
func (s *Service) serveServerHistory(w http.ResponseWriter, r *http.Request, _ auth.User) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = defaultRange
	}
	rng, ok := serverRanges[name]
	if !ok {
		writeError(w, http.StatusBadRequest, apiError{
			Error:  "Check the highlighted fields.",
			Fields: map[string]string{"range": "Use 1h, 24h, 7d or 30d."},
		})
		return
	}
	_, m, ok := s.lookUpServer(w, r)
	if !ok {
		return
	}
	if m == nil {
		writeError(w, http.StatusNotFound, apiError{Error: "This server has no server monitor.", Code: "no_monitor"})
		return
	}
	out, err := s.serverHistory(r.Context(), m.ID, name, rng)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
