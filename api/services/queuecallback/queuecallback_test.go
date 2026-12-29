package queuecallback

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const agentCols = "name|instance_id|uuid|type|contact|status|state|max_no_answer|wrap_up_time|reject_delay_time|busy_delay_time|no_answer_delay_time|last_bridge_start|last_bridge_end|last_offered_call|last_status_change|no_answer_count|calls_answered|talk_time|ready_time|external_calls_count"

func agentRow(ext, status, state string, wrapUp, lastBridgeEnd, readyTime int64) string {
	return fmt.Sprintf("%s@one.test|single_box||callback|user/%s@one.test|%s|%s|3|%d|0|0|0|0|%d|0|0|0|0|0|%d|0",
		ext, ext, status, state, wrapUp, lastBridgeEnd, readyTime)
}

// fakeSwitch is mod_callcenter with a list of agents and members by queue,
// and answers each originate by the number in it.
type fakeSwitch struct {
	mu       sync.Mutex
	down     bool
	agents   map[string][]string
	members  map[string][]string
	channels string
	usage    string // lines in use
	calls    []string
	replies  map[string]error // by a part of the command; nil answers
	during   func()           // runs while a call rings
}

func (f *fakeSwitch) IsConnected() bool { return !f.down }
func (f *fakeSwitch) API(cmd string) (string, error) {
	list := func(cols string, rows []string) string {
		if len(rows) == 0 {
			return "+OK"
		}
		return cols + "\n" + strings.Join(rows, "\n") + "\n+OK\n"
	}
	if q, ok := strings.CutPrefix(cmd, "callcenter_config queue list agents "); ok {
		return list(agentCols, f.agents[q]), nil
	}
	if q, ok := strings.CutPrefix(cmd, "callcenter_config queue list members "); ok {
		return list("queue|instance_id|uuid|state", f.members[q]), nil
	}
	if strings.HasPrefix(cmd, "limit_usage ") {
		return f.usage, nil
	}
	if cmd == "show channels as json" {
		if f.channels == "" {
			return `{"row_count":0}`, nil
		}
		return f.channels, nil
	}
	return "", errors.New("-ERR unexpected " + cmd)
}
func (f *fakeSwitch) DialAPI(cmd string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cmd)
	if f.during != nil {
		f.during()
	}
	for part, err := range f.replies {
		if strings.Contains(cmd, part) {
			return "", err
		}
	}
	return "+OK 1234", nil
}

type fixture struct {
	t   *testing.T
	db  *gorm.DB
	s   *fakeSwitch
	w   *Worker
	q   *models.Queue
	now time.Time
}

const queueName = "'Sales Main@one.test'"

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.Extension{}, &models.Destination{},
		&models.Gateway{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.CallBlock{}, &models.CallEvent{}, &models.Queue{}, &models.QueueCallback{}); err != nil {
		t.Fatal(err)
	}
	gw2 := uint(2)
	q := &models.Queue{TenantID: 1, Name: "Sales Main", Extension: "8000", Enabled: true, CallbackEnabled: true}
	for _, v := range []interface{}{
		&models.Tenant{ID: 1, Name: "Harbour, Dental", Domain: "one.test", Enabled: true},
		&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleCallCenter, Enabled: true},
		&models.Extension{TenantID: 1, Extension: "1005", Enabled: true},
		&models.Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true},
		&models.Destination{TenantID: 1, DestinationNumber: "+15125550143", Enabled: true},
		&models.Gateway{GatewayName: "main", Enabled: true},
		&models.Gateway{GatewayName: "spare", Enabled: true},
		&models.DefaultOutboundRoute{Name: "Long Distance", DigitPrefix: "+", Enabled: true, GatewayID: 1, Gateway2ID: &gw2},
		q,
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, db: db, q: q, now: time.Now(),
		s: &fakeSwitch{replies: map[string]error{}, members: map[string][]string{},
			agents: map[string][]string{queueName: {agentRow("1001", "Available", "Waiting", 0, 0, 0)}}}}
	f.w = f.worker()
	return f
}

func (f *fixture) worker() *Worker {
	return &Worker{DB: f.db, Switch: f.s, Now: func() time.Time { return f.now }}
}

