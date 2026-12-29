package broadcast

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

// fakeDialer answers each originate by the number in it.
type fakeDialer struct {
	mu      sync.Mutex
	down    bool
	calls   []string
	usage   string           // lines in use
	replies map[string]error // by a part of the command; nil answers
}

func (f *fakeDialer) IsConnected() bool { return !f.down }
func (f *fakeDialer) DialAPI(cmd string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(cmd, "limit_usage ") {
		return f.usage, nil
	}
	f.calls = append(f.calls, cmd)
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
	d   *fakeDialer
	w   *Worker
	now time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.TenantProfile{}, &models.Tenant{}, &models.ModuleState{}, &models.Extension{}, &models.Destination{},
		&models.Gateway{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.CallBlock{}, &models.Recording{},
		&models.BroadcastCampaign{}, &models.BroadcastRecipient{}, &models.BroadcastOptOut{}); err != nil {
		t.Fatal(err)
	}
	gw2 := uint(2)
	for _, v := range []interface{}{
		&models.Tenant{ID: 1, Name: "Harbour, Dental", Domain: "one.test", Enabled: true},
		&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleCallBroadcast, Enabled: true},
		&models.Extension{TenantID: 1, Extension: "1001", Enabled: true},
		&models.Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true},
		&models.Gateway{GatewayName: "main", Enabled: true},
		&models.Gateway{GatewayName: "spare", Enabled: true},
		&models.DefaultOutboundRoute{Name: "Long Distance", DigitPrefix: "+1", Enabled: true, GatewayID: 1, Gateway2ID: &gw2},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, db: db, d: &fakeDialer{replies: map[string]error{}}, now: time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)}
	f.w = &Worker{DB: db, Dialer: f.d, Now: func() time.Time { return f.now }}
	return f
}

func (f *fixture) campaign(c models.BroadcastCampaign, numbers ...string) *models.BroadcastCampaign {
	f.t.Helper()
	c.TenantID = 1
	if c.Name == "" {
		c.Name = "Closed tomorrow"
	}
	if c.Status == "" {
		c.Status = models.BroadcastStatusRunning
	}
	if c.CallerID == "" {
		c.CallerID = "+15125550142"
	}
	c.Say = "We are closed tomorrow."
	if err := f.db.Create(&c).Error; err != nil {
		f.t.Fatal(err)
	}
	if err := models.SetBroadcastRecipients(f.db, &c, numbers); err != nil {
		f.t.Fatal(err)
	}
	return &c
}

func (f *fixture) tick() { f.w.Tick(); f.w.Wait() }

func (f *fixture) person(n string) models.BroadcastRecipient {
	f.t.Helper()
	var r models.BroadcastRecipient
	if err := f.db.Where("number = ?", n).First(&r).Error; err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) reload(c *models.BroadcastCampaign) *models.BroadcastCampaign {
	var out models.BroadcastCampaign
	f.db.First(&out, c.ID)
	return &out
}

