package auth

import (
	"sync"
	"time"
)

type Limiter struct {
	Max    int
	Window time.Duration
	Now    func() time.Time

	mu      sync.Mutex
	entries map[string]*limitEntry
}

type limitEntry struct {
	attempts    []time.Time
	lockedUntil time.Time
	locks       int
	last        time.Time
}

const (
	maxLock        = 24 * time.Hour
	limiterMaxKeys = 20000
)

func NewLimiter(max int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{Max: max, Window: window, Now: now, entries: map[string]*limitEntry{}}
}

func (l *Limiter) Attempt(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	if len(l.entries) >= limiterMaxKeys {
		for k, e := range l.entries {
			if now.After(e.lockedUntil) && now.Sub(e.last) > l.Window {
				delete(l.entries, k)
			}
		}
	}
	e := l.entries[key]
	if e == nil || (now.Sub(e.last) > maxLock && now.After(e.lockedUntil)) {
		e = &limitEntry{}
		l.entries[key] = e
	}
	if wait := e.lockedUntil.Sub(now); wait > 0 {
		return wait
	}
	recent := e.attempts[:0]
	for _, t := range e.attempts {
		if now.Sub(t) < l.Window {
			recent = append(recent, t)
		}
	}
	e.attempts = append(recent, now)
	e.last = now
	if len(e.attempts) >= l.Max {
		lock := min(l.Window<<min(e.locks, 10), maxLock)
		e.lockedUntil = now.Add(lock)
		e.locks++
		e.attempts = nil
	}
	return 0
}

func (l *Limiter) Success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
