package auth

import (
	"math"
	"net/netip"
	"sort"
	"sync"
	"time"
)

// Throttle rules from the spec: after FreeAttempts failures from an IP each further
// attempt waits longer (1 s, 2 s, 4 s, …); after LockAttempts the IP is locked out
// for LockFor. Failures are forgotten after LockFor without another failure.
const (
	FreeAttempts = 5
	LockAttempts = 10
	LockFor      = 15 * time.Minute
)

type ipRecord struct {
	failures    int
	lastFailure time.Time
	nextAllowed time.Time
	lockedUntil time.Time
}

// Throttle tracks failed sign-in attempts per client IP.
type Throttle struct {
	mu  sync.Mutex
	ips map[netip.Addr]*ipRecord
	now func() time.Time
}

// NewThrottle returns an empty Throttle using now for time.
func NewThrottle(now func() time.Time) *Throttle {
	return &Throttle{ips: map[netip.Addr]*ipRecord{}, now: now}
}

// Verdict is the result of Check.
type Verdict struct {
	Wait   time.Duration // how long until the next attempt is allowed; 0 means now
	Locked bool          // locked out, Wait is the time left on the lock
}

func (t *Throttle) get(ip netip.Addr) *ipRecord {
	r := t.ips[ip]
	if r != nil && r.lockedUntil.IsZero() && t.now().Sub(r.lastFailure) > LockFor {
		delete(t.ips, ip)
		return nil
	}
	if r != nil && !r.lockedUntil.IsZero() && !t.now().Before(r.lockedUntil) {
		delete(t.ips, ip) // lock served; start fresh
		return nil
	}
	return r
}

// Check reports whether ip may try now.
func (t *Throttle) Check(ip netip.Addr) Verdict {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.get(ip)
	if r == nil {
		return Verdict{}
	}
	now := t.now()
	if now.Before(r.lockedUntil) {
		return Verdict{Wait: r.lockedUntil.Sub(now), Locked: true}
	}
	if now.Before(r.nextAllowed) {
		return Verdict{Wait: r.nextAllowed.Sub(now)}
	}
	return Verdict{}
}

// Fail records a failed attempt. It returns how many attempts are left before the lock
// and whether this failure locked the IP.
func (t *Throttle) Fail(ip netip.Addr) (remaining int, locked bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.get(ip)
	if r == nil {
		r = &ipRecord{}
		t.ips[ip] = r
	}
	now := t.now()
	r.failures++
	r.lastFailure = now
	if r.failures >= LockAttempts {
		r.lockedUntil = now.Add(LockFor)
		return 0, true
	}
	if r.failures >= FreeAttempts {
		r.nextAllowed = now.Add(time.Duration(math.Pow(2, float64(r.failures-FreeAttempts))) * time.Second)
	}
	return LockAttempts - r.failures, false
}

// Succeed clears ip's record.
func (t *Throttle) Succeed(ip netip.Addr) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.ips, ip)
}

// Unlock clears a lock early (Settings → Security, Unlock IP). It reports whether
// ip was locked.
func (t *Throttle) Unlock(ip netip.Addr) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.get(ip)
	locked := r != nil && t.now().Before(r.lockedUntil)
	delete(t.ips, ip)
	return locked
}

// Lock is an IP locked out of signing in.
type Lock struct {
	IP    netip.Addr `json:"ip"`
	Until time.Time  `json:"until"`
}

// Locked lists the IPs locked now, soonest to end first.
func (t *Throttle) Locked() []Lock {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []Lock{}
	for ip := range t.ips {
		if r := t.get(ip); r != nil && t.now().Before(r.lockedUntil) {
			out = append(out, Lock{IP: ip, Until: r.lockedUntil})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until.Before(out[j].Until) })
	return out
}

// prune drops stale records so the map can't grow without bound.
func (t *Throttle) prune() {
	if len(t.ips) < 10000 {
		return
	}
	for ip := range t.ips {
		t.get(ip)
	}
}
