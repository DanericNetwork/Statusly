// Package state is the state machine of a monitor at one location: given
// its state, its run of failed checks and a new result, it says what the
// state becomes. It is a pure function with no database code, so the agent
// applies the same rules as the backend.
package state

import "github.com/DanericNetwork/statusly/backend/internal/check"

// State is a location's state, or a monitor's state derived from its
// locations. Pausing is not a state here: a paused monitor isn't checked.
type State string

// The states. Pending means not decided yet: never checked, or failing but
// still within its retries since it was created or resumed.
const (
	Pending State = "pending"
	Up      State = "up"
	Down    State = "down"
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

// Overall derives a monitor's state from the states of its locations: down
// when one is down, else up when one is up, else pending. With one location
// the two are equal.
func Overall(locations []State) State {
	overall := Pending
	for _, s := range locations {
		switch s {
		case Down:
			return Down
		case Up:
			overall = Up
		}
	}
	return overall
}
