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
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Page sizes of the history routes.
const (
	defaultPageSize = 25
	maxPageSize     = 100
)

// Result is one check in GET /api/monitors/{id}/results. latency_ms is null
// when the check measured none. maintenance is set on a check that ran
// while its monitor was in maintenance, which doesn't count toward uptime.
type Result struct {
	ID          int64     `json:"id"`
	CheckedAt   time.Time `json:"checked_at"`
	Status      string    `json:"status"`
	LatencyMs   *int32    `json:"latency_ms"`
	Message     string    `json:"message"`
	Source      string    `json:"source"`
	Maintenance bool      `json:"maintenance"`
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

// Delivery is one notification in GET /api/monitors/{id}/notifications:
// an event of the monitor sent to one channel. Status is pending, retrying,
// sent or failed (given up on); last_error is the latest failed try's.
type Delivery struct {
	ID            int64           `json:"id"`
	Event         string          `json:"event"`
	Channel       DeliveryChannel `json:"channel"`
	Status        string          `json:"status"`
	Attempts      int32           `json:"attempts"`
	CreatedAt     time.Time       `json:"created_at"`
	SentAt        *time.Time      `json:"sent_at"`
	NextAttemptAt *time.Time      `json:"next_attempt_at"`
	LastError     *string         `json:"last_error"`
}

// DeliveryChannel names the channel of a Delivery.
type DeliveryChannel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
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
// time; with ?location=, only that location's. It reads one row more than
// the page to know whether another follows.
func (s *Service) serveResults(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, p, ok := s.history(w, r)
	if !ok {
		return
	}
	var source *string
	if l := r.URL.Query().Get("location"); l != "" {
		source = &l
	}
	rows, err := s.q.ListCheckResultsPage(r.Context(), store.ListCheckResultsPageParams{
		MonitorID: id, Source: source, BeforeAt: p.at, BeforeID: p.id, MaxRows: p.limit + 1,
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
			Message: row.Message, Source: row.Source, Maintenance: row.Maintenance,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "next": next})
}

// LocationState is one location in GET /api/monitors/{id}/locations: its
// state, failed checks in a row, whether it counts toward the monitor's
// rule (an offline agent doesn't), and its newest result, null until it
// has one.
type LocationState struct {
	Location  string     `json:"location"`
	Status    string     `json:"status"`
	Failures  int32      `json:"failures"`
	Counts    bool       `json:"counts"`
	LastCheck *LastCheck `json:"last_check"`
}

// serveLocations answers where one monitor runs from, each location with
// its state: master first, then the agents by id.
func (s *Service) serveLocations(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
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
	rows, err := s.q.ListMonitorLocationStatus(r.Context(), id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitor locations: %w", err))
		return
	}
	out := make([]LocationState, len(rows))
	for i, row := range rows {
		out[i] = LocationState{Location: row.Location, Status: row.Status, Failures: row.Failures, Counts: !row.Offline}
		if row.LastCheckedAt != nil {
			out[i].LastCheck = &LastCheck{
				CheckedAt: row.LastCheckedAt.UTC(), Status: *row.LastStatus,
				LatencyMs: row.LastLatencyMs, Message: *row.LastMessage,
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string][]LocationState{"locations": out})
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

// serveNotifications answers the notifications of one monitor's events,
// newest first, a page at a time, like serveResults.
func (s *Service) serveNotifications(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, p, ok := s.history(w, r)
	if !ok {
		return
	}
	rows, err := s.q.ListMonitorNotificationsPage(r.Context(), store.ListMonitorNotificationsPageParams{
		MonitorID: id, BeforeAt: p.at, BeforeID: p.id, MaxRows: p.limit + 1,
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list notifications: %w", err))
		return
	}
	var next *string
	if len(rows) > int(p.limit) {
		rows = rows[:p.limit]
		last := rows[len(rows)-1]
		c := cursor(last.CreatedAt, last.ID)
		next = &c
	}
	deliveries := make([]Delivery, len(rows))
	for i, row := range rows {
		deliveries[i] = Delivery{
			ID:            row.ID,
			Event:         row.Event,
			Channel:       DeliveryChannel{ID: row.ChannelID, Name: row.ChannelName, Type: row.ChannelType},
			Status:        notification.Status(row.Attempts, row.NextAttemptAt, row.SentAt),
			Attempts:      row.Attempts,
			CreatedAt:     row.CreatedAt.UTC(),
			SentAt:        utc(row.SentAt),
			NextAttemptAt: utc(row.NextAttemptAt),
			LastError:     row.LastError,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": deliveries, "next": next})
}

// utc returns t in UTC, or nil.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