func (f *fixture) request(number string) {
	f.t.Helper()
	if err := Request(f.db, f.q, Caller{Number: number, Name: "Pat", Inbound: "+15125550142"}, f.now); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) tick() {
	f.w.Tick()
	f.w.Wait()
}

func (f *fixture) get(id uint) models.QueueCallback {
	f.t.Helper()
	var cb models.QueueCallback
	if err := f.db.First(&cb, id).Error; err != nil {
		f.t.Fatal(err)
	}
	return cb
}

func (f *fixture) want(id uint, status string, attempts int, result string) models.QueueCallback {
	f.t.Helper()
	cb := f.get(id)
	if cb.Status != status || cb.Attempts != attempts || !strings.Contains(cb.Result, result) {
		f.t.Fatalf("callback %d is %s after %d tries (%q), want %s after %d (%q)", id, cb.Status, cb.Attempts, cb.Result, status, attempts, result)
	}
	return cb
}

func (f *fixture) calls(n int) {
	f.t.Helper()
	if len(f.s.calls) != n {
		f.t.Fatalf("%d calls, want %d: %v", len(f.s.calls), n, f.s.calls)
	}
}

func TestCallbackRingsThroughTheRouteAndCompletes(t *testing.T) {
	f := setup(t)
	f.request("5125550191") // national: rung in E.164
	f.request("5125550191") // asked twice: one call
	f.tick()
	f.calls(1)
	cb := f.want(1, models.CallbackConnected, 1, "")
	for _, part := range []string{"sofia/gateway/main/+15125550191 ", "origination_uuid=" + cb.CallUUID, "callsign_app=queue",
		"queue_callback=+15125550191", "origination_caller_id_number=+15125550142", "origination_caller_id_name='Harbour Dental'",
		"domain_name=one.test", "callsign_gateway=main"} {
		if !strings.Contains(f.s.calls[0], part) {
			t.Errorf("no %q in %s", part, f.s.calls[0])
		}
	}
	if _, _, ok := Answered(f.db, 2, cb.CallUUID); ok {
		t.Error("another tenant's call matched")
	}
	if got, q, ok := Answered(f.db, 1, cb.CallUUID); !ok || got.ID != 1 || q.ID != f.q.ID {
		t.Fatal("the answered call isn't matched to its request")
	}
	Finish(f.db, cb.CallUUID, true, "Spoke to agent 1001")
	Ended(f.db, 1, cb.CallUUID, "NORMAL_CLEARING", 60, false, f.now) // the record can't undo it
	if cb = f.want(1, models.CallbackCompleted, 1, "agent 1001"); cb.CompletedAt == nil || cb.NextAt != nil {
		t.Errorf("not closed: %+v", cb)
	}
	f.now = f.now.Add(time.Hour)
	f.tick()
	f.calls(1)
}

func TestCallbackWaitsForAFreeAgent(t *testing.T) {
	now := time.Now().Unix()
	for name, c := range map[string]struct {
		agent    string
		member   string
		channels string
		calls    int
	}{
		"free":             {agent: agentRow("1001", "Available", "Waiting", 10, now-60, 0), calls: 1},
		"on demand":        {agent: agentRow("1001", "Available (On Demand)", "Waiting", 0, 0, 0), calls: 1},
		"logged out":       {agent: agentRow("1001", "Logged Out", "Waiting", 0, 0, 0)},
		"on break":         {agent: agentRow("1001", "On Break", "Waiting", 0, 0, 0)},
		"being offered":    {agent: agentRow("1001", "Available", "Receiving", 0, 0, 0)},
		"in a queue call":  {agent: agentRow("1001", "Available", "In a queue call", 0, 0, 0)},
		"wrapping up":      {agent: agentRow("1001", "Available", "Waiting", 60, now-5, 0)},
		"not ready yet":    {agent: agentRow("1001", "Available", "Waiting", 0, 0, now+60)},
		"on another call":  {agent: agentRow("1001", "Available", "Waiting", 0, 0, 0), channels: `{"row_count":1,"rows":[{"presence_id":"1001@one.test"}]}`},
		"someone else is":  {agent: agentRow("1001", "Available", "Waiting", 0, 0, 0), channels: `{"row_count":1,"rows":[{"presence_id":"1002@one.test"}]}`, calls: 1},
		"channels unknown": {agent: agentRow("1001", "Available", "Waiting", 0, 0, 0), channels: "-ERR"},
		"caller waiting":   {agent: agentRow("1001", "Available", "Waiting", 0, 0, 0), member: "q|single_box|u|Waiting"},
		"caller gone":      {agent: agentRow("1001", "Available", "Waiting", 0, 0, 0), member: "q|single_box|u|Abandoned", calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.s.agents[queueName], f.s.channels = []string{c.agent}, c.channels
			if c.member != "" {
				f.s.members[queueName] = []string{c.member}
			}
			f.request("+15125550191")
			f.tick()
			f.calls(c.calls)
			if c.calls == 0 {
				f.want(1, models.CallbackPending, 0, "")
			}
		})
	}
}

