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
	only := []models.SwitchQueue{{Name: "Sales"}}
	got, _, err := Look(s, only, "one.test", nil, time.Unix(1000, 0))
	if err != nil || len(got) != 2 || got[0] != (WaitingCaller{Number: "+15125550191", Name: "Pat | Co", Waited: 100}) || got[1] != (WaitingCaller{Number: "+15125550192", Name: "Lee", Waited: 10}) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := Look(listSwitch("-ERR no reply"), only, "one.test", nil, time.Unix(1000, 0)); err == nil {
		t.Error("a queue that can't be read looks empty")
	}
}

// Callers of a queue and of its skills are one line: by priority, then by wait.
func TestLookPutsPriorityFirst(t *testing.T) {
	s := &fakeSwitch{}
	const cols = "queue|cid_number|cid_name|joined_epoch|base_score|state\n"
	sw := bySwitchQueue{s, map[string]string{
		"'Sales@one.test'":    cols + "q|1|a|900|0|Waiting\nq|2|b|990|1000000|Waiting\n+OK\n",
		"'Sales~s3@one.test'": cols + "q|3|c|800|0|Waiting\nq|4|d|999|2000000|Trying\nq|5|e|700|0|Answered\n+OK\n"}}
	if models.SwitchQueueName("Sales", "one.test") == "Sales@one.test" { // quoted only when it must be
		sw.out = map[string]string{"Sales@one.test": sw.out["'Sales@one.test'"], "Sales~s3@one.test": sw.out["'Sales~s3@one.test'"]}
	}
	queues := []models.SwitchQueue{{Name: "Sales"}, {Name: "Sales~s3", Skill: &models.QueueSkill{ID: 3, Name: "Spanish"}}, {Name: "Sales~s4", Skill: &models.QueueSkill{ID: 4}}}
	got, _, err := Look(sw, queues, "one.test", nil, time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	line := ""
	for _, c := range got {
		line += c.Number + c.Priority + c.Skill + " "
	}
	if line != "4urgentSpanish 2high 3Spanish 1 " || LongestWait(got) != 200 {
		t.Errorf("%q, longest %d", line, LongestWait(got))
	}
}

type bySwitchQueue struct {
	*fakeSwitch
	out map[string]string
}

func (s bySwitchQueue) API(cmd string) (string, error) {
	if q, ok := strings.CutPrefix(cmd, "callcenter_config queue list members "); ok {
		if out, ok := s.out[q]; ok {
			return out, nil
		}
		return "-ERR Queue not found!", nil
	}
	return "+OK\n", nil
}

// Callbacks go by priority, and one that needs a skill waits for someone with
// it until the queue widens.
func TestCallbackPriorityAndSkill(t *testing.T) {
	f := setup(t)
	if err := f.db.AutoMigrate(&models.QueueAgent{}, &models.QueueSkill{}, &models.QueueSkillAgent{}); err != nil {
		t.Fatal(err)
	}
	var ann models.Extension
	f.db.First(&ann)
	skill := uint(1)
	for _, v := range []interface{}{
		&models.QueueAgent{TenantID: 1, QueueID: f.q.ID, ExtensionID: ann.ID, AgentName: "1005@one.test"},
		&models.QueueSkill{TenantID: 1, Name: "Spanish"}, &models.QueueSkillAgent{TenantID: 1, SkillID: 1, ExtensionID: ann.ID},
	} {
		if err := f.db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.db.Model(f.q).Update("skill_wait", 60)
	ask := func(n, priority string, skill *uint, ago time.Duration) {
		if err := Request(f.db, f.q, Caller{Number: n, Inbound: "+15125550142", Priority: priority, Skill: skill}, f.now.Add(-ago)); err != nil {
			t.Fatal(err)
		}
	}
	// Only 1001 is free, who doesn't speak Spanish.
	ask("+15125550191", models.PriorityUrgent, &skill, 0)
	f.tick()
	f.calls(0)
	ask("+15125550192", "", nil, 50*time.Second)
	ask("+15125550193", models.PriorityHigh, nil, 0)
	f.tick()
	f.calls(1)
	if !strings.Contains(f.s.calls[0], "+15125550193") {
		t.Errorf("not the more urgent: %s", f.s.calls[0])
	}
	Finish(f.db, f.get(3).CallUUID, true, "")
	f.db.Delete(&models.QueueCallback{}, 2)
	f.now = f.now.Add(61 * time.Second)
	f.tick()
	f.calls(2)
	if !strings.Contains(f.s.calls[1], "+15125550191") {
		t.Errorf("not widened: %s", f.s.calls[1])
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
