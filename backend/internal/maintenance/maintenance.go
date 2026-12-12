// Package maintenance owns the maintenance windows: planned work during
// which monitors don't alert or count as downtime. It serves the
// /api/maintenance routes and applies the windows (see Run): a monitor
// covered by a window in effect is put in maintenance, and taken out when
// it ends. When a window is in effect is worked out from its recurrence in
// package schedule.
//
// The instance is shared, as with monitors: every signed-in user sees and
// changes every window, so the handlers check no ownership.
package maintenance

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

	"github.com/DanericNetwork/statusly/backend/internal/maintenance/schedule"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Limits and defaults.
const (
	MaxTitleLength       = 100
	MaxDescriptionLength = 1000
	MaxMonitors          = 500
	MaxLocations         = 50
	MaxLocationLength    = 100
	DefaultDuration      = 60
)

// wallLayout is how a wall-clock time is written in the API: a local
// date and time in the window's time zone, without an offset.
const wallLayout = "2006-01-02T15:04"

// The states of a window as the API shows them.
const (
	StateActive   = "active"
	StateUpcoming = "upcoming"
	StatePast     = "past"
	StateDisabled = "disabled"
)

// Config is what the Service needs from the rest of the backend.
type Config struct {
	// TimeZone is the site's time zone, the default of a new window.
	TimeZone func() string
	Logger   *slog.Logger
}

// Service serves the maintenance routes and applies the windows.
type Service struct {
	pool     *pgxpool.Pool
	q        *store.Queries
	timeZone func() string
	log      *slog.Logger
	now      func() time.Time
	// paused, when set and true, stops Run applying the windows.
	paused func() bool
}

// PauseWhile stops Run applying the windows while paused returns true, as
// during a move. Run checks again at least every queue.MaxIdle and on
// NOTIFY monitors_changed.
func (s *Service) PauseWhile(paused func() bool) *Service {
	s.paused = paused
	return s
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, cfg Config) *Service {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{pool: pool, q: store.New(pool), timeZone: cfg.TimeZone, log: logger, now: time.Now}
}

// Occurrence is one run of a window, as instants.
type Occurrence struct {
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
}

func occurrenceFrom(o schedule.Occurrence) *Occurrence {
	return &Occurrence{StartsAt: o.Start.UTC(), EndsAt: o.End.UTC()}
}

