package maintenance

import (
	"context"
	"errors"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The config file (internal/configdoc) writes windows through the
// functions here, in its own transaction, so a window it imports is
// validated exactly like one saved in the editor.

// Settings are everything a config file says about a window, with names
// already resolved to ids. StartsAt is a wall-clock time in TimeZone, such
// as 2026-12-13T02:00; DayOfMonth 0 means none. A weekly window without
// weekdays runs on its start's weekday, a monthly one without a day on its
// start's day.
type Settings struct {
	Title           string
	Description     string
	Recurrence      string
	StartsAt        string
	DurationMinutes int
	Weekdays        []int
	DayOfMonth      int
	TimeZone        string
	Enabled         bool
	Notify          bool
	MonitorIDs      []int64
	// Locations are agents' ids, or "master" for this server.
	Locations []string
}

// DefaultSettings are the settings of a new window the file says nothing
// more about.
func (s *Service) DefaultSettings() Settings {
	d := s.defaults()
	return Settings{
		Recurrence: string(d.recurrence), DurationMinutes: d.duration, TimeZone: d.timeZone, Enabled: d.enabled,
		Notify: d.notify, Weekdays: []int{}, MonitorIDs: []int64{}, Locations: []string{},
	}
}

// FormatWall writes a stored start as Settings.StartsAt holds it.
func FormatWall(t time.Time) string { return t.Format(wallLayout) }

// input sends every setting, with the weekday and the day of the month
// worked out from the start when the file leaves them out, so an update
// doesn't keep the stored ones.
func (st Settings) input() input {
	weekdays, day := st.Weekdays, st.DayOfMonth
	if start, ok := parseWall(st.StartsAt); ok {
		if len(weekdays) == 0 && st.Recurrence == "weekly" {
			weekdays = []int{int(start.Weekday())}
		}
		if day == 0 && st.Recurrence == "monthly" {
			day = start.Day()
		}
	}
	if weekdays == nil {
		weekdays = []int{}
	}
	return input{
		Title: &st.Title, Description: &st.Description, Recurrence: &st.Recurrence, StartsAt: &st.StartsAt,
		DurationMinutes: &st.DurationMinutes, Weekdays: &weekdays, DayOfMonth: &day, TimeZone: &st.TimeZone,
		Enabled: &st.Enabled, Notify: &st.Notify, MonitorIDs: &st.MonitorIDs, Locations: &st.Locations,
	}
}

// CreateIn stores a new window from st, in q's transaction. A validation
// problem is an error FieldProblems reads.
func (s *Service) CreateIn(ctx context.Context, q *store.Queries, st Settings) (store.MaintenanceWindow, error) {
	v := s.defaults()
	v.apply(st.input())
	if fields := validate(v); fields != nil {
		return store.MaintenanceWindow{}, &invalidError{fields: fields}
	}
	return s.createIn(ctx, q, v)
}

// UpdateIn gives the window id the settings st, in q's transaction.
func (s *Service) UpdateIn(ctx context.Context, q *store.Queries, id int64, st Settings) (store.MaintenanceWindow, error) {
	return s.updateIn(ctx, q, id, st.input())
}

// FieldProblems returns the problems per field of a refused write, or nil
// for any other error.
func FieldProblems(err error) map[string]string {
	if e, ok := errors.AsType[*invalidError](err); ok {
		return e.fields
	}
	return nil
}
