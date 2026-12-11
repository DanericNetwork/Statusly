package schedule

import (
	"testing"
	"time"
)

func amsterdam(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func wall(s string) time.Time {
	t, err := time.Parse("2006-01-02T15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

// A weekly window on Sunday 02:00–03:00 in Amsterdam stays at those local
// times in the weeks around both DST changes of 2027 (28 March, clocks go
// from 02:00 to 03:00; 31 October, from 03:00 back to 02:00). On the nights
// themselves the start that doesn't exist moves to 03:00 and keeps its hour,
// and the start that exists twice is the first 02:00, running until 03:00.
func TestWeeklyAcrossDST(t *testing.T) {
	loc := amsterdam(t)
	r := Rule{Recurrence: Weekly, Start: wall("2027-03-01T02:00"), Duration: time.Hour, Weekdays: []time.Weekday{time.Sunday}, Location: loc}

	want := []struct{ start, end, local string }{
		{"2027-03-21T01:00:00Z", "2027-03-21T02:00:00Z", "02:00 CET"},
		{"2027-03-28T01:00:00Z", "2027-03-28T02:00:00Z", "03:00 CEST"},
		{"2027-04-04T00:00:00Z", "2027-04-04T01:00:00Z", "02:00 CEST"},
	}
	at := utc("2027-03-15T00:00:00Z")
	for _, w := range want {
		occ, ok := r.Next(at)
		if !ok || !occ.Start.Equal(utc(w.start)) || !occ.End.Equal(utc(w.end)) {
			t.Fatalf("next after %s = %v–%v (%v), want %s–%s", at, occ.Start.UTC(), occ.End.UTC(), ok, w.start, w.end)
		}
		if got := occ.Start.In(loc).Format("15:04 MST"); got != w.local {
			t.Errorf("starts at %s local, want %s", got, w.local)
		}
		at = occ.Start
	}

	autumn := []struct{ start, end string }{
		{"2027-10-24T00:00:00Z", "2027-10-24T01:00:00Z"}, // 02:00–03:00 CEST
		{"2027-10-31T00:00:00Z", "2027-10-31T02:00:00Z"}, // 02:00 CEST–03:00 CET
		{"2027-11-07T01:00:00Z", "2027-11-07T02:00:00Z"}, // 02:00–03:00 CET
	}
	at = utc("2027-10-20T00:00:00Z")
	for _, w := range autumn {
		occ, ok := r.Next(at)
		if !ok || !occ.Start.Equal(utc(w.start)) || !occ.End.Equal(utc(w.end)) {
			t.Fatalf("next after %s = %v–%v (%v), want %s–%s", at, occ.Start.UTC(), occ.End.UTC(), ok, w.start, w.end)
		}
		at = occ.Start
	}
}

// At finds the occurrence in effect, with its start included and its end
// excluded, around the DST changes too.
func TestAt(t *testing.T) {
	loc := amsterdam(t)
	weekly := Rule{Recurrence: Weekly, Start: wall("2027-03-01T02:00"), Duration: time.Hour, Weekdays: []time.Weekday{time.Sunday}, Location: loc}
	daily := Rule{Recurrence: Daily, Start: wall("2027-01-01T23:00"), Duration: 2 * time.Hour, Location: loc}
	monthly := Rule{Recurrence: Monthly, Start: wall("2027-01-01T12:00"), Duration: 30 * time.Minute, DayOfMonth: 31, Location: loc}
	once := Rule{Recurrence: Once, Start: wall("2027-06-10T09:00"), Duration: 3 * 24 * time.Hour, Location: loc}
	overlapping := Rule{Recurrence: Daily, Start: wall("2027-01-01T00:00"), Duration: 24 * time.Hour, Location: time.UTC}

	tests := []struct {
		name       string
		rule       Rule
		at         string
		start, end string // "" when none is in effect
	}{
		{"weekly: before", weekly, "2027-03-21T00:59:59Z", "", ""},
		{"weekly: at the start", weekly, "2027-03-21T01:00:00Z", "2027-03-21T01:00:00Z", "2027-03-21T02:00:00Z"},
		{"weekly: at the end", weekly, "2027-03-21T02:00:00Z", "", ""},
		{"weekly: the hour clocks skip", weekly, "2027-03-28T00:30:00Z", "", ""},
		{"weekly: after the skipped hour", weekly, "2027-03-28T01:30:00Z", "2027-03-28T01:00:00Z", "2027-03-28T02:00:00Z"},
		{"weekly: first 02:30 of the night clocks go back", weekly, "2027-10-31T00:30:00Z", "2027-10-31T00:00:00Z", "2027-10-31T02:00:00Z"},
		{"weekly: second 02:30", weekly, "2027-10-31T01:30:00Z", "2027-10-31T00:00:00Z", "2027-10-31T02:00:00Z"},
		{"weekly: before the series", weekly, "2027-02-28T01:30:00Z", "", ""},
		{"weekly: other day", weekly, "2027-03-22T01:30:00Z", "", ""},
		{"daily: past midnight", daily, "2027-02-02T23:30:00Z", "2027-02-02T22:00:00Z", "2027-02-03T00:00:00Z"},
		{"daily: before the series", daily, "2026-12-31T22:30:00Z", "", ""},
		{"monthly: 31st", monthly, "2027-01-31T11:10:00Z", "2027-01-31T11:00:00Z", "2027-01-31T11:30:00Z"},
		{"monthly: last day of February", monthly, "2027-02-28T11:10:00Z", "2027-02-28T11:00:00Z", "2027-02-28T11:30:00Z"},
		{"monthly: April has 30 days", monthly, "2027-04-30T10:10:00Z", "2027-04-30T10:00:00Z", "2027-04-30T10:30:00Z"},
		{"monthly: not the 1st", monthly, "2027-03-01T11:10:00Z", "", ""},
		{"once: inside", once, "2027-06-12T00:00:00Z", "2027-06-10T07:00:00Z", "2027-06-13T07:00:00Z"},
		{"once: after", once, "2027-06-13T07:00:00Z", "", ""},
		{"back to back: the latest", overlapping, "2027-01-05T00:00:00Z", "2027-01-05T00:00:00Z", "2027-01-06T00:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			occ, ok := tt.rule.At(utc(tt.at))
			if tt.start == "" {
				if ok {
					t.Errorf("in effect %v–%v, want none", occ.Start.UTC(), occ.End.UTC())
				}
				return
			}
			if !ok || !occ.Start.Equal(utc(tt.start)) || !occ.End.Equal(utc(tt.end)) {
				t.Errorf("At = %v–%v (%v), want %s–%s", occ.Start.UTC(), occ.End.UTC(), ok, tt.start, tt.end)
			}
		})
	}
}

func TestNext(t *testing.T) {
	loc := amsterdam(t)
	tests := []struct {
		name  string
		rule  Rule
		after string
		start string // "" when there is none
	}{
		{"once: ahead", Rule{Recurrence: Once, Start: wall("2027-06-10T09:00"), Duration: time.Hour, Location: loc}, "2027-01-01T00:00:00Z", "2027-06-10T07:00:00Z"},
		{"once: started", Rule{Recurrence: Once, Start: wall("2027-06-10T09:00"), Duration: time.Hour, Location: loc}, "2027-06-10T07:00:00Z", ""},
		{"daily: later today", Rule{Recurrence: Daily, Start: wall("2027-01-01T18:00"), Duration: time.Hour, Location: loc}, "2027-02-02T12:00:00Z", "2027-02-02T17:00:00Z"},
		{"daily: tomorrow", Rule{Recurrence: Daily, Start: wall("2027-01-01T08:00"), Duration: time.Hour, Location: loc}, "2027-02-02T12:00:00Z", "2027-02-03T07:00:00Z"},
		{"weekly: several days", Rule{Recurrence: Weekly, Start: wall("2027-01-01T08:00"), Duration: time.Hour, Weekdays: []time.Weekday{time.Monday, time.Thursday}, Location: loc}, "2027-02-02T12:00:00Z", "2027-02-04T07:00:00Z"},
		{"monthly: next month", Rule{Recurrence: Monthly, Start: wall("2027-01-01T08:00"), Duration: time.Hour, DayOfMonth: 15, Location: loc}, "2027-02-16T00:00:00Z", "2027-03-15T07:00:00Z"},
		{"monthly: series not begun", Rule{Recurrence: Monthly, Start: wall("2027-05-20T08:00"), Duration: time.Hour, DayOfMonth: 15, Location: loc}, "2027-01-01T00:00:00Z", "2027-06-15T06:00:00Z"},
		{"no location", Rule{Recurrence: Daily, Start: wall("2027-01-01T08:00"), Duration: time.Hour}, "2027-01-01T00:00:00Z", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			occ, ok := tt.rule.Next(utc(tt.after))
			if tt.start == "" {
				if ok {
					t.Errorf("next %v, want none", occ.Start.UTC())
				}
				return
			}
			if !ok || !occ.Start.Equal(utc(tt.start)) || !occ.End.Equal(occ.Start.Add(tt.rule.Duration)) {
				t.Errorf("Next = %v–%v (%v), want %s", occ.Start.UTC(), occ.End.UTC(), ok, tt.start)
			}
		})
	}
}
