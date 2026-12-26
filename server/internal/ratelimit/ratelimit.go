// Package ratelimit counts how often something is tried, so that guessing a link or a password is slow.
package ratelimit

import (
	"sync"
	"time"
)

// maxKeys bounds the memory of a limiter. A flood of different keys drops old counts rather than growing for ever.
const maxKeys = 10000

// Limiter is a token bucket per key: burst attempts at once, and one more every interval after that.
type Limiter struct {
	burst    float64
	interval time.Duration
	now      func() time.Time

	mu      sync.Mutex
	buckets map[string]bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

// New makes a limiter. now may be nil (the clock is then time.Now).
func New(burst int, interval time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{burst: float64(burst), interval: interval, now: now, buckets: map[string]bucket{}}
}

// refill is the number of attempts that key has now.
func (l *Limiter) refill(key string, at time.Time) float64 {
	b, ok := l.buckets[key]
	if !ok {
		return l.burst
	}
	return min(l.burst, b.tokens+float64(at.Sub(b.at))/float64(l.interval))
}

func (l *Limiter) wait(tokens float64) time.Duration {
	return time.Duration((1 - tokens) * float64(l.interval))
}

// Allow takes one attempt for key. When none is left it takes nothing and reports how long to wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.now()
	tokens := l.refill(key, at)
	if tokens < 1 {
		return false, l.wait(tokens)
	}
	if _, ok := l.buckets[key]; !ok && len(l.buckets) >= maxKeys {
		l.forget(at)
	}
	l.buckets[key] = bucket{tokens: tokens - 1, at: at}
	return true, 0
}

// Blocked reports whether key has no attempt left, without taking one.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tokens := l.refill(key, l.now())
	if tokens < 1 {
		return true, l.wait(tokens)
	}
	return false, 0
}

// forget drops the counts that are full again (they are the same as never seen), and everything if that is not enough.
func (l *Limiter) forget(at time.Time) {
	for k := range l.buckets {
		if l.refill(k, at) >= l.burst {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) >= maxKeys {
		l.buckets = map[string]bucket{}
	}
}
