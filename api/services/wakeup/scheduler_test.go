package wakeup

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/events"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeDialer struct {
	mu      sync.Mutex
	up      bool
	calls   []string
	replies []string // originate's answer per call; "+OK" when empty
}

func (f *fakeDialer) IsConnected() bool { return f.up }
func (f *fakeDialer) DialAPI(cmd string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cmd)
	if len(f.replies) > 0 {
		r := f.replies[0]
		f.replies = f.replies[1:]
		return r, nil
	}
	return "+OK 1234", nil
}

type fixture struct {
	db  *gorm.DB
	d   *fakeDialer
	s   *Scheduler
	now time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// Calls run side by side, and shared in-memory tables lock.
	sql, _ := db.DB()
	sql.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Tenant{}, &models.WakeupCall{}, &models.Extension{}, &models.Connector{},
		&models.EventSubscription{}, &models.EventOutbox{}, &models.EventDelivery{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "Hotel", Domain: "hotel.test", Enabled: true})
	for _, e := range []string{"101", "102", "103", "104", "105", "106"} {
		db.Create(&models.Extension{TenantID: 1, Extension: e, Enabled: true})
	}
	f := &fixture{db: db, d: &fakeDialer{up: true}, now: time.Date(2026, 12, 23, 7, 0, 30, 0, time.UTC)}
	f.s = &Scheduler{DB: db, Dialer: f.d, Now: func() time.Time { return f.now }}
	return f
}

func (f *fixture) run() {
	f.s.RunDue()
	f.s.Wait()
}

func (f *fixture) add(t *testing.T, w models.WakeupCall) models.WakeupCall {
	t.Helper()
	w.TenantID = 1
	if w.Status == "" {
		w.Status = models.WakeupPending
	}
	if w.Purpose == "" {
		w.Purpose = models.PurposeWakeup
	}
	if w.Recurrence == "" {
		w.Recurrence = models.WakeupOnce
	}
	if w.Time == "" {
		w.Time = "07:00"
	}
	if w.NextRunAt == nil {
		due := f.now.Add(-30 * time.Second)
		w.NextRunAt = &due
	}
	if err := f.db.Create(&w).Error; err != nil {
		t.Fatal(err)
	}
	return w
}

func (f *fixture) reload(id uint) models.WakeupCall {
	var w models.WakeupCall
	f.db.First(&w, id)
	return w
}

// answer finishes the ringing attempt as the answered call would.
func (f *fixture) answer(t *testing.T, id uint, outcome string) {
	t.Helper()
	w := f.reload(id)
	if w.Status != models.WakeupRinging {
		t.Fatalf("not ringing: %+v", w)
	}
	Finish(f.db, &w, outcome, outcome, f.now)
}

func TestRingsOnceAndHandsTheCallBack(t *testing.T) {
	f := setup(t)
	w := f.add(t, models.WakeupCall{Extension: "101"})
	f.run()
	f.run() // no second ring while it's under way
	if len(f.d.calls) != 1 {
		t.Fatalf("calls = %v", f.d.calls)
	}
	cmd := f.d.calls[0]
	for _, want := range []string{"user/101@hotel.test", "callsign_app=featurecodes", Var + "=" + w.UUID.String(),
		"origination_caller_id_name='Wake-up call'", "&socket("} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q: %s", want, cmd)
		}
	}
	got := f.reload(w.ID)
	if got.Status != models.WakeupRinging || got.Attempts != 1 || got.OccurrenceAt == nil {
		t.Fatalf("ringing: %+v", got)
	}
	f.answer(t, w.ID, models.OutcomeAnswered) // no confirm asked
	if got := f.reload(w.ID); got.Status != models.WakeupCompleted || got.Outcome != models.OutcomeAnswered || got.NextRunAt != nil {
		t.Fatalf("done: %+v", got)
	}
}