// Window is a maintenance window as the API returns it. starts_at and
// ends_at are wall-clock times in time_zone; current and next are instants.
type Window struct {
	ID              int64       `json:"id"`
	Title           string      `json:"title"`
	Description     string      `json:"description"`
	Recurrence      string      `json:"recurrence"`
	StartsAt        string      `json:"starts_at"`
	EndsAt          string      `json:"ends_at"`
	DurationMinutes int32       `json:"duration_minutes"`
	Weekdays        []int32     `json:"weekdays"`
	DayOfMonth      *int32      `json:"day_of_month"`
	TimeZone        string      `json:"time_zone"`
	Enabled         bool        `json:"enabled"`
	Notify          bool        `json:"notify"`
	MonitorIDs      []int64     `json:"monitor_ids"`
	Locations       []string    `json:"locations"`
	State           string      `json:"state"`
	Current         *Occurrence `json:"current"`
	Next            *Occurrence `json:"next"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

// target is one thing a window covers: a monitor or a location.
type target struct {
	monitorID *int64
	location  *string
}

func windowFrom(row store.MaintenanceWindow, targets []target, now time.Time) Window {
	w := Window{
		ID: row.ID, Title: row.Title, Description: row.Description, Recurrence: row.Recurrence,
		StartsAt:        row.StartsAt.Format(wallLayout),
		EndsAt:          row.StartsAt.Add(time.Duration(row.DurationMinutes) * time.Minute).Format(wallLayout),
		DurationMinutes: row.DurationMinutes, Weekdays: row.Weekdays, DayOfMonth: row.DayOfMonth,
		TimeZone: row.TimeZone, Enabled: row.Enabled, Notify: row.Notify,
		MonitorIDs: []int64{}, Locations: []string{},
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	if w.Weekdays == nil {
		w.Weekdays = []int32{}
	}
	for _, t := range targets {
		if t.monitorID != nil {
			w.MonitorIDs = append(w.MonitorIDs, *t.monitorID)
		} else if t.location != nil {
			w.Locations = append(w.Locations, *t.location)
		}
	}
	if occ, ok := inEffect(row, now); ok {
		w.Current = occurrenceFrom(occ)
	}
	if r, ok := ruleOf(row); ok && row.Enabled {
		if occ, ok := r.Next(now); ok {
			w.Next = occurrenceFrom(occ)
		}
	}
	switch {
	case !row.Enabled:
		w.State = StateDisabled
	case w.Current != nil:
		w.State = StateActive
	case w.Next != nil:
		w.State = StateUpcoming
	default:
		w.State = StatePast
	}
	return w
}

// ruleOf is a window's schedule. A time zone that can't be loaded (only
// valid ones are stored, so it would have been removed since) makes a
// window that is never in effect.
func ruleOf(row store.MaintenanceWindow) (schedule.Rule, bool) {
	loc, err := time.LoadLocation(row.TimeZone)
	if err != nil {
		return schedule.Rule{}, false
	}
	r := schedule.Rule{
		Recurrence: schedule.Recurrence(row.Recurrence),
		Start:      row.StartsAt,
		Duration:   time.Duration(row.DurationMinutes) * time.Minute,
		Location:   loc,
	}
	for _, d := range row.Weekdays {
		r.Weekdays = append(r.Weekdays, time.Weekday(d))
	}
	if row.DayOfMonth != nil {
		r.DayOfMonth = int(*row.DayOfMonth)
	}
	return r, true
}

// inEffect returns the occurrence of an enabled window in effect at now,
// unless it was ended early.
func inEffect(row store.MaintenanceWindow, now time.Time) (schedule.Occurrence, bool) {
	r, ok := ruleOf(row)
	if !ok || !row.Enabled {
		return schedule.Occurrence{}, false
	}
	occ, ok := r.At(now)
	if !ok || (row.EndedOccurrence != nil && occ.Start.Equal(*row.EndedOccurrence)) {
		return schedule.Occurrence{}, false
	}
	return occ, true
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST). ends_at, when sent, sets the
// duration from starts_at.
type input struct {
	Title           *string   `json:"title"`
	Description     *string   `json:"description"`
	Recurrence      *string   `json:"recurrence"`
	StartsAt        *string   `json:"starts_at"`
	EndsAt          *string   `json:"ends_at"`
	DurationMinutes *int      `json:"duration_minutes"`
	Weekdays        *[]int    `json:"weekdays"`
	DayOfMonth      *int      `json:"day_of_month"`
	TimeZone        *string   `json:"time_zone"`
	Enabled         *bool     `json:"enabled"`
	Notify          *bool     `json:"notify"`
	MonitorIDs      *[]int64  `json:"monitor_ids"`
	Locations       *[]string `json:"locations"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in == input{}
}

// values are a window's editable settings. startsAt is a wall-clock time
// (UTC as a stand-in); dayOfMonth 0 means none.
type values struct {
	title       string
	description string
	recurrence  schedule.Recurrence
	startsAt    time.Time
	duration    int
	weekdays    []int
	dayOfMonth  int
	timeZone    string
	enabled     bool
	notify      bool
	monitorIDs  []int64
	locations   []string
	// fields holds the problems found while reading the input, such as a
	// start that isn't a date and time; durationField is where a
	// duration problem goes: ends_at when the end was sent.
	fields        map[string]string
	durationField string
}

func (s *Service) defaults() values {
	return values{
		recurrence: schedule.Once, duration: DefaultDuration, timeZone: s.timeZone(), enabled: true,
		monitorIDs: []int64{}, locations: []string{},
	}
}

func valuesFrom(row store.MaintenanceWindow, targets []target) values {
	v := values{
		title: row.Title, description: row.Description, recurrence: schedule.Recurrence(row.Recurrence),
		startsAt: row.StartsAt, duration: int(row.DurationMinutes), timeZone: row.TimeZone,
		enabled: row.Enabled, notify: row.Notify, monitorIDs: []int64{}, locations: []string{},
	}
	for _, d := range row.Weekdays {
		v.weekdays = append(v.weekdays, int(d))
	}
	if row.DayOfMonth != nil {
		v.dayOfMonth = int(*row.DayOfMonth)
	}
	for _, t := range targets {
		if t.monitorID != nil {
			v.monitorIDs = append(v.monitorIDs, *t.monitorID)
		} else if t.location != nil {
			v.locations = append(v.locations, *t.location)
		}
	}
	return v
}

