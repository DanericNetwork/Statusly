package state

import (
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

func TestNext(t *testing.T) {
	tests := []struct {
		name    string
		cur     Location
		retries int
		result  check.Status
		want    Location
		changed bool
	}{
		{"first check up", Location{Pending, 0}, 0, check.Up, Location{Up, 0}, true},
		{"first check down without retries", Location{Pending, 0}, 0, check.Down, Location{Down, 1}, true},
		{"first check down within retries", Location{Pending, 0}, 2, check.Down, Location{Pending, 1}, false},
		{"pending goes down after its retries", Location{Pending, 2}, 2, check.Down, Location{Down, 3}, true},
		{"pending comes up after failures", Location{Pending, 2}, 2, check.Up, Location{Up, 0}, true},
		{"up stays up", Location{Up, 0}, 2, check.Up, Location{Up, 0}, false},
		{"up, first failure within retries", Location{Up, 0}, 2, check.Down, Location{Up, 1}, false},
		{"up, second failure within retries", Location{Up, 1}, 2, check.Down, Location{Up, 2}, false},
		{"up goes down on retries+1", Location{Up, 2}, 2, check.Down, Location{Down, 3}, true},
		{"up goes down at once without retries", Location{Up, 0}, 0, check.Down, Location{Down, 1}, true},
		{"one success clears the failures", Location{Up, 2}, 2, check.Up, Location{Up, 0}, false},
		{"down keeps counting", Location{Down, 3}, 2, check.Down, Location{Down, 4}, false},
		{"one success brings down up", Location{Down, 7}, 2, check.Up, Location{Up, 0}, true},
		// Retries raised while down: the failures are below them now, but
		// only a success brings it up.
		{"down stays down below raised retries", Location{Down, 1}, 5, check.Down, Location{Down, 2}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := Next(tt.cur, tt.retries, tt.result)
			if got != tt.want || changed != tt.changed {
				t.Errorf("Next(%v, %d, %s) = %v, %v; want %v, %v", tt.cur, tt.retries, tt.result, got, changed, tt.want, tt.changed)
			}
		})
	}
}

// A monitor with retries = 2 goes down on the third failure in a row.
func TestNextRunOfFailures(t *testing.T) {
	loc := Location{State: Up}
	for i, want := range []State{Up, Up, Down, Down} {
		loc, _ = Next(loc, 2, check.Down)
		if loc.State != want {
			t.Fatalf("after failure %d: %s, want %s", i+1, loc.State, want)
		}
	}
	if loc, _ = Next(loc, 2, check.Up); loc != (Location{State: Up}) {
		t.Errorf("after a success: %v", loc)
	}
}

func TestNeeded(t *testing.T) {
	tests := []struct {
		rule Rule
		n    int
		want int
	}{
		{Any, 1, 1}, {Any, 2, 1}, {Any, 5, 1},
		{Quorum, 1, 1}, {Quorum, 2, 2}, {Quorum, 3, 2}, {Quorum, 4, 3}, {Quorum, 5, 3},
		{All, 1, 1}, {All, 2, 2}, {All, 5, 5},
		{"", 3, 2}, // an unknown rule counts as quorum
	}
	for _, tt := range tests {
		if got := tt.rule.Needed(tt.n); got != tt.want {
			t.Errorf("%q.Needed(%d) = %d, want %d", tt.rule, tt.n, got, tt.want)
		}
	}
}

func TestDerive(t *testing.T) {
	up, down, pending := View{State: Up}, View{State: Down}, View{State: Pending}
	offUp, offDown := View{State: Up, Offline: true}, View{State: Down, Offline: true}
	offPending := View{State: Pending, Offline: true}
	tests := []struct {
		name      string
		rule      Rule
		locations []View
		want      State
	}{
		// One location: every rule follows it.
		{"any: no locations", Any, nil, Pending},
		{"any: one pending", Any, []View{pending}, Pending},
		{"any: one up", Any, []View{up}, Up},
		{"any: one down", Any, []View{down}, Down},
		{"quorum: one down", Quorum, []View{down}, Down},
		{"all: one down", All, []View{down}, Down},
		{"all: one up", All, []View{up}, Up},

		// any: one location down is enough.
		{"any: all up", Any, []View{up, up, up}, Up},
		{"any: 1 of 3 down", Any, []View{up, down, up}, Down},
		{"any: down and pending", Any, []View{down, pending}, Down},
		{"any: up and pending", Any, []View{pending, up}, Up},
		{"any: all pending", Any, []View{pending, pending}, Pending},

		// quorum: more than half.
		{"quorum: 3 up", Quorum, []View{up, up, up}, Up},
		{"quorum: 1 of 3 down", Quorum, []View{up, down, up}, Degraded},
		{"quorum: 2 of 3 down", Quorum, []View{down, up, down}, Down},
		{"quorum: 3 of 3 down", Quorum, []View{down, down, down}, Down},
		{"quorum: 1 of 2 down", Quorum, []View{up, down}, Degraded},
		{"quorum: 2 of 2 down", Quorum, []View{down, down}, Down},
		{"quorum: 2 of 4 down", Quorum, []View{down, up, down, up}, Degraded},
		{"quorum: 3 of 4 down", Quorum, []View{down, up, down, down}, Down},
		// A pending location counts toward the locations, not as down.
		{"quorum: 1 down of 3, others pending", Quorum, []View{down, pending, pending}, Degraded},
		{"quorum: 2 down of 3, one pending", Quorum, []View{down, pending, down}, Down},

		// all: every location.
		{"all: 2 of 3 down", All, []View{down, down, up}, Degraded},
		{"all: 3 of 3 down", All, []View{down, down, down}, Down},
		{"all: down and pending", All, []View{down, pending}, Degraded},

		// An offline location doesn't count, whatever its state.
		{"quorum: offline down doesn't count", Quorum, []View{up, up, offDown}, Up},
		{"quorum: 1 of 2 counting down", Quorum, []View{up, down, offUp}, Degraded},
		{"quorum: 2 of 2 counting down", Quorum, []View{down, down, offUp}, Down},
		{"quorum: offline lowers the quorum", Quorum, []View{down, up, offPending, offPending}, Degraded},
		{"any: only an offline one down", Any, []View{up, offDown}, Up},
		{"any: one counting down", Any, []View{down, offUp}, Down},
		{"all: offline up doesn't keep it up", All, []View{down, down, offUp}, Down},
		{"all: offline down doesn't make it down", All, []View{down, up, offDown}, Degraded},
		{"any: every location offline", Any, []View{offDown, offUp}, Pending},
		{"quorum: every location offline", Quorum, []View{offDown}, Pending},
		{"all: every location offline", All, []View{offDown, offDown}, Pending},
		{"any: only the offline one is up", Any, []View{pending, offUp}, Pending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Derive(tt.rule, tt.locations); got != tt.want {
				t.Errorf("Derive(%s, %v) = %s, want %s", tt.rule, tt.locations, got, tt.want)
			}
		})
	}
}
