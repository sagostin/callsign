package esl

import (
	"testing"
	"time"
)

func TestModuleExists(t *testing.T) {
	for out, want := range map[string]bool{"true": true, "true\n": true, "false": false, "": false, "-ERR no reply": false} {
		if got := moduleExists(out); got != want {
			t.Errorf("moduleExists(%q) = %v, want %v", out, got, want)
		}
	}
}

func TestOnConnectedRuns(t *testing.T) {
	c := NewClient("127.0.0.1", 0, "")
	c.connected() // no hook set: nothing happens
	ran := make(chan struct{})
	c.OnConnected(func() { close(ran) })
	c.connected()
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("the connect hook didn't run")
	}
}
