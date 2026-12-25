package middleware

import (
	"sync"
	"time"
)

// ProvisionLimiter slows walking the provisioning URL for MAC addresses.
// Refused fetches are counted per client address over a window; an
// address refused provisionFree times waits until the oldest of those ages
// out. A phone that is set up fetches once and succeeds, so a whole office
// behind one address stays well under the limit, while trying the 16
// million MACs of one vendor prefix would take decades. Counts are per API
// instance, in memory, like SignInLimiter's.
type ProvisionLimiter struct {
	mu    sync.Mutex
	addrs map[string]*failures
	now   func() time.Time
}

const (
	provisionWindow = 15 * time.Minute
	provisionFree   = 50
)

// NewProvisionLimiter makes an empty limiter.
func NewProvisionLimiter() *ProvisionLimiter {
	return &ProvisionLimiter{addrs: map[string]*failures{}, now: time.Now}
}

// Wait is how long the address must wait before fetching again (0 when it
// may fetch now).
func (l *ProvisionLimiter) Wait(addr string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := l.recent(addr, now)
	if len(f) < provisionFree {
		return 0
	}
	if w := f[len(f)-provisionFree].Add(provisionWindow).Sub(now); w > 0 {
		return w
	}
	return 0
}

// Failed counts a refused fetch; it reports whether this one locked the
// address (for the log).
func (l *ProvisionLimiter) Failed(addr string) (locked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := append(l.recent(addr, now), now)
	l.addrs[addr] = &failures{times: f}
	if len(l.addrs) > 100000 {
		for k := range l.addrs {
			l.recent(k, now)
		}
	}
	return len(f) == provisionFree
}

func (l *ProvisionLimiter) recent(addr string, now time.Time) []time.Time {
	f := l.addrs[addr]
	if f == nil {
		return nil
	}
	i := 0
	for i < len(f.times) && now.Sub(f.times[i]) > provisionWindow {
		i++
	}
	f.times = f.times[i:]
	if len(f.times) == 0 {
		delete(l.addrs, addr)
		return nil
	}
	return append([]time.Time(nil), f.times...)
}
