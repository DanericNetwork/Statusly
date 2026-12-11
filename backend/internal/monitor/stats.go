package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// statsRange is a window GET /api/monitors/{id}/stats answers for. Its
// totals come from the rollups of period, from the start of the bucket
// length ago; its series has one point per bucket, or per result when raw.
type statsRange struct {
	length time.Duration
	period string
	raw    bool
}

// ranges are the windows the stats offer.
var ranges = map[string]statsRange{
	"24h": {length: day, period: PeriodHour, raw: true},
	"7d":  {length: 7 * day, period: PeriodHour},
	"30d": {length: 30 * day, period: PeriodDay},
	"90d": {length: 90 * day, period: PeriodDay},
}

// defaultRange is the stats range when the request names none.
const defaultRange = "24h"

// bucketStart is the start of t's bucket of period, in UTC.
func bucketStart(t time.Time, period string) time.Time {
	if period == PeriodDay {
		return t.UTC().Truncate(day)
	}
	return t.UTC().Truncate(time.Hour)
}

// Point is one bucket of the series, or one result in a raw series. A
// result is a bucket of one check, so all four latencies are its own.
// Latencies are null when no check in the bucket measured one.
type Point struct {
	At           time.Time `json:"at"`
	Checks       int32     `json:"checks"`
	Up           int32     `json:"up"`
	LatencyAvgMs *float64  `json:"latency_avg_ms"`
	LatencyMinMs *int32    `json:"latency_min_ms"`
	LatencyMaxMs *int32    `json:"latency_max_ms"`
	LatencyP95Ms *float64  `json:"latency_p95_ms"`
}

// Stats is the answer to GET /api/monitors/{id}/stats. Uptime is a
// percentage of the checks that were up; it and the average latency are
// null without checks. Paused time has no checks, so it counts as neither
// up nor down.
type Stats struct {
	Range        string    `json:"range"`
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	Resolution   string    `json:"resolution"`
	Checks       int64     `json:"checks"`
	Up           int64     `json:"up"`
	Uptime       *float64  `json:"uptime"`
	LatencyAvgMs *float64  `json:"latency_avg_ms"`
	Series       []Point   `json:"series"`
}

// uptime is up as a percentage of checks, or nil without checks.
func uptime(up, checks int64) *float64 {
	if checks == 0 {
		return nil
	}
	p := 100 * float64(up) / float64(checks)
	return &p
}

func pointFromRollup(r store.ListCheckRollupsRow) Point {
	return Point{
		At: r.BucketStart.UTC(), Checks: r.Checks, Up: r.Up,
		LatencyAvgMs: r.LatencyAvgMs, LatencyMinMs: r.LatencyMinMs, LatencyMaxMs: r.LatencyMaxMs, LatencyP95Ms: r.LatencyP95Ms,
	}
}

func pointFromResult(r store.ListCheckResultsSinceRow) Point {
	p := Point{At: r.CheckedAt.UTC(), Checks: 1, LatencyMinMs: r.LatencyMs, LatencyMaxMs: r.LatencyMs}
	if r.Status == StatusUp {
		p.Up = 1
	}
	if r.LatencyMs != nil {
		ms := float64(*r.LatencyMs)
		p.LatencyAvgMs, p.LatencyP95Ms = &ms, &ms
	}
	return p
}

// stats reads one monitor's stats over rng, ending now.
func (s *Service) stats(ctx context.Context, id int64, name string, rng statsRange) (Stats, error) {
	now := s.now()
	from := bucketStart(now.Add(-rng.length), rng.period)
	rows, err := s.q.ListCheckRollups(ctx, store.ListCheckRollupsParams{MonitorID: id, Period: rng.period, Since: from})
	if err != nil {
		return Stats{}, fmt.Errorf("list rollups: %w", err)
	}
	st := Stats{Range: name, From: from, To: now.UTC(), Resolution: rng.period, Series: make([]Point, 0, len(rows))}
	var latencySum float64
	var latencyCount int64
	for _, row := range rows {
		st.Checks += int64(row.Checks)
		st.Up += int64(row.Up)
		if row.LatencyAvgMs != nil {
			latencySum += *row.LatencyAvgMs * float64(row.LatencyCount)
			latencyCount += int64(row.LatencyCount)
		}
		st.Series = append(st.Series, pointFromRollup(row))
	}
	st.Uptime = uptime(st.Up, st.Checks)
	if latencyCount > 0 {
		avg := latencySum / float64(latencyCount)
		st.LatencyAvgMs = &avg
	}

	if rng.raw {
		results, err := s.q.ListCheckResultsSince(ctx, store.ListCheckResultsSinceParams{MonitorID: id, Since: now.Add(-rng.length)})
		if err != nil {
			return Stats{}, fmt.Errorf("list results: %w", err)
		}
		st.Resolution = "raw"
		st.Series = make([]Point, len(results))
		for i, res := range results {
			st.Series[i] = pointFromResult(res)
		}
	}
	return st, nil
}