// parseWall reads a wall-clock time such as 2026-12-13T02:00. Seconds
// are accepted and dropped.
func parseWall(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{wallLayout, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Truncate(time.Minute), true
		}
	}
	return time.Time{}, false
}

// apply copies the fields in sets onto v. A weekly window without
// weekdays runs on its start's weekday, a monthly one without a day on its
// start's day; the other recurrences keep neither.
func (v *values) apply(in input) {
	v.fields = map[string]string{}
	v.durationField = "duration_minutes"
	if in.Title != nil {
		v.title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		v.description = strings.TrimSpace(*in.Description)
	}
	if in.Recurrence != nil {
		v.recurrence = schedule.Recurrence(strings.TrimSpace(*in.Recurrence))
	}
	if in.StartsAt != nil {
		t, ok := parseWall(*in.StartsAt)
		if !ok {
			v.fields["starts_at"] = "Enter a date and time such as 2026-12-13T02:00."
		}
		v.startsAt = t
	}
	if in.DurationMinutes != nil {
		v.duration = *in.DurationMinutes
	}
	if in.EndsAt != nil {
		v.durationField = "ends_at"
		end, ok := parseWall(*in.EndsAt)
		switch {
		case !ok:
			v.fields["ends_at"] = "Enter a date and time such as 2026-12-13T03:00."
		case !v.startsAt.IsZero():
			v.duration = int(end.Sub(v.startsAt) / time.Minute)
		}
	}
	if in.Weekdays != nil {
		v.weekdays = slices.Compact(slices.Sorted(slices.Values(*in.Weekdays)))
	}
	if in.DayOfMonth != nil {
		v.dayOfMonth = *in.DayOfMonth
	}
	if in.TimeZone != nil {
		v.timeZone = strings.TrimSpace(*in.TimeZone)
	}
	if in.Enabled != nil {
		v.enabled = *in.Enabled
	}
	if in.Notify != nil {
		v.notify = *in.Notify
	}
	if in.MonitorIDs != nil {
		v.monitorIDs = cleanIDs(*in.MonitorIDs)
	}
	if in.Locations != nil {
		v.locations = cleanLocations(*in.Locations)
	}

	switch v.recurrence {
	case schedule.Weekly:
		if len(v.weekdays) == 0 && in.Weekdays == nil && !v.startsAt.IsZero() {
			v.weekdays = []int{int(v.startsAt.Weekday())}
		}
	default:
		v.weekdays = nil
	}
	switch v.recurrence {
	case schedule.Monthly:
		if v.dayOfMonth == 0 && in.DayOfMonth == nil && !v.startsAt.IsZero() {
			v.dayOfMonth = v.startsAt.Day()
		}
	default:
		v.dayOfMonth = 0
	}
}

