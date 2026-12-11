package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Server metrics: a server monitor's agent sends a sample of its host's
// health with every result (servercheck.Metrics). The master keeps it in
// server_metrics next to the result, rolls it up with the results and
// prunes it with them, and serves it at GET /api/monitors/{id}/server-metrics.

// storeServerMetrics stores the sample raw a server monitor's agent sent
// with the result checked at at, in q's transaction. A sample that doesn't
// pass servercheck.ParseMetrics is skipped with a warning: the result
// still counts, only the sample is lost.
func (s *Service) storeServerMetrics(ctx context.Context, q *store.Queries, monitorID, agentID int64, at time.Time, raw json.RawMessage) error {
	m, err := servercheck.ParseMetrics(raw)
	rx, tx := m.Traffic()
	if err == nil && (math.IsInf(rx, 0) || math.IsInf(tx, 0)) {
		// Each rate is finite, but their sum isn't: nothing could read it.
		err = errors.New("server metrics: the network traffic adds up past what a number holds")
	}
	if err != nil {
		s.log.WarnContext(ctx, "skipped the server metrics of a result", "monitor_id", monitorID, "agent_id", agentID, "error", err)
		return nil
	}
	disks, interfaces := m.Disks, m.Interfaces
	if disks == nil {
		disks = []servercheck.Disk{}
	}
	if interfaces == nil {
		interfaces = []servercheck.Interface{}
	}
	disksJSON, err := json.Marshal(disks)
	if err != nil {
		return err
	}
	interfacesJSON, err := json.Marshal(interfaces)
	if err != nil {
		return err
	}
	var diskPercent *float64
	if p, ok := m.DiskPercent(); ok {
		diskPercent = &p
	}
	return q.InsertServerMetrics(ctx, store.InsertServerMetricsParams{
		MonitorID: monitorID, CheckedAt: at,
		CpuPercent: m.CPUPercent, Load1: m.Load1, Load5: m.Load5, Load15: m.Load15,
		MemoryUsedBytes: m.MemoryUsedBytes, MemoryTotalBytes: m.MemoryTotalBytes,
		SwapUsedBytes: m.SwapUsedBytes, SwapTotalBytes: m.SwapTotalBytes,
		DiskUsedPercent: diskPercent, NetRxBytesPerSecond: rx, NetTxBytesPerSecond: tx,
		UptimeSeconds: m.UptimeSeconds, Os: m.OS, Kernel: m.Kernel,
		Disks: disksJSON, Interfaces: interfacesJSON,
	})
}

// ServerMetrics is the answer to GET /api/monitors/{id}/server-metrics.
// Latest is the newest sample, whatever the range, or null before the
// first. Series is every sample of the range (resolution raw) or one
// point per rollup bucket (hour or day), like the stats.
type ServerMetrics struct {
	Range      string        `json:"range"`
	From       time.Time     `json:"from"`
	To         time.Time     `json:"to"`
	Resolution string        `json:"resolution"`
	Latest     *ServerSample `json:"latest"`
	Series     []ServerPoint `json:"series"`
}

// ServerSample is one sample with everything the agent sent.
type ServerSample struct {
	CheckedAt        time.Time               `json:"checked_at"`
	CPUPercent       float64                 `json:"cpu_percent"`
	Load1            float64                 `json:"load1"`
	Load5            float64                 `json:"load5"`
	Load15           float64                 `json:"load15"`
	MemoryUsedBytes  int64                   `json:"memory_used_bytes"`
	MemoryTotalBytes int64                   `json:"memory_total_bytes"`
	SwapUsedBytes    int64                   `json:"swap_used_bytes"`
	SwapTotalBytes   int64                   `json:"swap_total_bytes"`
	UptimeSeconds    int64                   `json:"uptime_seconds"`
	OS               string                  `json:"os"`
	Kernel           string                  `json:"kernel"`
	Disks            []ServerDisk            `json:"disks"`
	Interfaces       []servercheck.Interface `json:"interfaces"`
}

// ServerDisk is a disk of a sample with how full it is, the way df counts
// it (servercheck.Disk.UsedPercent).
type ServerDisk struct {
	servercheck.Disk
	UsedPercent float64 `json:"used_percent"`
}

// ServerPoint is one bucket of the series, or one sample in a raw series.
// In a bucket the values are averages over its samples, except
// CPUPercentMax, the highest CPU, and DiskUsedPercent, the fullest disk at
// its fullest; the byte values are averages too, so they need not be
// whole. DiskUsedPercent is null when no sample had disks. A sample is a
// bucket of one, so its CPUPercentMax is its CPUPercent.
type ServerPoint struct {
	At                  time.Time `json:"at"`
	Samples             int32     `json:"samples"`
	CPUPercent          float64   `json:"cpu_percent"`
	CPUPercentMax       float64   `json:"cpu_percent_max"`
	Load1               float64   `json:"load1"`
	MemoryUsedBytes     float64   `json:"memory_used_bytes"`
	MemoryTotalBytes    float64   `json:"memory_total_bytes"`
	SwapUsedBytes       float64   `json:"swap_used_bytes"`
	SwapTotalBytes      float64   `json:"swap_total_bytes"`
	DiskUsedPercent     *float64  `json:"disk_used_percent"`
	NetRxBytesPerSecond float64   `json:"net_rx_bytes_per_second"`
	NetTxBytesPerSecond float64   `json:"net_tx_bytes_per_second"`
}

