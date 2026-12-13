// Package incident owns incidents: what visitors are told during an outage,
// with a title, an impact, the monitors it affects, the status pages that
// show it and a timeline of updates. It serves the routes under
// /api/incidents.
//
// People write incidents by hand. Statusly never opens one on its own: a
// monitor that goes down stays a monitor event until someone opens an
// incident for it.
//
// An incident's status is the status of its newest update, so posting an
// update with status resolved resolves it, and a later update reopens it.
// The timeline is the record; there is no other way to change the status.
//
// The instance is shared: every signed-in user sees and changes every
// incident, as with monitors and status pages, so the handlers check no
// ownership.
package incident

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Limits.
const (
	MaxTitleLength   = 200
	MaxMessageLength = 10000
	MaxMonitors      = 200
	MaxStatusPages   = 200
)

// futureSlack is how far in the future a start time may lie, so a browser
// whose clock runs a little ahead can still send "now".
const futureSlack = time.Minute

// Impacts are how badly an incident affects visitors, the mildest first.
var Impacts = []string{"none", "minor", "major", "critical"}

// Statuses are the stages of an incident, in their usual order.
var Statuses = []string{"investigating", "identified", "monitoring", "resolved"}

// StatusResolved ends an incident.
const StatusResolved = "resolved"

// Service serves the incident routes.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	log  *slog.Logger
	now  func() time.Time
}

// New returns a Service backed by pool. logger defaults to slog.Default().
func New(pool *pgxpool.Pool, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{pool: pool, q: store.New(pool), log: logger.With("area", "incident"), now: time.Now}
}

// Incident is an incident as the API lists it.
type Incident struct {
	ID          int64      `json:"id"`
	Title       string     `json:"title"`
	Impact      string     `json:"impact"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	ResolvedAt  *time.Time `json:"resolved_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Monitors    []Monitor  `json:"monitors"`
	StatusPages []Page     `json:"status_pages"`
}

// Detail is one incident with its timeline, oldest update first.
type Detail struct {
	Incident
	Updates []Update `json:"updates"`
}

// Monitor is a monitor an incident affects.
type Monitor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Page is a status page that shows an incident.
type Page struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Slug  string `json:"slug"`
}