// cleanIDs drops repeats, keeping the order the ids were sent in.
func cleanIDs(ids []int64) []int64 {
	out := []int64{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// cleanLocations trims the locations and drops empty ones and repeats.
func cleanLocations(locations []string) []string {
	out := []string{}
	for _, l := range locations {
		l = strings.TrimSpace(l)
		if l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// validate returns what is wrong with v per field, or nil. Monitors that
// don't exist are found on save.
func validate(v values) map[string]string {
	fields := v.fields
	if fields == nil {
		fields = map[string]string{}
	}
	switch n := utf8.RuneCountInString(v.title); {
	case n == 0:
		fields["title"] = "Enter a title."
	case n > MaxTitleLength:
		fields["title"] = "Use at most " + strconv.Itoa(MaxTitleLength) + " characters."
	}
	if utf8.RuneCountInString(v.description) > MaxDescriptionLength {
		fields["description"] = "Use at most " + strconv.Itoa(MaxDescriptionLength) + " characters."
	}
	limit, known := schedule.MaxDuration[v.recurrence]
	if !known {
		fields["recurrence"] = "Choose one of: once, daily, weekly, monthly."
	}
	if v.startsAt.IsZero() {
		if _, bad := fields["starts_at"]; !bad {
			fields["starts_at"] = "Enter when the window starts."
		}
	}
	if _, bad := fields[v.durationField]; !bad && known && !v.startsAt.IsZero() {
		maxMinutes := int(limit / time.Minute)
		switch {
		case v.duration < 1 && v.durationField == "ends_at":
			fields["ends_at"] = "End after the start."
		case v.duration < 1 || v.duration > maxMinutes:
			fields[v.durationField] = fmt.Sprintf("A %s window lasts 1 to %d minutes.", v.recurrence, maxMinutes)
		}
	}
	if v.recurrence == schedule.Weekly {
		if len(v.weekdays) == 0 {
			fields["weekdays"] = "Choose at least one day."
		}
		for _, d := range v.weekdays {
			if d < 0 || d > 6 {
				fields["weekdays"] = "Use 0 (Sunday) to 6 (Saturday)."
			}
		}
	}
	if v.recurrence == schedule.Monthly && (v.dayOfMonth < 1 || v.dayOfMonth > 31) {
		fields["day_of_month"] = "Use a day from 1 to 31."
	}
	if _, err := time.LoadLocation(v.timeZone); err != nil || v.timeZone == "" || v.timeZone == "Local" {
		fields["time_zone"] = "Choose a time zone such as Europe/Amsterdam."
	}
	switch {
	case len(v.monitorIDs)+len(v.locations) == 0:
		fields["monitor_ids"] = "Choose at least one monitor or agent."
	case len(v.monitorIDs) > MaxMonitors:
		fields["monitor_ids"] = "Choose at most " + strconv.Itoa(MaxMonitors) + " monitors."
	}
	if len(v.locations) > MaxLocations {
		fields["locations"] = "Choose at most " + strconv.Itoa(MaxLocations) + " agents."
	}
	for _, l := range v.locations {
		if utf8.RuneCountInString(l) > MaxLocationLength {
			fields["locations"] = "Use at most " + strconv.Itoa(MaxLocationLength) + " characters per agent."
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// sameSchedule reports whether v runs at the times row does.
func sameSchedule(row store.MaintenanceWindow, v values) bool {
	old := valuesFrom(row, nil)
	return old.recurrence == v.recurrence && old.startsAt.Equal(v.startsAt) && old.duration == v.duration &&
		slices.Equal(old.weekdays, v.weekdays) && old.dayOfMonth == v.dayOfMonth && old.timeZone == v.timeZone
}

// errNotFound means the window in the URL doesn't exist.
var errNotFound = errors.New("maintenance: window not found")

// errNotActive means "end now" found no occurrence in effect.
var errNotActive = errors.New("maintenance: window not in effect")

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "maintenance: invalid" }

// inTx runs f in a transaction.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
}

// lock reads a window and locks it until the transaction ends.
func lock(ctx context.Context, q *store.Queries, id int64) (store.MaintenanceWindow, error) {
	row, err := q.GetMaintenanceWindowForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// targetsOf reads what a window covers.
func targetsOf(ctx context.Context, q *store.Queries, id int64) ([]target, error) {
	rows, err := q.ListMaintenanceWindowTargets(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]target, len(rows))
	for i, r := range rows {
		out[i] = target{monitorID: r.MonitorID, location: r.Location}
	}
	return out, nil
}

// setTargets replaces what a window covers, in q's transaction. A monitor
// id that doesn't exist is an *invalidError.
func setTargets(ctx context.Context, q *store.Queries, id int64, v values) error {
	found, err := q.LockMonitorIDs(ctx, v.monitorIDs)
	if err != nil {
		return err
	}
	for _, m := range v.monitorIDs {
		if !slices.Contains(found, m) {
			return &invalidError{fields: map[string]string{"monitor_ids": fmt.Sprintf("Monitor %d doesn't exist.", m)}}
		}
	}
	if err := q.DeleteMaintenanceTargets(ctx, id); err != nil {
		return err
	}
	if err := q.AddMaintenanceMonitors(ctx, store.AddMaintenanceMonitorsParams{WindowID: id, MonitorIds: v.monitorIDs}); err != nil {
		return err
	}
	return q.AddMaintenanceLocations(ctx, store.AddMaintenanceLocationsParams{WindowID: id, Locations: v.locations})
}

func weekdays(v values) []int32 {
	out := make([]int32, len(v.weekdays))
	for i, d := range v.weekdays {
		out[i] = int32(d) //nolint:gosec // validated 0 to 6
	}
	return out
}

func dayOfMonth(v values) *int32 {
	if v.dayOfMonth == 0 {
		return nil
	}
	d := int32(v.dayOfMonth) //nolint:gosec // validated 1 to 31
	return &d
}

// create stores a new window. A validation problem is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.MaintenanceWindow, error) {
	if fields := validate(v); fields != nil {
		return store.MaintenanceWindow{}, &invalidError{fields: fields}
	}
	var row store.MaintenanceWindow
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = s.createIn(ctx, q, v)
		return err
	})
	return row, err
}

// createIn is create of validated values, in q's transaction.
func (s *Service) createIn(ctx context.Context, q *store.Queries, v values) (store.MaintenanceWindow, error) {
	var row store.MaintenanceWindow
	err := func() error {
		var err error
		row, err = q.CreateMaintenanceWindow(ctx, store.CreateMaintenanceWindowParams{
			Title: v.title, Description: v.description, Recurrence: string(v.recurrence), StartsAt: v.startsAt,
			DurationMinutes: int32(v.duration), Weekdays: weekdays(v), DayOfMonth: dayOfMonth(v), //nolint:gosec // validated
			TimeZone: v.timeZone, Enabled: v.enabled, Notify: v.notify, Now: s.now(),
		})
		if err != nil {
			return err
		}
		if err := setTargets(ctx, q, row.ID, v); err != nil {
			return err
		}
		return q.NotifyMaintenanceChanged(ctx)
	}()
	return row, err
}

// update applies in to a window. The result is validated as a whole. A
// change of schedule starts it over, so an occurrence ended early counts
// again if it is still in effect.
func (s *Service) update(ctx context.Context, id int64, in input) (store.MaintenanceWindow, error) {
	var row store.MaintenanceWindow
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = s.updateIn(ctx, q, id, in)
		return err
	})
	return row, err
}