// serveStats answers one monitor's uptime and latency over ?range=, 24h by
// default.
func (s *Service) serveStats(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	name, rng, ok := statsRangeOf(w, r)
	if !ok {
		return
	}
	if _, err := s.q.GetMonitor(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeNotFound(w)
		return
	} else if err != nil {
		s.internalError(w, r, fmt.Errorf("get monitor: %w", err))
		return
	}
	st, err := s.stats(r.Context(), id, name, rng)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// statsRangeOf reads ?range=, defaultRange when it is empty, or answers 400
// and returns false.
func statsRangeOf(w http.ResponseWriter, r *http.Request) (string, statsRange, bool) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = defaultRange
	}
	rng, ok := ranges[name]
	if !ok {
		writeError(w, http.StatusBadRequest, apiError{
			Error:  "Check the highlighted fields.",
			Fields: map[string]string{"range": "Use 24h, 7d, 30d or 90d."},
		})
	}
	return name, rng, ok
}

// Summary is one monitor in GET /api/monitors/summary.
type Summary struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	StatusSince time.Time  `json:"status_since"`
	Uptime24h   *float64   `json:"uptime_24h"`
	Uptime30d   *float64   `json:"uptime_30d"`
	LastCheck   *LastCheck `json:"last_check"`
	UptimeBar   []Bar      `json:"uptime_bar"`
}

// LastCheck is a monitor's newest result. It is read from check_results,
// not the rollups, so a check shows as soon as it is recorded. It is null
// until the monitor has a result.
type LastCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Status    string    `json:"status"`
	LatencyMs *int32    `json:"latency_ms"`
	Message   string    `json:"message"`
}

// Bar is one hour of a summary's uptime bar, from the hourly rollups. An
// hour without a rollup, such as paused time or one before the monitor
// existed, has no checks, so every bar has all its hours.
type Bar struct {
	At     time.Time `json:"at"`
	Checks int32     `json:"checks"`
	Up     int32     `json:"up"`
}

// barHours is how many hours an uptime bar has: the current one and those
// before it.
const barHours = 24

// newBar is an uptime bar of barHours empty hours from from on.
func newBar(from time.Time) []Bar {
	bar := make([]Bar, barHours)
	for i := range bar {
		bar[i].At = from.Add(time.Duration(i) * time.Hour)
	}
	return bar
}

// serveSummary answers every monitor's status with its 24-hour and 30-day
// uptime, read in one query, as the stats of those ranges compute them,
// and its newest result and hourly uptime bar for the dashboard.
func (s *Service) serveSummary(w http.ResponseWriter, r *http.Request, _ auth.User) {
	now := s.now()
	h, d := ranges["24h"], ranges["30d"]
	rows, err := s.q.MonitorSummary(r.Context(), store.MonitorSummaryParams{
		HoursSince: bucketStart(now.Add(-h.length), h.period),
		DaysSince:  bucketStart(now.Add(-d.length), d.period),
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("monitor summary: %w", err))
		return
	}
	barFrom := bucketStart(now, PeriodHour).Add(-(barHours - 1) * time.Hour)
	hours, err := s.q.ListHourlyRollupsSince(r.Context(), barFrom)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list hourly rollups: %w", err))
		return
	}

	out := make([]Summary, len(rows))
	bars := make(map[int64][]Bar, len(rows))
	for i, row := range rows {
		out[i] = Summary{
			ID: row.ID, Name: row.Name, Status: row.Status, StatusSince: row.StatusSince,
			Uptime24h: uptime(row.HourUp, row.HourChecks),
			Uptime30d: uptime(row.DayUp, row.DayChecks),
			UptimeBar: newBar(barFrom),
		}
		if row.LastCheckedAt != nil {
			out[i].LastCheck = &LastCheck{
				CheckedAt: row.LastCheckedAt.UTC(), Status: *row.LastStatus,
				LatencyMs: row.LastLatencyMs, Message: *row.LastMessage,
			}
		}
		bars[row.ID] = out[i].UptimeBar
	}
	// A monitor created between the two queries has rollups but no row.
	for _, hour := range hours {
		bar, ok := bars[hour.MonitorID]
		at := int(hour.BucketStart.Sub(barFrom) / time.Hour)
		if !ok || at < 0 || at >= barHours {
			continue
		}
		bar[at].Checks, bar[at].Up = hour.Checks, hour.Up
	}
	writeJSON(w, http.StatusOK, map[string][]Summary{"monitors": out})
}
