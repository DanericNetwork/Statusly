// Package schedule says when a maintenance window is in effect, from its
// recurrence rule. It has no database code, so the agent can apply the same
// windows as the backend.
//
// A rule's start is a wall-clock time in its time zone, so a window at
// 02:00 stays at 02:00 local time when the clocks change. On the night they
// change, a start that doesn't exist (clocks going forward) moves on by the
// gap, a start that exists twice (clocks going back) is the first of the
// two, and an occurrence never lasts shorter than its duration.
package schedule

import (
	"slices"
	"time"
)

// Recurrence is how often a window repeats.
type Recurrence string

// The recurrences.
const (
	Once    Recurrence = "once"
	Daily   Recurrence = "daily"
	Weekly  Recurrence = "weekly"
	Monthly Recurrence = "monthly"
)

// Recurrences are the valid recurrences.
var Recurrences = []Recurrence{Once, Daily, Weekly, Monthly}

// MaxDuration is the longest occurrence of each recurrence: up to the
// period, so one occurrence ends before the next of the same rule starts
// (a weekly window on several days may still overlap itself, which is
// harmless). A one-off window lasts at most 31 days.
var MaxDuration = map[Recurrence]time.Duration{
	Once:    31 * day,
	Daily:   day,
	Weekly:  7 * day,
	Monthly: 28 * day,
}

const day = 24 * time.Hour

// Rule is a window's schedule.
type Rule struct {
	Recurrence Recurrence
	// Start is the wall-clock time of the first occurrence (Once) or of
	// the first day the series runs, with each occurrence's time of day.
	// Only its date and clock count; its location is ignored.
	Start    time.Time
	Duration time.Duration
	// Weekdays are the days a Weekly rule runs on.
	Weekdays []time.Weekday
	// DayOfMonth is the day a Monthly rule runs on, 1 to 31. A month
	// without that day runs on its last day.
	DayOfMonth int
	// Location is the time zone of Start.
	Location *time.Location
}

// Occurrence is one run of a window: from Start until End.
type Occurrence struct {
	Start, End time.Time
}

// civil is a wall-clock date and time as a UTC time, which has no gaps or
// repeats, so adding to it is calendar arithmetic.
func civil(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// At returns the occurrence in effect at t: of those that started at or
// before t and end after it, the latest.
func (r Rule) At(t time.Time) (Occurrence, bool) {
	if r.Location == nil || r.Duration <= 0 {
		return Occurrence{}, false
	}
	// An occurrence in effect at t started on t's local date or up to its
	// duration before. One day more allows for a start moved by a gap.
	today := civil(t.In(r.Location)).Truncate(day)
	back := int(r.Duration/day) + 1
	for i := 0; i <= back; i++ {
		occ, ok := r.on(today.AddDate(0, 0, -i))
		if ok && !occ.Start.After(t) && occ.End.After(t) {
			return occ, true
		}
	}
	return Occurrence{}, false
}

// Next returns the first occurrence that starts after t.
func (r Rule) Next(t time.Time) (Occurrence, bool) {
	if r.Location == nil || r.Duration <= 0 {
		return Occurrence{}, false
	}
	date := civil(t.In(r.Location)).Truncate(day)
	first := civil(r.Start).Truncate(day)
	if date.Before(first) {
		date = first
	}
	// A matching day comes within a month for every rule but Once, whose
	// only day is checked first. The day before t's counts too: a start
	// late in the evening can move past midnight on the night of a change.
	for i := -1; i <= 62; i++ {
		occ, ok := r.on(date.AddDate(0, 0, i))
		if ok && occ.Start.After(t) {
			return occ, true
		}
		if r.Recurrence == Once && i >= 0 {
			break
		}
	}
	return Occurrence{}, false
}

// on returns the occurrence that starts on the local date d (midnight UTC
// as a civil date), if the rule runs that day.
func (r Rule) on(d time.Time) (Occurrence, bool) {
	start := civil(r.Start)
	if d.Before(start.Truncate(day)) {
		return Occurrence{}, false
	}
	switch r.Recurrence {
	case Once:
		if !d.Equal(start.Truncate(day)) {
			return Occurrence{}, false
		}
	case Daily:
	case Weekly:
		if !slices.Contains(r.Weekdays, d.Weekday()) {
			return Occurrence{}, false
		}
	case Monthly:
		last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if d.Day() != min(r.DayOfMonth, last) {
			return Occurrence{}, false
		}
	default:
		return Occurrence{}, false
	}
	wall := d.Add(start.Sub(start.Truncate(day)))
	occ := Occurrence{Start: resolve(wall, r.Location)}
	occ.End = resolve(wall.Add(r.Duration), r.Location)
	if minEnd := occ.Start.Add(r.Duration); occ.End.Before(minEnd) {
		occ.End = minEnd
	}
	return occ, true
}

// resolve turns a civil time into an instant in loc. A time in a gap
// (clocks going forward) moves on by the gap; a time that exists twice
// (clocks going back) is the earlier of the two.
func resolve(wall time.Time, loc *time.Location) time.Time {
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc)
	// time.Date may pick the later of two instants with this wall clock.
	// The earlier one has the larger offset of before the change.
	_, offset := t.Zone()
	_, before := t.Add(-12 * time.Hour).Zone()
	if before > offset {
		earlier := t.Add(-time.Duration(before-offset) * time.Second)
		if civil(earlier).Equal(wall) {
			return earlier
		}
	}
	return t
}
