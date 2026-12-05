package auth

import (
	"sync"
	"time"
)

// Limiter locks a key (normally a client IP) out for a while after too many
// failed attempts within a window.
//
// Begin reserves an attempt before its slow check (a bcrypt comparison
// takes a quarter of a second) and Done records how it ended, so attempts
// sent in parallel count before any of them has failed: a key may have at
// most max failures and attempts still running together. With Check and
// Fail alone, sixty requests sent at once would all be checked before the
// fifth failure locked the key.
type Limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	lockout time.Duration
	entries map[string]*limitEntry
}

type limitEntry struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
	running     int // attempts reserved by Begin and not yet Done
}

// maxEntries bounds memory use when many different IPs fail at once.
const maxEntries = 50_000

// BusyWait is the wait Begin reports when a key has as many attempts
// running as it has left: they end within a second or two.
const BusyWait = 2 * time.Second

// NewLimiter allows max failures per window, then locks the key for lockout.
func NewLimiter(max int, window, lockout time.Duration) *Limiter {
	return &Limiter{max: max, window: window, lockout: lockout, entries: map[string]*limitEntry{}}
}

// Check reports whether key may make an attempt at now, and if not, how long it must wait.
func (l *Limiter) Check(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e != nil && now.Before(e.lockedUntil) {
		return false, e.lockedUntil.Sub(now)
	}
	return true, 0
}

// Begin reserves an attempt for key at now. It refuses (ok false, with how
// long to wait) when the key is locked out, or when its failures in the
// window and its attempts still running already reach the limit; locked
// tells the two apart. Each reserved attempt must end with one call to Done.
func (l *Limiter) Begin(key string, now time.Time) (ok, locked bool, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e != nil && now.Before(e.lockedUntil) {
		return false, true, e.lockedUntil.Sub(now)
	}
	if e == nil {
		if len(l.entries) >= maxEntries {
			l.purge(now)
		}
		e = &limitEntry{windowStart: now}
		l.entries[key] = e
	} else if now.Sub(e.windowStart) > l.window {
		e.failures, e.windowStart = 0, now
	}
	if e.failures+e.running >= l.max {
		return false, false, BusyWait
	}
	e.running++
	return true, false, 0
}

// Done ends an attempt that Begin reserved for key. failed records a failure
// (as Fail does), atomically with the end of the attempt, so no other
// attempt can start in between.
func (l *Limiter) Done(key string, failed bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e != nil && e.running > 0 {
		e.running--
	}
	if failed {
		l.fail(key, now)
	} else if e != nil && e.running == 0 && e.failures == 0 && !now.Before(e.lockedUntil) {
		delete(l.entries, key)
	}
}

// Fail records a failed attempt for key.
func (l *Limiter) Fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fail(key, now)
}

func (l *Limiter) fail(key string, now time.Time) {
	if len(l.entries) >= maxEntries {
		l.purge(now)
	}
	e := l.entries[key]
	if e == nil {
		e = &limitEntry{windowStart: now}
		l.entries[key] = e
	} else if now.Sub(e.windowStart) > l.window {
		e.failures, e.windowStart = 0, now
	}
	e.failures++
	if e.failures >= l.max {
		e.lockedUntil = now.Add(l.lockout)
		e.failures = 0
		e.windowStart = now
	}
}

// Reset forgets failures for key, after a successful attempt. Attempts of
// the key that are still running keep their reservation.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return
	}
	if e.running == 0 {
		delete(l.entries, key)
		return
	}
	e.failures, e.lockedUntil = 0, time.Time{}
}

func (l *Limiter) purge(now time.Time) {
	for k, e := range l.entries {
		if e.running == 0 && !now.Before(e.lockedUntil) && now.Sub(e.windowStart) > l.window {
			delete(l.entries, k)
		}
	}
	// Still full: everything is recent. Dropping state is better than
	// growing without bound; locked-out keys and running attempts are kept.
	if len(l.entries) >= maxEntries {
		for k, e := range l.entries {
			if e.running == 0 && !now.Before(e.lockedUntil) {
				delete(l.entries, k)
			}
		}
	}
}
