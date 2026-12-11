package maintenance

import (
	"slices"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Shown is what a status page says about a window at now: the occurrence
// in effect (active), else the next one when it starts before until. A
// window that is off, or whose occurrence was ended early, shows nothing
// for that occurrence.
func Shown(row store.MaintenanceWindow, now, until time.Time) (occ Occurrence, active, ok bool) {
	if o, on := inEffect(row, now); on {
		return *occurrenceFrom(o), true, true
	}
	r, ok := ruleOf(row)
	if !ok || !row.Enabled {
		return Occurrence{}, false, false
	}
	if o, ok := r.Next(now); ok && o.Start.Before(until) {
		return *occurrenceFrom(o), false, true
	}
	return Occurrence{}, false, false
}

// Finished returns the occurrences of a window that is on which ended
// after from and at or before now, the latest first. Nothing about past
// runs is stored, so they are worked out from the window's rule as it is
// now: a window that is off shows none, and a changed schedule changes
// its past too. An occurrence ended early shows once its planned end has
// passed, with that end.
func Finished(row store.MaintenanceWindow, from, now time.Time) []Occurrence {
	r, ok := ruleOf(row)
	if !ok || !row.Enabled {
		return nil
	}
	var out []Occurrence
	// An occurrence that ends after from starts at most its duration
	// before it; a day more allows for a start moved by a DST gap.
	t := from.Add(-r.Duration - 24*time.Hour)
	for {
		o, ok := r.Next(t)
		if !ok || !o.Start.Before(now) {
			break
		}
		if o.End.After(from) && !o.End.After(now) {
			out = append(out, *occurrenceFrom(o))
		}
		t = o.Start
	}
	slices.Reverse(out)
	return out
}
