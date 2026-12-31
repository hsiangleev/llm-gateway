package server

import (
	"sync"
	"time"
)

type limitEntry struct {
	failures int
	firstAt  time.Time
}

type failureLimiter struct {
	mu      sync.Mutex
	entries map[string]*limitEntry
	max     int
	window  time.Duration
}

func newFailureLimiter(max int, window time.Duration) *failureLimiter {
	return &failureLimiter{entries: map[string]*limitEntry{}, max: max, window: window}
}

// allow reports whether another attempt may be made. It does not count the
// attempt; call fail after a rejected credential and reset after success.
func (l *failureLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return true, 0
	}
	if now.Sub(e.firstAt) >= l.window {
		delete(l.entries, key)
		return true, 0
	}
	if e.failures >= l.max {
		return false, l.window - now.Sub(e.firstAt)
	}
	return true, 0
}

func (l *failureLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok || now.Sub(e.firstAt) >= l.window {
		l.entries[key] = &limitEntry{failures: 1, firstAt: now}
		return
	}
	e.failures++
}

func (l *failureLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

func (l *failureLimiter) cleanup(now time.Time) {
	l.mu.Lock()
	for key, e := range l.entries {
		if now.Sub(e.firstAt) >= l.window {
			delete(l.entries, key)
		}
	}
	l.mu.Unlock()
}