// One free agent gets one call, however many ask, queues share the agent
// or API servers look at once.
func TestOneCallPerFreeAgent(t *testing.T) {
	f := setup(t)
	other := &models.Queue{TenantID: 1, Name: "Support", Extension: "8001", Enabled: true}
	f.db.Create(other)
	f.s.agents["Support@one.test"] = f.s.agents[queueName] // the same person
	f.request("+15125550191")
	f.now = f.now.Add(time.Second)
	f.request("+15125550192")
	if err := Request(f.db, other, Caller{Number: "+15125550193", Inbound: "+15125550142"}, f.now); err != nil {
		t.Fatal(err)
	}
	second := f.worker()
	var wg sync.WaitGroup
	for _, w := range []*Worker{f.w, second, f.w, second} {
		wg.Add(1)
		go func() { defer wg.Done(); w.Tick() }()
	}
	wg.Wait()
	f.w.Wait()
	second.Wait()
	f.calls(1)
	f.want(1, models.CallbackConnected, 1, "") // the oldest
	f.tick()
	f.calls(1) // still waiting for the agent

	Finish(f.db, f.get(1).CallUUID, true, "")
	f.tick()
	f.calls(2)
	f.want(2, models.CallbackConnected, 1, "")
}

func TestCallbackRetriesThenGivesUp(t *testing.T) {
	f := setup(t)
	f.s.replies["+15125550191"] = errors.New("USER_BUSY\n")
	f.request("+15125550191")
	for try := 1; try <= 3; try++ {
		f.tick()
		f.calls(try)
		if try < 3 {
			f.want(1, models.CallbackPending, try, "Busy")
			f.now = f.now.Add(299 * time.Second)
			f.tick()
			f.calls(try) // not before the retry delay
			f.now = f.now.Add(2 * time.Second)
		}
	}
	f.want(1, models.CallbackFailed, 3, "Busy")
	f.now = f.now.Add(time.Hour)
	f.tick()
	f.calls(3)
}

func TestCallbackOutcomes(t *testing.T) {
	for cause, c := range map[string]struct {
		status, result string
		attempts       int
		calls          int
	}{
		"NO_ANSWER":                 {models.CallbackPending, "No answer", 1, 1},
		"UNALLOCATED_NUMBER":        {models.CallbackFailed, "isn't in service", 1, 1},
		"NORMAL_TEMPORARY_FAILURE":  {models.CallbackPending, "couldn't be placed", 1, 2}, // both gateways
		"not connected":             {models.CallbackPending, "", 0, 1},                   // never left: no try used
		"EOF":                       {models.CallbackCalling, "Ringing", 1, 1},            // unknown: its record decides
		"FreeSWITCH didn't answer…": {models.CallbackCalling, "Ringing", 1, 1},
	} {
		t.Run(cause, func(t *testing.T) {
			f := setup(t)
			f.s.replies["+15125550191"] = errors.New(cause)
			f.request("+15125550191")
			f.tick()
			f.calls(c.calls)
			f.want(1, c.status, c.attempts, c.result)
		})
	}
}