// updateIn is update in q's transaction.
func (s *Service) updateIn(ctx context.Context, q *store.Queries, id int64, in input) (store.MaintenanceWindow, error) {
	var row store.MaintenanceWindow
	err := func() error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		targets, err := targetsOf(ctx, q, id)
		if err != nil {
			return err
		}
		v := valuesFrom(old, targets)
		v.apply(in)
		if fields := validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		ended := old.EndedOccurrence
		if !sameSchedule(old, v) {
			ended = nil
		}
		row, err = q.UpdateMaintenanceWindow(ctx, store.UpdateMaintenanceWindowParams{
			ID: id, Title: v.title, Description: v.description, Recurrence: string(v.recurrence), StartsAt: v.startsAt,
			DurationMinutes: int32(v.duration), Weekdays: weekdays(v), DayOfMonth: dayOfMonth(v), //nolint:gosec // validated
			TimeZone: v.timeZone, Enabled: v.enabled, Notify: v.notify, EndedOccurrence: ended, Now: s.now(),
		})
		if err != nil {
			return err
		}
		if in.MonitorIDs != nil || in.Locations != nil {
			if err := setTargets(ctx, q, id, v); err != nil {
				return err
			}
		}
		return q.NotifyMaintenanceChanged(ctx)
	}()
	return row, err
}

// remove deletes a window. One in effect that asks for notifications
// announces its end first; its monitors leave maintenance when the windows
// are applied next.
func (s *Service) remove(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		row, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if row.RunningSince != nil {
			if err := announce(ctx, q, row, false, s.now()); err != nil {
				return err
			}
		}
		if _, err := q.DeleteMaintenanceWindow(ctx, id); err != nil {
			return err
		}
		return q.NotifyMaintenanceChanged(ctx)
	})
}

// endNow ends the occurrence of a window in effect now. Later occurrences
// of a recurring window still count.
func (s *Service) endNow(ctx context.Context, id int64) (store.MaintenanceWindow, error) {
	var row store.MaintenanceWindow
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		occ, ok := inEffect(old, s.now())
		if !ok {
			return errNotActive
		}
		start := occ.Start
		if row, err = q.EndMaintenanceOccurrence(ctx, store.EndMaintenanceOccurrenceParams{ID: id, EndedOccurrence: &start}); err != nil {
			return err
		}
		return q.NotifyMaintenanceChanged(ctx)
	})
	return row, err
}
