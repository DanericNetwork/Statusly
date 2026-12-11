// Package ratelimit limits requests per key, such as a client IP or a
// token, with a token bucket per key in memory. It suits endpoints that are
// called often and without a session, where counting in Postgres would cost
// a write per request; each backend counts on its own.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// sweepEvery is how often Allow drops the buckets of idle keys.
const sweepEvery = time.Minute

// Limiter allows burst requests per key at once and one more every
// interval after that. It is safe for concurrent use.
type Limiter struct {
	every time.Duration
	burst int
	now   func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

// New returns a Limiter of burst requests per key, refilled at one per
// every.
func New(every time.Duration, burst int) *Limiter {
	return &Limiter{every: every, burst: burst, now: time.Now, buckets: map[string]*bucket{}}
}

// Allow takes one request for key. When the key is over its limit it
// returns false and how long until the next request may go through.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{limiter: rate.NewLimiter(rate.Every(l.every), l.burst)}
		l.buckets[key] = b
	}
	b.seen = now
	r := b.limiter.ReserveN(now, 1)
	if !r.OK() {
		return false, l.every
	}
	if wait := r.DelayFrom(now); wait > 0 {
		r.CancelAt(now)
		return false, wait
	}
	return true, 0
}

// sweep drops the buckets that have been idle long enough to be full
// again: a full bucket is the same as a new one, so nothing is lost and
// the map stays as small as the keys in use.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < sweepEvery {
		return
	}
	l.lastSweep = now
	full := l.every * time.Duration(l.burst)
	for key, b := range l.buckets {
		if now.Sub(b.seen) >= full {
			delete(l.buckets, key)
		}
	}
}
