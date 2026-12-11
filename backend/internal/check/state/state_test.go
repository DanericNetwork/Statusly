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

func TestOverall(t *testing.T) {
	tests := []struct {
		name      string
		locations []State
		want      State
	}{
		{"no locations", nil, Pending},
		{"one pending", []State{Pending}, Pending},
		{"one up", []State{Up}, Up},
		{"one down", []State{Down}, Down},
		{"up and pending", []State{Pending, Up}, Up},
		{"down wins", []State{Up, Down, Pending}, Down},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Overall(tt.locations); got != tt.want {
				t.Errorf("Overall(%v) = %s, want %s", tt.locations, got, tt.want)
			}
		})
	}
}