func TestRetriesThenFails(t *testing.T) {
	f := setup(t)
	f.d.replies = []string{"-ERR NO_ANSWER", "-ERR USER_BUSY", "-ERR NO_ANSWER"}
	w := f.add(t, models.WakeupCall{Extension: "102", Confirm: true, Retries: 2, RetryMin: 5})
	f.run()
	got := f.reload(w.ID)
	if got.Status != models.WakeupPending || !strings.Contains(got.LastResult, "no answer; trying again at 07:05") {
		t.Fatalf("first: %+v", got)
	}
	f.now = f.now.Add(5 * time.Minute)
	f.run()
	if got = f.reload(w.ID); got.Attempts != 2 || !strings.HasPrefix(got.LastResult, "busy") {
		t.Fatalf("second: %+v", got)
	}
	f.now = f.now.Add(5 * time.Minute)
	f.run()
	got = f.reload(w.ID)
	if len(f.d.calls) != 3 || got.Status != models.WakeupFailed || got.Outcome != models.OutcomeNoAnswer || got.Attempts != 0 {
		t.Fatalf("final: %d calls, %+v", len(f.d.calls), got)
	}
}

func TestUnconfirmedRetriesAndConfirmEnds(t *testing.T) {
	f := setup(t)
	w := f.add(t, models.WakeupCall{Extension: "103", Confirm: true, Retries: 1, RetryMin: 3, SnoozeMin: 9})
	f.run()
	f.answer(t, w.ID, models.OutcomeAnswered) // answered, nobody pressed 1
	if got := f.reload(w.ID); got.Status != models.WakeupPending || got.Attempts != 1 {
		t.Fatalf("retry: %+v", got)
	}
	f.now = f.now.Add(3 * time.Minute)
	f.run()
	f.answer(t, w.ID, models.OutcomeSnoozed)
	got := f.reload(w.ID)
	if got.Status != models.WakeupPending || got.Snoozes != 1 || got.Attempts != 0 ||
		!got.NextRunAt.Equal(f.now.Add(9*time.Minute)) {
		t.Fatalf("snoozed: %+v", got)
	}
	f.now = f.now.Add(9 * time.Minute)
	f.run()
	f.answer(t, w.ID, models.OutcomeConfirmed)
	if got := f.reload(w.ID); got.Status != models.WakeupCompleted || got.Outcome != models.OutcomeConfirmed {
		t.Fatalf("confirmed: %+v", got)
	}
}

func TestDailyMovesToTomorrowAfterTheOutcome(t *testing.T) {
	f := setup(t)
	w := f.add(t, models.WakeupCall{Extension: "104", Recurrence: models.WakeupDaily, Confirm: true})
	f.run()
	if got := f.reload(w.ID); got.Status != models.WakeupRinging {
		t.Fatalf("ringing: %+v", got)
	}
	f.answer(t, w.ID, models.OutcomeConfirmed)
	got := f.reload(w.ID)
	if got.Status != models.WakeupPending || got.Outcome != models.OutcomeConfirmed || got.OccurrenceAt != nil ||
		!got.NextRunAt.Equal(time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("tomorrow: %+v", got)
	}
}

func TestWaitsWhileFreeSWITCHDownThenMisses(t *testing.T) {
	f := setup(t)
	f.d.up = false
	w := f.add(t, models.WakeupCall{Extension: "105"})
	f.run()
	if got := f.reload(w.ID); got.Status != models.WakeupPending || got.Attempts != 0 {
		t.Fatalf("should still be waiting: %+v", got)
	}
	f.now = f.now.Add(time.Hour)
	f.run()
	got := f.reload(w.ID)
	if len(f.d.calls) != 0 || got.Status != models.WakeupFailed || got.Outcome != models.OutcomeMissed {
		t.Fatalf("missed: calls=%v %+v", f.d.calls, got)
	}
}

func TestLostAttemptIsRetried(t *testing.T) {
	f := setup(t)
	w := f.add(t, models.WakeupCall{Extension: "106", Retries: 1, RetryMin: 5})
	f.run() // answered, but the call never reports back
	f.now = f.now.Add(Lease + time.Second)
	f.run()
	if got := f.reload(w.ID); got.Status != models.WakeupPending || !strings.Contains(got.LastResult, "lost") {
		t.Fatalf("lost: %+v", got)
	}
}

