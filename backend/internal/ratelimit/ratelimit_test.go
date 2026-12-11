package ratelimit

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	l := New(2*time.Second, 3)
	l.now = func() time.Time { return now }

	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d refused within the burst", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait != 2*time.Second {
		t.Fatalf("past the burst: %v, wait %v", ok, wait)
	}
	// A refused request doesn't use up the next slot.
	ok, wait = l.Allow("a")
	if ok || wait != 2*time.Second {
		t.Fatalf("again past the burst: %v, wait %v", ok, wait)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another key shares the limit")
	}

	now = now.Add(2 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("refused after one refill")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("allowed two after one refill")
	}
}

// Idle keys are dropped once their bucket is full again, which changes
// nothing for them.
func TestSweep(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	l := New(time.Second, 5)
	l.now = func() time.Time { return now }
	l.Allow("idle")
	now = now.Add(4 * time.Second)
	l.Allow("busy")
	now = now.Add(sweepEvery)
	l.Allow("busy")
	if _, ok := l.buckets["idle"]; ok {
		t.Error("an idle key was kept")
	}
	if _, ok := l.buckets["busy"]; !ok {
		t.Error("a busy key was dropped")
	}
}
