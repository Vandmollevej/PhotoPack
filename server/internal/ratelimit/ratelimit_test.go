package ratelimit

import (
	"strconv"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time           { return c.t }
func (c *clock) add(d time.Duration)      { c.t = c.t.Add(d) }
func newClock() *clock                    { return &clock{t: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)} }
func allowed(l *Limiter, key string) bool { ok, _ := l.Allow(key); return ok }

func TestBurstThenOnePerInterval(t *testing.T) {
	c := newClock()
	l := New(3, time.Minute, c.now)
	for i := range 3 {
		if !allowed(l, "a") {
			t.Fatalf("attempt %d of the burst was refused", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait <= 0 || wait > time.Minute {
		t.Fatalf("the fourth attempt: %v, wait %v", ok, wait)
	}
	c.add(59 * time.Second)
	if allowed(l, "a") {
		t.Fatal("refilled too early")
	}
	c.add(2 * time.Second)
	if !allowed(l, "a") || allowed(l, "a") {
		t.Fatal("exactly one attempt must be back")
	}
	c.add(time.Hour)
	for range 3 {
		if !allowed(l, "a") {
			t.Fatal("a full bucket never holds more than the burst")
		}
	}
	if allowed(l, "a") {
		t.Fatal("more than the burst")
	}
}

func TestKeysAreCountedApart(t *testing.T) {
	l := New(1, time.Minute, newClock().now)
	if !allowed(l, "a") || !allowed(l, "b") || allowed(l, "a") || allowed(l, "b") {
		t.Fatal("each key has its own count")
	}
}

func TestBlockedDoesNotTakeAnAttempt(t *testing.T) {
	l := New(1, time.Minute, newClock().now)
	for range 10 {
		if blocked, _ := l.Blocked("a"); blocked {
			t.Fatal("asking must not use the attempt")
		}
	}
	l.Allow("a")
	if blocked, wait := l.Blocked("a"); !blocked || wait <= 0 {
		t.Fatalf("blocked %v, wait %v", blocked, wait)
	}
}

func TestMemoryIsBounded(t *testing.T) {
	l := New(1, time.Minute, newClock().now)
	for i := range maxKeys * 3 {
		l.Allow(strconv.Itoa(i))
	}
	if n := len(l.buckets); n > maxKeys {
		t.Fatalf("%d keys kept", n)
	}
}