func TestSecondGatewayHasItsOwnCall(t *testing.T) {
	f := setup(t)
	f.s.replies["gateway/main"] = errors.New("NORMAL_TEMPORARY_FAILURE")
	var first string
	f.s.during = func() {
		if len(f.s.calls) == 1 {
			// The first gateway's record comes before the worker moves on.
			first = f.get(1).CallUUID
			Ended(f.db, 1, first, "NORMAL_TEMPORARY_FAILURE", 0, false, f.now)
		}
	}
	f.request("+15125550191")
	f.tick()
	f.calls(2)
	cb := f.want(1, models.CallbackConnected, 1, "")
	if cb.CallUUID == first || !strings.Contains(f.s.calls[1], "origination_uuid="+cb.CallUUID) || !strings.Contains(f.s.calls[1], "gateway/spare/") {
		t.Fatalf("second call isn't its own: %s", f.s.calls[1])
	}
}

// The API restarted while the phone rang: what happened to the call decides,
// and one it never hears of is not made twice.
func TestCallbackAfterARestart(t *testing.T) {
	ringing := func(t *testing.T) (*fixture, models.QueueCallback) {
		f := setup(t)
		f.s.replies["+15125550191"] = errors.New("EOF")
		f.request("+15125550191")
		f.tick()
		f.w = f.worker()
		f.s.replies = map[string]error{}
		return f, f.want(1, models.CallbackCalling, 1, "")
	}
	t.Run("nothing heard", func(t *testing.T) {
		f, _ := ringing(t)
		f.now = f.now.Add(lostAfter - time.Second)
		f.tick()
		f.want(1, models.CallbackCalling, 1, "")
		f.now = f.now.Add(2 * time.Second)
		f.tick()
		f.want(1, models.CallbackFailed, 1, "lost")
		f.calls(1)
	})
	t.Run("not answered", func(t *testing.T) {
		f, cb := ringing(t)
		Ended(f.db, 1, cb.CallUUID, "NO_ANSWER", 0, false, f.now)
		f.now = f.now.Add(settle + time.Second)
		f.tick()
		f.calls(1)
		f.want(1, models.CallbackPending, 1, "No answer")
		f.now = f.now.Add(301 * time.Second)
		f.tick()
		f.calls(2)
	})
	t.Run("answered, then cut off", func(t *testing.T) {
		f, cb := ringing(t)
		Ended(f.db, 1, cb.CallUUID, "NORMAL_CLEARING", 5, false, f.now)
		f.want(1, models.CallbackFailed, 1, "before an agent")
	})
	t.Run("spoke to an agent", func(t *testing.T) {
		f, cb := ringing(t)
		Ended(f.db, 1, cb.CallUUID, "NORMAL_CLEARING", 50, true, f.now)
		f.want(1, models.CallbackCompleted, 1, "")
	})
}

func TestCallbackEndStates(t *testing.T) {
	t.Run("expires", func(t *testing.T) {
		f := setup(t)
		f.s.agents = map[string][]string{}
		f.request("+15125550191")
		f.now = f.now.Add(7*time.Hour + 59*time.Minute)
		f.tick()
		f.want(1, models.CallbackPending, 0, "")
		f.now = f.now.Add(2 * time.Minute)
		f.s.agents[queueName] = []string{agentRow("1001", "Available", "Waiting", 0, 0, 0)}
		f.tick()
		f.want(1, models.CallbackExpired, 0, "No agent was free")
		f.calls(0)
	})
	t.Run("queue deleted", func(t *testing.T) {
		f := setup(t)
		f.request("+15125550191")
		f.db.Delete(f.q)
		f.tick()
		f.want(1, models.CallbackFailed, 0, "deleted")
		f.calls(0)
	})
	t.Run("rang again and was served", func(t *testing.T) {
		f := setup(t)
		f.request("+15125550191")
		Served(f.db, f.q, Caller{Number: "5125550191"})
		f.want(1, models.CallbackCompleted, 0, "rang again")
		f.tick()
		f.calls(0)
	})
	t.Run("blocked since", func(t *testing.T) {
		f := setup(t)
		f.request("+15125550191")
		f.db.Create(&models.CallBlock{TenantID: 1, Number: "+15125550191", Direction: models.BlockOutbound, Enabled: true})
		f.tick()
		f.want(1, models.CallbackFailed, 1, "call block")
		f.calls(0)
	})
	for name, off := range map[string]func(f *fixture){
		"queue off":   func(f *fixture) { f.db.Model(f.q).Update("enabled", false) },
		"tenant off":  func(f *fixture) { f.db.Model(&models.Tenant{ID: 1}).Update("enabled", false) },
		"module off":  func(f *fixture) { f.db.Model(&models.ModuleState{}).Where("1=1").Update("enabled", false) },
		"switch down": func(f *fixture) { f.s.down = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.request("+15125550191")
			off(f)
			f.tick()
			f.calls(0)
			f.want(1, models.CallbackPending, 0, "")
		})
	}
}