func serverPointFromRollup(r store.ListServerMetricRollupsRow) ServerPoint {
	return ServerPoint{
		At: r.BucketStart.UTC(), Samples: r.Samples, CPUPercent: r.CpuAvg, CPUPercentMax: r.CpuMax, Load1: r.Load1Avg,
		MemoryUsedBytes: r.MemoryUsedAvg, MemoryTotalBytes: float64(r.MemoryTotalBytes),
		SwapUsedBytes: r.SwapUsedAvg, SwapTotalBytes: float64(r.SwapTotalBytes),
		DiskUsedPercent: r.DiskUsedPercentMax, NetRxBytesPerSecond: r.NetRxAvg, NetTxBytesPerSecond: r.NetTxAvg,
	}
}

func serverPointFromSample(r store.ListServerMetricsSinceRow) ServerPoint {
	return ServerPoint{
		At: r.CheckedAt.UTC(), Samples: 1, CPUPercent: r.CpuPercent, CPUPercentMax: r.CpuPercent, Load1: r.Load1,
		MemoryUsedBytes: float64(r.MemoryUsedBytes), MemoryTotalBytes: float64(r.MemoryTotalBytes),
		SwapUsedBytes: float64(r.SwapUsedBytes), SwapTotalBytes: float64(r.SwapTotalBytes),
		DiskUsedPercent: r.DiskUsedPercent, NetRxBytesPerSecond: r.NetRxBytesPerSecond, NetTxBytesPerSecond: r.NetTxBytesPerSecond,
	}
}

// serverSampleFrom reads a stored sample back.
func serverSampleFrom(row store.ServerMetric) (ServerSample, error) {
	var disks []servercheck.Disk
	if err := json.Unmarshal(row.Disks, &disks); err != nil {
		return ServerSample{}, fmt.Errorf("stored disks: %w", err)
	}
	interfaces := []servercheck.Interface{}
	if err := json.Unmarshal(row.Interfaces, &interfaces); err != nil {
		return ServerSample{}, fmt.Errorf("stored interfaces: %w", err)
	}
	out := ServerSample{
		CheckedAt: row.CheckedAt.UTC(), CPUPercent: row.CpuPercent, Load1: row.Load1, Load5: row.Load5, Load15: row.Load15,
		MemoryUsedBytes: row.MemoryUsedBytes, MemoryTotalBytes: row.MemoryTotalBytes,
		SwapUsedBytes: row.SwapUsedBytes, SwapTotalBytes: row.SwapTotalBytes,
		UptimeSeconds: row.UptimeSeconds, OS: row.Os, Kernel: row.Kernel,
		Disks: make([]ServerDisk, len(disks)), Interfaces: interfaces,
	}
	for i, d := range disks {
		out.Disks[i] = ServerDisk{Disk: d, UsedPercent: d.UsedPercent()}
	}
	return out, nil
}

// serverMetrics reads one monitor's server metrics over rng, ending now.
func (s *Service) serverMetrics(ctx context.Context, id int64, name string, rng statsRange) (ServerMetrics, error) {
	now := s.now()
	from := bucketStart(now.Add(-rng.length), rng.period)
	out := ServerMetrics{Range: name, From: from, To: now.UTC(), Resolution: rng.period}

	latest, err := s.q.LatestServerMetrics(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return ServerMetrics{}, fmt.Errorf("latest server metrics: %w", err)
	default:
		sample, err := serverSampleFrom(latest)
		if err != nil {
			return ServerMetrics{}, err
		}
		out.Latest = &sample
	}

	if rng.raw {
		rows, err := s.q.ListServerMetricsSince(ctx, store.ListServerMetricsSinceParams{MonitorID: id, Since: now.Add(-rng.length)})
		if err != nil {
			return ServerMetrics{}, fmt.Errorf("list server metrics: %w", err)
		}
		out.Resolution = "raw"
		out.Series = make([]ServerPoint, len(rows))
		for i, row := range rows {
			out.Series[i] = serverPointFromSample(row)
		}
		return out, nil
	}
	rows, err := s.q.ListServerMetricRollups(ctx, store.ListServerMetricRollupsParams{MonitorID: id, Period: rng.period, Since: from})
	if err != nil {
		return ServerMetrics{}, fmt.Errorf("list server metric rollups: %w", err)
	}
	out.Series = make([]ServerPoint, len(rows))
	for i, row := range rows {
		out.Series[i] = serverPointFromRollup(row)
	}
	return out, nil
}

// serveServerMetrics answers a server monitor's metrics over ?range=, 24h
// by default. Another type of monitor has none: 404.
func (s *Service) serveServerMetrics(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	name, rng, ok := statsRangeOf(w, r)
	if !ok {
		return
	}
	m, err := s.q.GetMonitor(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeNotFound(w)
		return
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("get monitor: %w", err))
		return
	}
	if m.Type != servercheck.Type {
		writeError(w, http.StatusNotFound, apiError{Error: "This monitor has no server metrics."})
		return
	}
	out, err := s.serverMetrics(r.Context(), id, name, rng)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
