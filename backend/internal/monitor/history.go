package monitor

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Page sizes of the history routes.
const (
	defaultPageSize = 25
	maxPageSize     = 100
)

// Result is one check in GET /api/monitors/{id}/results. latency_ms is null
// when the check measured none.
type Result struct {
	ID        int64     `json:"id"`
	CheckedAt time.Time `json:"checked_at"`
	Status    string    `json:"status"`
	LatencyMs *int32    `json:"latency_ms"`
	Message   string    `json:"message"`
	Source    string    `json:"source"`
}

// Outage is one stretch of down time in GET /api/monitors/{id}/outages:
// from the event that took the monitor down to the next event, whatever it
// changed to. ended_at is null while it lasts. The message is the down
// event's, the reason the check gave.
type Outage struct {
	ID        int64      `json:"id"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Message   string     `json:"message"`
}

// page is where a page of history starts and how long it is. A nil at is
// the newest page.
type page struct {
	at    *time.Time
	id    *int64
	limit int32
}

// cursor is the opaque ?before= of the page after the row at at with id:
// the time in Unix microseconds, which is Postgres's precision, and the id.
func cursor(at time.Time, id int64) string {
	return fmt.Sprintf("%d-%d", at.UnixMicro(), id)
}

// readPage reads ?before= and ?limit=, or answers 400 and returns false.
func readPage(w http.ResponseWriter, r *http.Request) (page, bool) {
	q := r.URL.Query()
	p := page{limit: defaultPageSize}
	fields := map[string]string{}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPageSize {
			fields["limit"] = fmt.Sprintf("Use a whole number from 1 to %d.", maxPageSize)
		} else {
			p.limit = int32(n) //nolint:gosec // at most maxPageSize
		}
	}
	if v := q.Get("before"); v != "" {
		micros, id, ok := strings.Cut(v, "-")
		us, err1 := strconv.ParseInt(micros, 10, 64)
		n, err2 := strconv.ParseInt(id, 10, 64)
		if !ok || err1 != nil || err2 != nil {
			fields["before"] = "Use the next value of the previous page."
		} else {
			at := time.UnixMicro(us).UTC()
			p.at, p.id = &at, &n
		}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusBadRequest, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return page{}, false
	}
	return p, true
}

// history reads the {id} and the page of a history route, and answers 404
// for an unknown monitor. It returns false once it has answered.
func (s *Service) history(w http.ResponseWriter, r *http.Request) (int64, page, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return 0, page{}, false
	}
	p, ok := readPage(w, r)
	if !ok {
		return 0, page{}, false
	}
	if _, err := s.q.GetMonitor(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		writeNotFound(w)
		return 0, page{}, false
	} else if err != nil {
		s.internalError(w, r, fmt.Errorf("get monitor: %w", err))
		return 0, page{}, false
	}
	return id, p, true
}

// serveResults answers one monitor's raw results, newest first, a page at a
// time. It reads one row more than the page to know whether another follows.
func (s *Service) serveResults(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, p, ok := s.history(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListCheckResultsPage(r.Context(), store.ListCheckResultsPageParams{
		MonitorID: id, BeforeAt: p.at, BeforeID: p.id, MaxRows: p.limit + 1,
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list results: %w", err))
		return
	}
	var next *string
	if len(rows) > int(p.limit) {
		rows = rows[:p.limit]
		last := rows[len(rows)-1]
		c := cursor(last.CheckedAt, last.ID)
		next = &c
	}
	results := make([]Result, len(rows))
	for i, row := range rows {
		results[i] = Result{
			ID: row.ID, CheckedAt: row.CheckedAt.UTC(), Status: row.Status, LatencyMs: row.LatencyMs,
			Message: row.Message, Source: row.Source,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "next": next})
}

// serveOutages answers one monitor's outages, newest first, a page at a
// time, like serveResults.
func (s *Service) serveOutages(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, p, ok := s.history(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListOutagesPage(r.Context(), store.ListOutagesPageParams{
		MonitorID: id, BeforeAt: p.at, BeforeID: p.id, MaxRows: p.limit + 1,
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list outages: %w", err))
		return
	}
	var next *string
	if len(rows) > int(p.limit) {
		rows = rows[:p.limit]
		last := rows[len(rows)-1]
		c := cursor(last.StartedAt, last.ID)
		next = &c
	}
	outages := make([]Outage, len(rows))
	for i, row := range rows {
		o := Outage{ID: row.ID, StartedAt: row.StartedAt.UTC(), Message: row.Message}
		if row.EndedAt != nil {
			end := row.EndedAt.UTC()
			o.EndedAt = &end
		}
		outages[i] = o
	}
	writeJSON(w, http.StatusOK, map[string]any{"outages": outages, "next": next})
}
