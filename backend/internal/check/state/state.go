// Package state is the state machine of a monitor at one location, and the
// rule that derives a monitor's state from its locations: given a
// location's state, its run of failed checks and a new result, it says
// what the state becomes, and given every location's state, what the
// monitor's is. It is pure functions with no database code, so the agent
// applies the same rules as the backend.
package state

import "github.com/DanericNetwork/statusly/backend/internal/check"

// State is a location's state, or a monitor's state derived from its
// locations. Pausing is not a state here: a paused monitor isn't checked.
type State string

// The states. Pending means not decided yet: never checked, or failing but
// still within its retries since it was created or resumed. Degraded is
// only ever a monitor's: some of its locations are down, but not enough
// for its rule.
const (
	Pending  State = "pending"
	Up       State = "up"
	Down     State = "down"
	Degraded State = "degraded"
)

// Location is what a location keeps between checks.
type Location struct {
	State State
	// Failures counts the failed checks in a row.
	Failures int
}

// Next applies one result. retries is how many failed checks in a row the
// monitor tolerates: it goes down on failure retries+1, and one success
// brings it up. A failure within the retries keeps the state it had.
// changed reports whether the state differs from cur's, which is an event.
func Next(cur Location, retries int, result check.Status) (next Location, changed bool) {
	if result == check.Up {
		next = Location{State: Up}
	} else {
		next = Location{State: cur.State, Failures: cur.Failures + 1}
		if next.Failures > retries {
			next.State = Down
		}
	}
	return next, next.State != cur.State
}

// Rule says how many of a monitor's locations must be down for the monitor
// to be down. It matters only with two or more locations: with one, every
// rule needs that one.
type Rule string

// The rules. Quorum is the default.
const (
	// Any: one location down is enough.
	Any Rule = "any"
	// Quorum: more than half of the locations.
	Quorum Rule = "quorum"
	// All: every location.
	All Rule = "all"
)

// Rules are the rules, in the order the editor offers them.
var Rules = []Rule{Any, Quorum, All}

// Valid reports whether r is one of the rules.
func (r Rule) Valid() bool {
	return r == Any || r == Quorum || r == All
}

// Needed is how many of n counting locations must be down for the monitor
// to be down under r. An unknown rule counts as Quorum.
func (r Rule) Needed(n int) int {
	switch r {
	case Any:
		return min(n, 1)
	case All:
		return n
	default:
		return n/2 + 1
	}
}

// View is a location as the rule sees it: its state, and whether it is
// offline. An offline location (an agent that stopped calling) doesn't
// count: not toward the locations the rule needs, nor as up or down.
type View struct {
	State   State
	Offline bool
}

// Derive derives a monitor's state from its locations under r. Only the
// locations that aren't offline count: the monitor is down when at least
// r.Needed of them are down, degraded when fewer but some are, up when
// none is down and one is up, and pending otherwise, also when no
// location counts. With one location, the monitor's state is that
// location's.
func Derive(r Rule, locations []View) State {
	var n, up, down int
	for _, l := range locations {
		if l.Offline {
			continue
		}
		n++
		switch l.State {
		case Up:
			up++
		case Down:
			down++
		}
	}
	switch {
	case n == 0:
		return Pending
	case down >= r.Needed(n):
		return Down
	case down > 0:
		return Degraded
	case up > 0:
		return Up
	default:
		return Pending
	}
}
