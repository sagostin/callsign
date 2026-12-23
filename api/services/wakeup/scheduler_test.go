package wakeup

import (
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeDialer struct {
	up    bool
	calls []string
}

func (f *fakeDialer) IsConnected() bool { return f.up }
func (f *fakeDialer) BgAPI(cmd string) (string, error) {
	f.calls = append(f.calls, cmd)
	return "+OK", nil
}

func setup(t *testing.T) (*gorm.DB, *fakeDialer, *Scheduler, time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.WakeupCall{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "Hotel", Domain: "hotel.test", Enabled: true})
	now := time.Date(2026, 12, 23, 7, 0, 30, 0, time.UTC)
	d := &fakeDialer{up: true}
	return db, d, &Scheduler{DB: db, Dialer: d, Now: func() time.Time { return now }}, now
}

func add(t *testing.T, db *gorm.DB, w models.WakeupCall) models.WakeupCall {
	t.Helper()
	w.TenantID = 1
	if w.Status == "" {
		w.Status = models.WakeupPending
	}
	if err := db.Create(&w).Error; err != nil {
		t.Fatal(err)
	}
	return w
}

func reload(db *gorm.DB, id uint) models.WakeupCall {
	var w models.WakeupCall
	db.First(&w, id)
	return w
}

func TestOnceRingsAndCompletes(t *testing.T) {
	db, d, s, now := setup(t)
	due := now.Add(-30 * time.Second)
	w := add(t, db, models.WakeupCall{Extension: "101", Time: "07:00", Recurrence: models.WakeupOnce, NextRunAt: &due})

	s.RunDue()
	s.RunDue() // no second ring

	if len(d.calls) != 1 || !strings.Contains(d.calls[0], "user/101@hotel.test") {
		t.Fatalf("calls = %v", d.calls)
	}
	got := reload(db, w.ID)
	if got.Status != models.WakeupCompleted || got.NextRunAt != nil || got.LastRunAt == nil {
		t.Fatalf("got %+v", got)
	}
}

func TestDailyMovesToTomorrow(t *testing.T) {
	db, d, s, now := setup(t)
	due := now.Add(-30 * time.Second)
	w := add(t, db, models.WakeupCall{Extension: "102", Time: "07:00", Recurrence: models.WakeupDaily, NextRunAt: &due})

	s.RunDue()

	got := reload(db, w.ID)
	if len(d.calls) != 1 || got.Status != models.WakeupPending || got.NextRunAt == nil ||
		!got.NextRunAt.Equal(time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("calls=%v got %+v", d.calls, got)
	}
}

func TestWaitsWhileFreeSWITCHDown(t *testing.T) {
	db, d, s, now := setup(t)
	d.up = false
	due := now.Add(-time.Minute)
	w := add(t, db, models.WakeupCall{Extension: "103", Time: "06:59", Recurrence: models.WakeupOnce, NextRunAt: &due})

	s.RunDue()

	if got := reload(db, w.ID); got.Status != models.WakeupPending || got.NextRunAt == nil {
		t.Fatalf("should still be waiting: %+v", got)
	}
}

func TestLateCallIsMissedNotRung(t *testing.T) {
	db, d, s, now := setup(t)
	due := now.Add(-2 * time.Hour)
	w := add(t, db, models.WakeupCall{Extension: "104", Time: "05:00", Recurrence: models.WakeupOnce, NextRunAt: &due})

	s.RunDue()

	got := reload(db, w.ID)
	if len(d.calls) != 0 || got.Status != models.WakeupFailed || !strings.HasPrefix(got.LastResult, "missed") {
		t.Fatalf("calls=%v got %+v", d.calls, got)
	}
}

func TestCancelledNeverRings(t *testing.T) {
	db, d, s, now := setup(t)
	due := now.Add(-30 * time.Second)
	add(t, db, models.WakeupCall{Extension: "105", Time: "07:00", Recurrence: models.WakeupOnce, Status: models.WakeupCancelled, NextRunAt: &due})

	s.RunDue()

	if len(d.calls) != 0 {
		t.Fatalf("calls = %v", d.calls)
	}
}
