package middleware

import (
	"testing"
	"time"
)

func TestProvisionLimiterWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	l := NewProvisionLimiter()
	l.now = func() time.Time { return now }

	for i := 0; i < provisionFree-1; i++ {
		if l.Failed("198.51.100.1") {
			t.Fatalf("locked after %d", i+1)
		}
	}
	if w := l.Wait("198.51.100.1"); w != 0 {
		t.Fatalf("waiting before the limit: %v", w)
	}
	if !l.Failed("198.51.100.1") {
		t.Errorf("the %dth refusal should lock", provisionFree)
	}
	if w := l.Wait("198.51.100.1"); w != provisionWindow {
		t.Errorf("wait = %v, want %v", w, provisionWindow)
	}
	if w := l.Wait("198.51.100.2"); w != 0 {
		t.Errorf("another address waits %v", w)
	}

	now = now.Add(provisionWindow + time.Second)
	if w := l.Wait("198.51.100.1"); w != 0 {
		t.Errorf("still waiting after the window: %v", w)
	}
}