// Update is one entry of an incident's timeline. Message is Markdown.
// Author is nil once the account that wrote it is gone.
type Update struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	Author    *Author   `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Author is who wrote an update.
type Author struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

// input is the body of POST and PATCH /api/incidents. A missing field
// keeps its current value (PATCH) or gets its default (POST). status and
// message are the first update, so only POST takes them.
type input struct {
	Title         *string  `json:"title"`
	Impact        *string  `json:"impact"`
	StartedAt     *string  `json:"started_at"`
	MonitorIDs    *[]int64 `json:"monitor_ids"`
	StatusPageIDs *[]int64 `json:"status_page_ids"`
	Status        *string  `json:"status"`
	Message       *string  `json:"message"`
}

// updateInput is the body of POST and PATCH …/updates.
type updateInput struct {
	Status  *string `json:"status"`
	Message *string `json:"message"`
}

// values are an incident's editable fields. startedAt is kept as sent
// until it is checked.
type values struct {
	title      string
	impact     string
	startedAt  string
	monitorIDs []int64
	pageIDs    []int64
}

// apply copies the fields in sets onto v, trimmed, and the ids without
// repeats.
func (v *values) apply(in input) {
	if in.Title != nil {
		v.title = strings.TrimSpace(*in.Title)
	}
	if in.Impact != nil {
		v.impact = strings.TrimSpace(*in.Impact)
	}
	if in.StartedAt != nil {
		v.startedAt = strings.TrimSpace(*in.StartedAt)
	}
	if in.MonitorIDs != nil {
		v.monitorIDs = unique(*in.MonitorIDs)
	}
	if in.StatusPageIDs != nil {
		v.pageIDs = unique(*in.StatusPageIDs)
	}
}

// unique returns ids sorted, without repeats, never nil.
func unique(ids []int64) []int64 {
	out := append([]int64{}, ids...)
	slices.Sort(out)
	return slices.Compact(out)
}

// validate returns what is wrong with v per field, or nil, and the start
// time. Whether the monitors and status pages exist is checked on save.
func validate(v values, now time.Time) (time.Time, map[string]string) {
	fields := map[string]string{}
	checkText(fields, "title", v.title, MaxTitleLength, "Enter a title.")
	if !slices.Contains(Impacts, v.impact) {
		fields["impact"] = "Choose one of: " + strings.Join(Impacts, ", ") + "."
	}
	started, err := time.Parse(time.RFC3339Nano, v.startedAt)
	switch {
	case err != nil:
		fields["started_at"] = "Use a date and time such as 2026-01-31T14:00:00Z."
	case started.After(now.Add(futureSlack)):
		fields["started_at"] = "Choose a time that isn't in the future."
	}
	if len(v.monitorIDs) > MaxMonitors {
		fields["monitor_ids"] = "Choose at most " + strconv.Itoa(MaxMonitors) + " monitors."
	}
	if len(v.pageIDs) > MaxStatusPages {
		fields["status_page_ids"] = "Choose at most " + strconv.Itoa(MaxStatusPages) + " status pages."
	}
	if len(fields) == 0 {
		return started, nil
	}
	return started, fields
}

// validateUpdate checks an update's status and message into fields.
func validateUpdate(fields map[string]string, status, message string) {
	if !slices.Contains(Statuses, status) {
		fields["status"] = "Choose one of: " + strings.Join(Statuses, ", ") + "."
	}
	checkText(fields, "message", message, MaxMessageLength, "Enter a message.")
}

// checkText checks a text's length. With required set, an empty text is
// refused with that message.
func checkText(fields map[string]string, field, text string, limit int, required string) {
	switch n := utf8.RuneCountInString(text); {
	case n == 0 && required != "":
		fields[field] = required
	case n > limit:
		fields[field] = "Use at most " + strconv.Itoa(limit) + " characters."
	}
}

// trimmed returns *s trimmed, or fallback when s is nil.
func trimmed(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return strings.TrimSpace(*s)
}

var (
	// errNotFound means the incident in the URL doesn't exist.
	errNotFound = errors.New("incident: not found")
	// errUpdateNotFound means the update in the URL doesn't exist on the
	// incident in the URL.
	errUpdateNotFound = errors.New("incident: update not found")
	// errLastUpdate refuses to delete an incident's only update: an
	// incident always has one, as its status comes from it.
	errLastUpdate = errors.New("incident: last update")
)

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "incident: invalid" }

// inTx runs f in a transaction. Every incident write runs in one, and
// tells the open display streams on commit (NotifyIncidentsChanged).
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := f(q); err != nil {
			return err
		}
		return q.NotifyIncidentsChanged(ctx)
	})
}

// lock reads an incident and locks it until the transaction ends.
func lock(ctx context.Context, q *store.Queries, id int64) (store.Incident, error) {
	row, err := q.GetIncidentForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// list returns every incident with its monitors and status pages.
func (s *Service) list(ctx context.Context) ([]Incident, error) {
	rows, err := s.q.ListIncidents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	return withLinks(ctx, s.q, rows)
}

// withLinks turns stored incidents into the API's, with their monitors and
// status pages.
func withLinks(ctx context.Context, q *store.Queries, rows []store.Incident) ([]Incident, error) {
	ids := make([]int64, len(rows))
	byID := make(map[int64]*Incident, len(rows))
	out := make([]Incident, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
		out[i] = Incident{
			ID: row.ID, Title: row.Title, Impact: row.Impact, Status: row.Status, StartedAt: row.StartedAt,
			ResolvedAt: row.ResolvedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			Monitors: []Monitor{}, StatusPages: []Page{},
		}
		byID[row.ID] = &out[i]
	}
	if len(rows) == 0 {
		return out, nil
	}
	monitors, err := q.ListIncidentMonitors(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list incident monitors: %w", err)
	}
	for _, m := range monitors {
		inc := byID[m.IncidentID]
		inc.Monitors = append(inc.Monitors, Monitor{ID: m.ID, Name: m.Name})
	}
	pages, err := q.ListIncidentStatusPages(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list incident status pages: %w", err)
	}
	for _, p := range pages {
		inc := byID[p.IncidentID]
		inc.StatusPages = append(inc.StatusPages, Page{ID: p.ID, Title: p.Title, Slug: p.Slug})
	}
	return out, nil
}

// detail turns a stored incident into the API's, with its timeline.
func detail(ctx context.Context, q *store.Queries, row store.Incident) (Detail, error) {
	incs, err := withLinks(ctx, q, []store.Incident{row})
	if err != nil {
		return Detail{}, err
	}
	rows, err := q.ListIncidentUpdates(ctx, row.ID)
	if err != nil {
		return Detail{}, fmt.Errorf("list incident updates: %w", err)
	}
	d := Detail{Incident: incs[0], Updates: make([]Update, len(rows))}
	for i, u := range rows {
		d.Updates[i] = Update{ID: u.ID, Status: u.Status, Message: u.Message, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
		if u.AuthorID != nil && u.AuthorEmail != nil {
			d.Updates[i].Author = &Author{ID: *u.AuthorID, Email: *u.AuthorEmail}
		}
	}
	return d, nil
}

// get returns one incident with its timeline.
func (s *Service) get(ctx context.Context, id int64) (Detail, error) {
	row, err := s.q.GetIncident(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, errNotFound
	}
	if err != nil {
		return Detail{}, err
	}
	return detail(ctx, s.q, row)
}

// create stores a new incident with its first update, written by
// authorID. A validation problem, or a monitor or status page that doesn't
// exist, is an *invalidError.
func (s *Service) create(ctx context.Context, authorID int64, in input) (Detail, error) {
	now := s.now()
	// impact has no default: whoever opens an incident says how bad it is.
	v := values{startedAt: now.Format(time.RFC3339Nano), monitorIDs: []int64{}, pageIDs: []int64{}}
	v.apply(in)
	status, message := trimmed(in.Status, Statuses[0]), trimmed(in.Message, "")
	started, fields := validate(v, now)
	if fields == nil {
		fields = map[string]string{}
	}
	validateUpdate(fields, status, message)
	if len(fields) > 0 {
		return Detail{}, &invalidError{fields: fields}
	}
	var d Detail
	err := s.inTx(ctx, func(q *store.Queries) error {
		row, err := q.CreateIncident(ctx, store.CreateIncidentParams{Title: v.title, Impact: v.impact, StartedAt: started, Now: now})
		if err != nil {
			return fmt.Errorf("create incident: %w", err)
		}
		if err := setLinks(ctx, q, row.ID, v); err != nil {
			return err
		}
		if err := q.CreateIncidentUpdate(ctx, store.CreateIncidentUpdateParams{
			IncidentID: row.ID, Status: status, Message: message, AuthorID: &authorID, Now: now,
		}); err != nil {
			return fmt.Errorf("create incident update: %w", err)
		}
		return s.sync(ctx, q, row.ID, &d)
	})
	return d, err
}

// update applies in to an incident. The result is validated as a whole;
// a problem is an *invalidError.
func (s *Service) update(ctx context.Context, id int64, in input) (Detail, error) {
	if in.Status != nil || in.Message != nil {
		fields := map[string]string{}
		if in.Status != nil {
			fields["status"] = "Post an update to change the status."
		}
		if in.Message != nil {
			fields["message"] = "Post an update to add a message."
		}
		return Detail{}, &invalidError{fields: fields}
	}
	var d Detail
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		v := values{title: old.Title, impact: old.Impact, startedAt: old.StartedAt.Format(time.RFC3339Nano)}
		v.apply(in)
		now := s.now()
		started, fields := validate(v, now)
		// A start time that was already stored stays allowed, even should
		// the clock have gone back since.
		if in.StartedAt == nil {
			delete(fields, "started_at")
			started = old.StartedAt
		}
		if len(fields) > 0 {
			return &invalidError{fields: fields}
		}
		if err := q.UpdateIncident(ctx, store.UpdateIncidentParams{
			ID: id, Title: v.title, Impact: v.impact, StartedAt: started, Now: now,
		}); err != nil {
			return fmt.Errorf("update incident: %w", err)
		}
		if in.MonitorIDs != nil {
			if err := q.DeleteIncidentMonitors(ctx, id); err != nil {
				return fmt.Errorf("delete incident monitors: %w", err)
			}
		}
		if in.StatusPageIDs != nil {
			if err := q.DeleteIncidentStatusPages(ctx, id); err != nil {
				return fmt.Errorf("delete incident status pages: %w", err)
			}
		}
		if err := setLinks(ctx, q, id, v); err != nil {
			return err
		}
		row, err := q.GetIncident(ctx, id)
		if err != nil {
			return err
		}
		d, err = detail(ctx, q, row)
		return err
	})
	return d, err
}

// setLinks adds the monitors and status pages in v to an incident. It
// locks them first, so they can't be deleted halfway; one that doesn't
// exist is an *invalidError. A nil list adds nothing.
func setLinks(ctx context.Context, q *store.Queries, id int64, v values) error {
	fields := map[string]string{}
	if len(v.monitorIDs) > 0 {
		found, err := q.LockMonitors(ctx, v.monitorIDs)
		if err != nil {
			return fmt.Errorf("lock monitors: %w", err)
		}
		if len(found) != len(v.monitorIDs) {
			fields["monitor_ids"] = "A monitor you chose doesn't exist anymore."
		}
	}
	if len(v.pageIDs) > 0 {
		found, err := q.LockStatusPages(ctx, v.pageIDs)
		if err != nil {
			return fmt.Errorf("lock status pages: %w", err)
		}
		if len(found) != len(v.pageIDs) {
			fields["status_page_ids"] = "A status page you chose doesn't exist anymore."
		}
	}
	if len(fields) > 0 {
		return &invalidError{fields: fields}
	}
	if len(v.monitorIDs) > 0 {
		if err := q.AddIncidentMonitors(ctx, store.AddIncidentMonitorsParams{IncidentID: id, MonitorIds: v.monitorIDs}); err != nil {
			return fmt.Errorf("add incident monitors: %w", err)
		}
	}
	if len(v.pageIDs) > 0 {
		if err := q.AddIncidentStatusPages(ctx, store.AddIncidentStatusPagesParams{IncidentID: id, StatusPageIds: v.pageIDs}); err != nil {
			return fmt.Errorf("add incident status pages: %w", err)
		}
	}
	return nil
}

// sync sets an incident's status from its newest update and reads it
// into d.
func (s *Service) sync(ctx context.Context, q *store.Queries, id int64, d *Detail) error {
	row, err := q.SyncIncidentStatus(ctx, store.SyncIncidentStatusParams{ID: id, Now: s.now()})
	if err != nil {
		return fmt.Errorf("sync incident status: %w", err)
	}
	*d, err = detail(ctx, q, row)
	return err
}

// remove deletes an incident with its updates and links.
func (s *Service) remove(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteIncident(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return nil
	})
}

// addUpdate posts an update to an incident's timeline, written by
// authorID, and moves the incident to its status.
func (s *Service) addUpdate(ctx context.Context, id, authorID int64, in updateInput) (Detail, error) {
	status, message := trimmed(in.Status, ""), trimmed(in.Message, "")
	fields := map[string]string{}
	validateUpdate(fields, status, message)
	if len(fields) > 0 {
		return Detail{}, &invalidError{fields: fields}
	}
	var d Detail
	err := s.inTx(ctx, func(q *store.Queries) error {
		if _, err := lock(ctx, q, id); err != nil {
			return err
		}
		if err := q.CreateIncidentUpdate(ctx, store.CreateIncidentUpdateParams{
			IncidentID: id, Status: status, Message: message, AuthorID: &authorID, Now: s.now(),
		}); err != nil {
			return fmt.Errorf("create incident update: %w", err)
		}
		return s.sync(ctx, q, id, &d)
	})
	return d, err
}

// lockUpdate locks an incident and reads one of its updates.
func lockUpdate(ctx context.Context, q *store.Queries, id, updateID int64) (store.IncidentUpdate, error) {
	if _, err := lock(ctx, q, id); err != nil {
		return store.IncidentUpdate{}, err
	}
	u, err := q.GetIncidentUpdate(ctx, store.GetIncidentUpdateParams{ID: updateID, IncidentID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return u, errUpdateNotFound
	}
	return u, err
}

// editUpdate changes an update's status or message. It keeps its place in
// the timeline and its author; the incident follows a changed status.
func (s *Service) editUpdate(ctx context.Context, id, updateID int64, in updateInput) (Detail, error) {
	var d Detail
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lockUpdate(ctx, q, id, updateID)
		if err != nil {
			return err
		}
		status, message := trimmed(in.Status, old.Status), trimmed(in.Message, old.Message)
		fields := map[string]string{}
		validateUpdate(fields, status, message)
		if len(fields) > 0 {
			return &invalidError{fields: fields}
		}
		if err := q.UpdateIncidentUpdate(ctx, store.UpdateIncidentUpdateParams{
			ID: updateID, IncidentID: id, Status: status, Message: message, Now: s.now(),
		}); err != nil {
			return fmt.Errorf("update incident update: %w", err)
		}
		return s.sync(ctx, q, id, &d)
	})
	return d, err
}

// deleteUpdate removes an update from the timeline; the incident follows
// the update that is now the newest. The only update can't go.
func (s *Service) deleteUpdate(ctx context.Context, id, updateID int64) (Detail, error) {
	var d Detail
	err := s.inTx(ctx, func(q *store.Queries) error {
		if _, err := lockUpdate(ctx, q, id, updateID); err != nil {
			return err
		}
		n, err := q.CountIncidentUpdates(ctx, id)
		if err != nil {
			return fmt.Errorf("count incident updates: %w", err)
		}
		if n <= 1 {
			return errLastUpdate
		}
		if err := q.DeleteIncidentUpdate(ctx, store.DeleteIncidentUpdateParams{ID: updateID, IncidentID: id}); err != nil {
			return fmt.Errorf("delete incident update: %w", err)
		}
		return s.sync(ctx, q, id, &d)
	})
	return d, err
}
