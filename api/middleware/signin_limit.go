package middleware

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// SignInLimiter slows password guessing. Failures are counted per account
// name (as typed, with its domain) and per client address over a window.
// An account that fails accountFree times waits before its next try, the
// wait doubling to accountMaxWait; an address that fails addressFree times
// waits out the window. A success clears the account's count. Counts are
// per API instance, in memory: enough to make guessing slow, and nothing
// to clean up.
type SignInLimiter struct {
	mu       sync.Mutex
	accounts map[string]*failures
	addrs    map[string]*failures
	now      func() time.Time
}

type failures struct {
	times []time.Time // within the window, oldest first
}

const (
	signInWindow   = 15 * time.Minute
	accountFree    = 5
	accountMaxWait = 15 * time.Minute
	addressFree    = 30
)

// NewSignInLimiter makes an empty limiter.
func NewSignInLimiter() *SignInLimiter {
	return &SignInLimiter{accounts: map[string]*failures{}, addrs: map[string]*failures{}, now: time.Now}
}

// AccountKey is the name an account's failures are counted under.
func AccountKey(kind, domain, name string) string {
	return kind + "|" + strings.ToLower(strings.TrimSpace(domain)) + "|" + strings.ToLower(strings.TrimSpace(name))
}

// Wait is how long the account and address must wait before trying again
// (0 when they may try now).
func (l *SignInLimiter) Wait(account, addr string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := time.Duration(0)
	if f := l.recent(l.accounts, account, now); len(f) >= accountFree {
		wait := 30 * time.Second << (len(f) - accountFree)
		if wait > accountMaxWait || wait <= 0 {
			wait = accountMaxWait
		}
		w = f[len(f)-1].Add(wait).Sub(now)
	}
	if f := l.recent(l.addrs, addr, now); len(f) >= addressFree {
		if aw := f[len(f)-addressFree].Add(signInWindow).Sub(now); aw > w {
			w = aw
		}
	}
	if w < 0 {
		return 0
	}
	return w
}

// Failed counts a failed attempt; it reports whether this one locked the
// account or address (for the audit log).
func (l *SignInLimiter) Failed(account, addr string) (locked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, x := range []struct {
		m    map[string]*failures
		key  string
		free int
	}{{l.accounts, account, accountFree}, {l.addrs, addr, addressFree}} {
		if x.key == "" {
			continue
		}
		f := l.recent(x.m, x.key, now)
		f = append(f, now)
		x.m[x.key] = &failures{times: f}
		if len(f) == x.free {
			locked = true
		}
	}
	if len(l.accounts)+len(l.addrs) > 100000 {
		l.sweep(now)
	}
	return locked
}

// Succeeded clears an account's failures.
func (l *SignInLimiter) Succeeded(account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.accounts, account)
}

func (l *SignInLimiter) recent(m map[string]*failures, key string, now time.Time) []time.Time {
	f := m[key]
	if f == nil {
		return nil
	}
	i := 0
	for i < len(f.times) && now.Sub(f.times[i]) > signInWindow {
		i++
	}
	f.times = f.times[i:]
	if len(f.times) == 0 {
		delete(m, key)
		return nil
	}
	return append([]time.Time(nil), f.times...)
}

func (l *SignInLimiter) sweep(now time.Time) {
	for _, m := range []map[string]*failures{l.accounts, l.addrs} {
		for k := range m {
			l.recent(m, k, now)
		}
	}
}

// WaitMessage says how long to wait, without saying whether the account
// exists.
func WaitMessage(w time.Duration) string {
	if w < time.Minute {
		return fmt.Sprintf("Too many failed sign-ins. Try again in %d seconds.", int(w.Seconds())+1)
	}
	return fmt.Sprintf("Too many failed sign-ins. Try again in %d minutes.", int(w.Minutes())+1)
}