// Nobody is promised a call that can't, or mustn't, be made.
func TestAllowed(t *testing.T) {
	f := setup(t)
	f.db.Create(&models.CallBlock{TenantID: 1, Number: "+15125550166", Direction: models.BlockOutbound, Enabled: true})
	check := func(c Caller, ok bool) {
		t.Helper()
		err := Allowed(f.db, f.q, Target(f.db, 1, c), c.Inbound)
		if (err == nil) != ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	in := "+15125550142"
	check(Caller{Number: "+15125550191", Inbound: in}, true)
	check(Caller{Number: "anonymous", Inbound: in}, false)
	check(Caller{Number: "", Inbound: in}, false)
	check(Caller{Number: "911", Inbound: in}, false)
	check(Caller{Number: "1005", Inbound: in}, false) // an outside caller posing as an extension
	check(Caller{Number: "d_0a1b", Extension: "1005"}, true)
	check(Caller{Number: "+15125550143", Inbound: in}, false) // the tenant's own
	check(Caller{Number: "+15125550166", Inbound: in}, false) // blocked
	check(Caller{Number: "+15125550191"}, false)              // no number to call from
	check(Caller{Number: "+442071234567", Inbound: in}, false)
	f.q.CallbackInternational = true
	check(Caller{Number: "+442071234567", Inbound: in}, true)
	f.q.CallbackInternational = false
	f.db.Model(&models.Tenant{ID: 1}).Update("settings", `{"fallback_caller_id":"+15125550100"}`)
	check(Caller{Number: "+15125550191"}, true)
	f.db.Model(&models.DefaultOutboundRoute{}).Where("1=1").Update("enabled", false)
	check(Caller{Number: "+15125550191", Inbound: in}, false)
}

func TestCallerID(t *testing.T) {
	f := setup(t)
	f.db.Model(&models.Tenant{ID: 1}).Update("settings", `{"fallback_caller_id":"+15125550100"}`)
	f.q.CallbackCallerID = "+15125550143"
	for _, c := range []struct{ queue, inbound, want string }{
		{"+15125550143", "+15125550142", "+15125550143"},
		{"", "+15125550142", "+15125550142"},
		{"+15125559999", "+15125550142", "+15125550142"}, // no longer theirs
		{"", "+15125559999", "+15125550100"},
	} {
		f.q.CallbackCallerID = c.queue
		if got := callerID(f.db, f.q, c.inbound); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestCallbackToAnExtension(t *testing.T) {
	f := setup(t)
	if err := Request(f.db, f.q, Caller{Number: "d_0a1b", Extension: "1005"}, f.now); err != nil {
		t.Fatal(err)
	}
	f.tick()
	f.calls(1)
	if c := f.s.calls[0]; !strings.Contains(c, "}user/1005@one.test ") || !strings.Contains(c, "origination_caller_id_number=8000") {
		t.Fatal(c)
	}
}

func TestCallbackWaitsForAFreeLine(t *testing.T) {
	f := setup(t)
	f.db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"max_channels":2}`)
	f.s.replies["sofia/"] = errors.New("-ERR " + models.LineCause)
	f.s.usage = "2"
	f.request("+15125550191")
	for try := 1; try <= 5; try++ { // more than its tries
		f.tick()
		f.calls(try) // and never the other carrier
		f.want(1, models.CallbackPending, 0, "Waiting for a free line")
		f.now = f.now.Add(noLineWait + time.Second)
	}
	delete(f.s.replies, "sofia/")
	f.tick()
	f.calls(6)
}