func TestCallsGoOutThroughTheTenantsRoute(t *testing.T) {
	f := setup(t)
	c := f.campaign(models.BroadcastCampaign{}, "+15125550101", "1001")
	f.tick()
	if len(f.d.calls) != 2 {
		t.Fatalf("calls: %q", f.d.calls)
	}
	all := strings.Join(f.d.calls, "\n")
	for _, want := range []string{"}sofia/gateway/main/+15125550101 '&socket(", "}user/1001@one.test '&socket(",
		"origination_caller_id_number=+15125550142", "origination_caller_id_name='Harbour Dental'", "callsign_app=featurecodes",
		"callsign_route='Long Distance'"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	r := f.person("+15125550101")
	if r.Status != models.BroadcastAnswered || r.EndedAt != nil {
		t.Fatalf("after answering: %+v", r)
	}
	f.tick()
	if f.reload(c).Status != models.BroadcastStatusRunning {
		t.Fatal("finished while people were still listening")
	}
	Ended(f.db, 1, r.CallUUID, 12)
	Ended(f.db, 2, f.person("1001").CallUUID, 9) // another tenant can't close it
	f.tick()
	if f.reload(c).Status != models.BroadcastStatusRunning {
		t.Fatal("finished with a call still up")
	}
	Ended(f.db, 1, f.person("1001").CallUUID, 9)
	f.tick()
	if got := f.reload(c); got.Status != models.BroadcastStatusCompleted || got.CompletedAt == nil {
		t.Fatalf("not completed: %+v", got)
	}
	if r = f.person("+15125550101"); r.DurationS != 12 || len(f.d.calls) != 2 {
		t.Fatalf("duration %d, %d calls", r.DurationS, len(f.d.calls))
	}
}

func TestLimitCountsCallsUnderWay(t *testing.T) {
	f := setup(t)
	f.campaign(models.BroadcastCampaign{ConcurrentLimit: 2}, "+15125550101", "+15125550102", "+15125550103")
	f.tick()
	f.tick()
	if len(f.d.calls) != 2 {
		t.Fatalf("%d calls at once, want 2", len(f.d.calls))
	}
	Ended(f.db, 1, f.person("+15125550101").CallUUID, 5)
	f.tick()
	if len(f.d.calls) != 3 {
		t.Fatalf("%d calls after one ended, want 3", len(f.d.calls))
	}
}

func TestResultsAndRetries(t *testing.T) {
	f := setup(t)
	f.d.replies["5550101"] = errors.New("-ERR USER_BUSY")
	f.d.replies["5550102"] = errors.New("NO_ANSWER")
	f.d.replies["5550103"] = errors.New("-ERR UNALLOCATED_NUMBER")
	f.d.replies["5550104"] = errors.New("-ERR CALL_REJECTED")
	c := f.campaign(models.BroadcastCampaign{RetryAttempts: 1, RetryDelay: 600}, "+15125550101", "+15125550102", "+15125550103", "+15125550104")
	f.tick()
	f.tick() // too soon to try again
	if len(f.d.calls) != 4 {
		t.Fatalf("%d calls, want 4", len(f.d.calls))
	}
	f.now = f.now.Add(11 * time.Minute)
	f.tick()
	if len(f.d.calls) != 6 {
		t.Fatalf("%d calls after the wait, want 6 (busy and no answer again)", len(f.d.calls))
	}
	f.now = f.now.Add(time.Hour)
	f.tick()
	if len(f.d.calls) != 6 {
		t.Fatal("called more often than allowed")
	}
	for n, want := range map[string]string{"+15125550101": models.BroadcastBusy, "+15125550102": models.BroadcastNoAnswer,
		"+15125550103": models.BroadcastFailed, "+15125550104": models.BroadcastNoAnswer} {
		if r := f.person(n); r.Status != want {
			t.Errorf("%s: %s (%s), want %s", n, r.Status, r.Result, want)
		}
	}
	if f.reload(c).Status != models.BroadcastStatusCompleted {
		t.Error("not completed")
	}
}

func TestSecondGatewayOnlyForLineFaults(t *testing.T) {
	f := setup(t)
	f.d.replies["gateway/main/"] = errors.New("-ERR NETWORK_OUT_OF_ORDER")
	f.campaign(models.BroadcastCampaign{}, "+15125550101")
	f.tick()
	r := f.person("+15125550101")
	if len(f.d.calls) != 2 || !strings.Contains(f.d.calls[1], "gateway/spare/") || r.Status != models.BroadcastAnswered || r.Attempts != 1 {
		t.Fatalf("%+v\n%q", r, f.d.calls)
	}
	if !strings.Contains(f.d.calls[1], r.CallUUID) || strings.Contains(f.d.calls[0], r.CallUUID) {
		t.Error("the second call needs an id of its own")
	}
	// A dropped connection may have rung the phone: never a second call.
	f.d.replies = map[string]error{"5550102": errors.New("EOF")}
	f.campaign(models.BroadcastCampaign{Name: "b", RetryAttempts: 3}, "+15125550102")
	f.tick()
	f.now = f.now.Add(time.Hour)
	f.tick()
	if len(f.d.calls) != 3 || f.person("+15125550102").Status != models.BroadcastFailed {
		t.Fatalf("%d calls, %+v", len(f.d.calls), f.person("+15125550102"))
	}
}

func TestPausesWhenTheLineIsDown(t *testing.T) {
	f := setup(t)
	f.d.replies["sofia/"] = errors.New("-ERR NETWORK_OUT_OF_ORDER")
	var list []string
	for i := 0; i < 30; i++ {
		list = append(list, fmt.Sprintf("+151255501%02d", i))
	}
	c := f.campaign(models.BroadcastCampaign{ConcurrentLimit: 1}, list...)
	for i := 0; i < 12; i++ {
		f.tick()
	}
	got := f.reload(c)
	if got.Status != models.BroadcastStatusPaused || !strings.Contains(got.Note, "couldn't be placed") {
		t.Fatalf("%s %q", got.Status, got.Note)
	}
	if n, _ := models.CountBroadcasts(f.db, c.ID); n[c.ID].Failed != maxFaults || n[c.ID].Pending != 30-maxFaults {
		t.Fatalf("%+v", n[c.ID])
	}
}

func TestWhoIsNotCalled(t *testing.T) {
	f := setup(t)
	models.AddBroadcastOptOut(f.db, 1, "+15125550101", 0)
	models.AddBroadcastOptOut(f.db, 1, "+15125550101", 7) // twice is fine
	models.AddBroadcastOptOut(f.db, 2, "+15125550102", 0) // someone else's list
	f.db.Model(&models.Extension{}).Where("extension = ?", "1001").Update("do_not_disturb", true)
	f.campaign(models.BroadcastCampaign{ConcurrentLimit: 10}, "+15125550101", "+15125550102", "+447700900123", "1001", "1999")
	f.tick()
	if len(f.d.calls) != 1 || !strings.Contains(f.d.calls[0], "+15125550102") {
		t.Fatalf("calls: %q", f.d.calls)
	}
	for n, want := range map[string]string{"+15125550101": models.BroadcastSkipped, "+447700900123": models.BroadcastFailed,
		"1001": models.BroadcastNoAnswer, "1999": models.BroadcastFailed} {
		if r := f.person(n); r.Status != want {
			t.Errorf("%s: %s (%s), want %s", n, r.Status, r.Result, want)
		}
	}
}

func TestCallingHours(t *testing.T) {
	f := setup(t)
	f.db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"timezone":"America/Chicago"}`) // 09:00 there
	f.campaign(models.BroadcastCampaign{WindowStart: "09:30", WindowEnd: "17:00"}, "+15125550101")
	f.tick()
	if len(f.d.calls) != 0 {
		t.Fatal("called before opening")
	}
	f.now = f.now.Add(31 * time.Minute)
	f.tick()
	if len(f.d.calls) != 1 {
		t.Fatal("not called in calling hours")
	}
	c := models.BroadcastCampaign{WeekdaysOnly: true}
	if c.InWindow(time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)) {
		t.Error("called on a Saturday")
	}
}

func TestSchedule(t *testing.T) {
	f := setup(t)
	at := f.now.Add(time.Minute)
	c := f.campaign(models.BroadcastCampaign{Status: models.BroadcastStatusScheduled, ScheduledAt: &at}, "+15125550101")
	f.tick()
	if len(f.d.calls) != 0 {
		t.Fatal("started early")
	}
	f.now = at.Add(time.Second)
	f.tick()
	if len(f.d.calls) != 1 || f.reload(c).StartedAt == nil {
		t.Fatalf("not started: %+v", f.reload(c))
	}

	late := f.now.Add(-2 * time.Hour)
	c = f.campaign(models.BroadcastCampaign{Name: "late", Status: models.BroadcastStatusScheduled, ScheduledAt: &late}, "+15125550102")
	f.tick()
	if got := f.reload(c); got.Status != models.BroadcastStatusPaused || got.Note == "" || len(f.d.calls) != 1 {
		t.Fatalf("late start: %+v", got)
	}
	// Turned off meanwhile.
	f.db.Model(&models.ModuleState{}).Where("scope_id = 1").Update("enabled", false)
	c = f.campaign(models.BroadcastCampaign{Name: "off", Status: models.BroadcastStatusScheduled, ScheduledAt: &f.now}, "+15125550103")
	f.tick()
	if got := f.reload(c); got.Status != models.BroadcastStatusPaused || len(f.d.calls) != 1 {
		t.Fatalf("module off: %+v", got)
	}
}

func TestPauseRestartAndOutage(t *testing.T) {
	f := setup(t)
	c := f.campaign(models.BroadcastCampaign{ConcurrentLimit: 1}, "+15125550101", "+15125550102")
	f.d.down = true
	f.tick()
	if len(f.d.calls) != 0 || f.person("+15125550101").Attempts != 0 {
		t.Fatal("called while disconnected")
	}
	f.d.down = false
	f.tick()
	f.db.Model(c).Update("status", models.BroadcastStatusPaused)
	Ended(f.db, 1, f.person("+15125550101").CallUUID, 3)
	f.tick()
	if len(f.d.calls) != 1 {
		t.Fatal("called while paused")
	}
	// A call the last run never finished isn't placed again.
	f.db.Model(&models.BroadcastRecipient{}).Where("number = ?", "+15125550102").
		Updates(map[string]interface{}{"status": models.BroadcastCalling, "next_at": f.now.Add(-time.Second)})
	f.db.Model(c).Update("status", models.BroadcastStatusRunning)
	f.tick()
	if len(f.d.calls) != 1 || f.person("+15125550102").Status != models.BroadcastFailed || f.reload(c).Status != models.BroadcastStatusCompleted {
		t.Fatalf("%d calls, %+v, %s", len(f.d.calls), f.person("+15125550102"), f.reload(c).Status)
	}
	// A connection that couldn't be opened isn't a try.
	if o := readReply("", errors.New("connecting to FreeSWITCH: refused")); !o.unplaced {
		t.Errorf("%+v", o)
	}
}

func TestReady(t *testing.T) {
	f := setup(t)
	c := f.campaign(models.BroadcastCampaign{Status: models.BroadcastStatusDraft}, "+15125550101")
	if err := Ready(f.db, c); err != nil {
		t.Fatal(err)
	}
	bad := *c
	bad.Say = ""
	other := *c
	other.CallerID = "+15125559999"
	for want, c := range map[string]*models.BroadcastCampaign{"message": &bad, "no longer one of your numbers": &other} {
		if err := Ready(f.db, c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	f.db.Model(&models.DefaultOutboundRoute{}).Where("1 = 1").Update("enabled", false)
	if err := Ready(f.db, c); err == nil || !strings.Contains(err.Error(), "route") {
		t.Errorf("no route: %v", err)
	}
}

func TestWaitsForAFreeLine(t *testing.T) {
	f := setup(t)
	f.db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"max_channels":2}`)
	f.d.replies["sofia/"] = errors.New("-ERR " + models.LineCause)
	f.d.usage = "2"
	f.campaign(models.BroadcastCampaign{}, "+15125550101")
	for i := 0; i < maxFaults+2; i++ { // never paused, never given up on
		f.tick()
		f.now = f.now.Add(noLineWait + time.Second)
	}
	r := f.person("+15125550101")
	if r.Status != models.BroadcastPending || r.Attempts != 0 {
		t.Fatalf("%+v", r)
	}
	if len(f.d.calls) != maxFaults+2 || strings.Contains(strings.Join(f.d.calls, ""), "gateway/spare/") {
		t.Fatalf("our own limit is no reason to try the other carrier: %q", f.d.calls)
	}
	// With lines free, it is the carrier that is full: the other may not be.
	f.d.usage = "1"
	f.tick()
	if len(f.d.calls) != maxFaults+4 || f.person("+15125550101").Status != models.BroadcastFailed {
		t.Fatalf("%q", f.d.calls)
	}
}