func TestCancelledWhileRingingStaysCancelled(t *testing.T) {
	f := setup(t)
	w := f.add(t, models.WakeupCall{Extension: "101", Retries: 2, RetryMin: 5})
	f.run()
	ringing := f.reload(w.ID)
	if err := Cancel(f.db, &ringing); err != nil {
		t.Fatal(err)
	}
	f.answer2(w.ID, models.OutcomeNoAnswer)
	if got := f.reload(w.ID); got.Status != models.WakeupCancelled || got.NextRunAt != nil {
		t.Fatalf("cancelled: %+v", got)
	}
	cancelled := f.add(t, models.WakeupCall{Extension: "102", Status: models.WakeupCancelled})
	f.run()
	if len(f.d.calls) != 1 || f.reload(cancelled.ID).Status != models.WakeupCancelled {
		t.Fatalf("a cancelled call rang: %v", f.d.calls)
	}
}

func (f *fixture) answer2(id uint, outcome string) {
	w := f.reload(id)
	w.Status = models.WakeupRinging // as the call still believes
	Finish(f.db, &w, outcome, outcome, f.now)
}

func TestDNDAndMissingExtension(t *testing.T) {
	f := setup(t)
	f.db.Model(&models.Extension{}).Where("extension = ?", "103").UpdateColumn("do_not_disturb", true)
	dnd := f.add(t, models.WakeupCall{Extension: "103", RespectDND: true, Retries: 2, RetryMin: 5})
	gone := f.add(t, models.WakeupCall{Extension: "999"})
	f.run()
	if got := f.reload(dnd.ID); got.Status != models.WakeupFailed || got.Outcome != models.OutcomeDND {
		t.Errorf("dnd: %+v", got)
	}
	if got := f.reload(gone.ID); got.Status != models.WakeupFailed || !strings.Contains(got.LastResult, "doesn't exist") {
		t.Errorf("missing: %+v", got)
	}
	if len(f.d.calls) != 0 {
		t.Errorf("rang: %v", f.d.calls)
	}
}

func TestOutcomeEvents(t *testing.T) {
	f := setup(t)
	conn := models.Connector{TenantID: 1, Name: "PMS", URL: "https://pms.example.com", Enabled: true}
	f.db.Create(&conn)
	f.db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: conn.ID, Events: []string{"schedule.*"}, Enabled: true})
	f.d.replies = []string{"-ERR NO_ANSWER"}
	f.add(t, models.WakeupCall{Extension: "101", ExternalRef: "res-42"})
	f.run()
	ok := f.add(t, models.WakeupCall{Extension: "102", Confirm: true})
	f.run()
	f.answer(t, ok.ID, models.OutcomeConfirmed)
	var rows []models.EventOutbox
	f.db.Order("id").Find(&rows)
	types := map[string]string{}
	for _, r := range rows {
		types[r.Type] = string(r.Envelope)
	}
	if !strings.Contains(types[events.ScheduleFailed], `"external_ref":"res-42"`) || !strings.Contains(types[events.ScheduleFailed], `"outcome":"no_answer"`) ||
		!strings.Contains(types[events.ScheduleCompleted], `"outcome":"confirmed"`) || !strings.Contains(types[events.ScheduleCompleted], ok.UUID.String()) {
		t.Errorf("events: %v", types)
	}
}

func TestDialFailure(t *testing.T) {
	for body, want := range map[string]string{"+OK abc": "", "-ERR USER_BUSY": models.OutcomeBusy, "-ERR NO_ANSWER": models.OutcomeNoAnswer,
		"-ERR USER_NOT_REGISTERED": models.OutcomeFailed, "": models.OutcomeFailed} {
		if got, _ := dialFailure(body, nil); got != want {
			t.Errorf("%q: got %q", body, got)
		}
	}
	// The event socket hands "-ERR CAUSE" over as an error.
	for msg, want := range map[string]string{"NORMAL_CLEARING\n": models.OutcomeNoAnswer, "-ERR USER_BUSY": models.OutcomeBusy,
		"SUBSCRIBER_ABSENT": models.OutcomeFailed, "connecting to FreeSWITCH: refused": models.OutcomeFailed} {
		if got, why := dialFailure("", errors.New(msg)); got != want || strings.Contains(why, "\n") {
			t.Errorf("error %q: got %q %q", msg, got, why)
		}
	}
}
