package maintenance

import (
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestShown(t *testing.T) {
	// Daily 02:00–04:00 Amsterdam time (01:00–03:00 UTC in December).
	daily := store.MaintenanceWindow{
		Recurrence: "daily", StartsAt: at("2026-12-01 02:00"), DurationMinutes: 120,
		TimeZone: "Europe/Amsterdam", Enabled: true,
	}
	// Once, on 2026-12-20 10:00–11:00 UTC.
	once := store.MaintenanceWindow{
		Recurrence: "once", StartsAt: at("2026-12-20 10:00"), DurationMinutes: 60, TimeZone: "UTC", Enabled: true,
	}
	ahead := 7 * 24 * time.Hour
	for _, tc := range []struct {
		name         string
		row          store.MaintenanceWindow
		now          string
		ok, active   bool
		starts, ends string
	}{
		{"in effect", daily, "2026-12-11 02:00", true, true, "2026-12-11 01:00", "2026-12-11 03:00"},
		{"next while none is in effect", daily, "2026-12-11 12:00", true, false, "2026-12-12 01:00", "2026-12-12 03:00"},
		{"more than 7 days ahead", once, "2026-12-12 09:59", false, false, "", ""},
		{"exactly 7 days ahead", once, "2026-12-13 10:00", false, false, "", ""},
		{"just under 7 days ahead", once, "2026-12-13 10:01", true, false, "2026-12-20 10:00", "2026-12-20 11:00"},
		{"from its start", once, "2026-12-20 10:00", true, true, "2026-12-20 10:00", "2026-12-20 11:00"},
		{"gone once ended", once, "2026-12-20 11:00", false, false, "", ""},
		{"off", func() store.MaintenanceWindow { r := once; r.Enabled = false; return r }(), "2026-12-20 10:30", false, false, "", ""},
		{"ended early", func() store.MaintenanceWindow {
			r := once
			s := at("2026-12-20 10:00")
			r.EndedOccurrence = &s
			return r
		}(), "2026-12-20 10:30", false, false, "", ""},
		{"ended early, the next one still shows", func() store.MaintenanceWindow {
			r := daily
			s := at("2026-12-11 01:00")
			r.EndedOccurrence = &s
			return r
		}(), "2026-12-11 02:00", true, false, "2026-12-12 01:00", "2026-12-12 03:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := at(tc.now)
			occ, active, ok := Shown(tc.row, now, now.Add(ahead))
			if ok != tc.ok || active != tc.active {
				t.Fatalf("ok %v, active %v; want %v, %v (%+v)", ok, active, tc.ok, tc.active, occ)
			}
			if ok && (!occ.StartsAt.Equal(at(tc.starts)) || !occ.EndsAt.Equal(at(tc.ends))) {
				t.Errorf("%v to %v, want %s to %s", occ.StartsAt, occ.EndsAt, tc.starts, tc.ends)
			}
		})
	}
}

func TestFinished(t *testing.T) {
	// Weekly on Thursdays 22:00–23:30 UTC, from 2026-11-12 on.
	weekly := store.MaintenanceWindow{
		Recurrence: "weekly", StartsAt: at("2026-11-12 22:00"), DurationMinutes: 90,
		Weekdays: []int32{int32(time.Thursday)}, TimeZone: "UTC", Enabled: true,
	}
	starts := func(occs []Occurrence) []string {
		var out []string
		for _, o := range occs {
			out = append(out, o.StartsAt.Format("2006-01-02 15:04"))
		}
		return out
	}
	for _, tc := range []struct {
		name      string
		row       store.MaintenanceWindow
		from, now string
		want      []string
	}{
		// The one on the 10th is in effect at now, so not finished yet;
		// the one on the 12th of November ended before from.
		{"the latest first", weekly, "2026-11-13 00:00", "2026-12-10 23:00", []string{"2026-12-03 22:00", "2026-11-26 22:00", "2026-11-19 22:00"}},
		{"one ending after from counts", weekly, "2026-11-12 23:00", "2026-11-20 00:00", []string{"2026-11-19 22:00", "2026-11-12 22:00"}},
		{"none before its first", weekly, "2026-01-01 00:00", "2026-11-12 23:30", []string{"2026-11-12 22:00"}},
		{"off", func() store.MaintenanceWindow { r := weekly; r.Enabled = false; return r }(), "2026-11-01 00:00", "2026-12-11 00:00", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := starts(Finished(tc.row, at(tc.from), at(tc.now)))
			if len(got) != len(tc.want) {
				t.Fatalf("%v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("%v, want %v", got, tc.want)
				}
			}
		})
	}
}
