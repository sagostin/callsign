package queuecallback

import (
	"errors"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestLiveAgentStates(t *testing.T) {
	const now = int64(1_000_000)
	for name, c := range map[string]struct {
		row   map[string]string
		inUse bool
		want  LiveAgent
	}{
		"ready":              {row: map[string]string{"status": "Available", "state": "Waiting", "last_status_change": "999000", "last_bridge_end": "999400", "wrap_up_time": "10"}, want: LiveAgent{State: AgentReady, For: 600}},
		"never had a call":   {row: map[string]string{"status": "Available", "state": "Waiting", "last_status_change": "999990", "wrap_up_time": "10"}, want: LiveAgent{State: AgentReady, For: 10}},
		"signed out":         {row: map[string]string{"status": "Logged Out", "state": "Waiting"}, want: LiveAgent{State: AgentSignedOut, For: -1}},
		"break":              {row: map[string]string{"status": "On Break", "state": "Waiting", "last_status_change": "999940"}, inUse: true, want: LiveAgent{State: AgentOnBreak, For: 60}},
		"break while on one": {row: map[string]string{"status": "On Break", "state": "In a queue call", "last_bridge_start": "999700"}, want: LiveAgent{State: AgentTalking, For: 300}},
		"ringing":            {row: map[string]string{"status": "Available", "state": "Receiving", "last_offered_call": "999995"}, inUse: true, want: LiveAgent{State: AgentRinging, For: 5}},
		"another call":       {row: map[string]string{"status": "Available", "state": "Waiting"}, inUse: true, want: LiveAgent{State: AgentOtherCall, For: -1}},
		"wrap-up":            {row: map[string]string{"status": "Available", "state": "Waiting", "last_bridge_end": "999996", "wrap_up_time": "10"}, want: LiveAgent{State: AgentWrapUp, For: 4, ReadyIn: 6}},
		"missed one":         {row: map[string]string{"status": "Available", "state": "Waiting", "ready_time": "1000060"}, want: LiveAgent{State: AgentHeld, For: -1, ReadyIn: 60}},
		"something new":      {row: map[string]string{"status": "Elsewhere", "state": "Waiting"}, want: LiveAgent{State: AgentUnknown, For: -1}},
	} {
		c.row["name"], c.want.Name = "1001@one.test", "1001@one.test"
		if got := liveAgent(c.row, map[string]bool{"1001@one.test": c.inUse}, now); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestLookListsWaitingCallersLongestFirst(t *testing.T) {
	s := listSwitch("queue|cid_number|cid_name|joined_epoch|state\n" +
		"Sales|+15125550192|Lee|990|Waiting\n" +
		"Sales|+15125550191|Pat | Co|900|Trying\n" + // a "|" in a caller's name
		"Sales|+15125550193|Kim|800|Answered\n" +
		"Sales|+15125550194|Jo|700|Abandoned\n+OK\n")
	got, _, err := Look(s, "Sales", nil, time.Unix(1000, 0))
	if err != nil || len(got) != 2 || got[0] != (WaitingCaller{"+15125550191", "Pat | Co", 100}) || got[1] != (WaitingCaller{"+15125550192", "Lee", 10}) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := Look(listSwitch("-ERR no reply"), "Sales", nil, time.Unix(1000, 0)); err == nil {
		t.Error("a queue that can't be read looks empty")
	}
}

type listSwitch string

func (s listSwitch) API(cmd string) (string, error) {
	if strings.Contains(cmd, "list members") {
		return string(s), nil
	}
	return "+OK\n", nil
}

func TestCancel(t *testing.T) {
	f := setup(t)
	cancel := func(tenant, queue, id uint) error { return Cancel(f.db, tenant, queue, id, "pat", f.now) }
	f.request("+15125550191")
	if err := cancel(2, f.q.ID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("another tenant's: %v", err)
	}
	if err := cancel(1, f.q.ID+1, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("another queue's: %v", err)
	}
	if err := cancel(1, f.q.ID, 1); err != nil {
		t.Fatal(err)
	}
	if cb := f.want(1, models.CallbackCancelled, 0, "Cancelled by pat"); cb.CompletedAt == nil {
		t.Error("not closed")
	}
	f.tick()
	f.calls(0)
	if err := cancel(1, f.q.ID, 1); !errors.Is(err, ErrStarted) {
		t.Errorf("twice: %v", err)
	}

	// They can ask again. Once it rings it can't be cancelled.
	f.request("+15125550191")
	f.s.during = func() {
		if err := cancel(1, f.q.ID, 2); !errors.Is(err, ErrStarted) {
			t.Errorf("while ringing: %v", err)
		}
	}
	f.tick()
	f.calls(1)
	f.want(2, models.CallbackConnected, 1, "")
}
