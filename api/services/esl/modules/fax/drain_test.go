package fax

import (
	"testing"
	"time"
)

func TestDrain(t *testing.T) {
	defer draining.Store(false)
	s := New()
	s.calls.Add(1)
	s.send.running = 1
	if s.InFlight() != 2 {
		t.Fatalf("in flight %d, want 2", s.InFlight())
	}
	// Gives up at the limit and says how many were left.
	if left := s.Drain(0); left != 2 || !Draining() {
		t.Fatalf("drain(0) left %d, draining %v", left, Draining())
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.calls.Add(-1)
		s.send.mu.Lock()
		s.send.running--
		s.send.mu.Unlock()
	}()
	if left := s.Drain(5 * time.Second); left != 0 {
		t.Fatalf("drain left %d, want 0", left)
	}
}
