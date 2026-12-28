package models

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestEstimatedQueueWait(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&CallRecord{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	add := func(tenant uint, queue string, ago time.Duration, wait int) {
		r := CallRecord{UUID: uuid.New(), TenantID: tenant, QueueName: queue, StartTime: now.Add(-ago)}
		if wait >= 0 {
			r.QueueWaitSec = &wait
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	estimate := func() time.Duration { return EstimatedQueueWait(db, 1, "Sales", "one.test", now) }
	if got := estimate(); got != 0 {
		t.Fatalf("no calls: %s", got)
	}
	add(1, "Sales@one.test", 10*time.Minute, 100)
	add(1, "Sales@one.test", 5*time.Minute, 200)
	add(1, "Sales@one.test", 4*time.Minute, -1)   // nobody answered
	add(1, "Support@one.test", time.Minute, 900)  // another queue
	add(2, "Sales@two.test", time.Minute, 900)    // another tenant's Sales
	add(2, "Sales@one.test", time.Minute, 900)    // …even under the same name
	add(1, "Sales@one.test", 61*time.Minute, 900) // too long ago
	if got := estimate(); got != 150*time.Second {
		t.Fatalf("got %s, want 2m30s", got)
	}
	for i := 0; i < 10; i++ { // only the last ten count
		add(1, "Sales@one.test", time.Duration(i)*time.Second, 30)
	}
	if got := estimate(); got != 30*time.Second {
		t.Fatalf("got %s, want 30s", got)
	}
}

func TestSwitchQueueName(t *testing.T) {
	for in, want := range map[string]string{
		"sales":      "sales@one.test",
		"Sales Main": "'Sales Main@one.test'",
		// Nothing in a name can end the quotes or start another command.
		"Bob's":                       "Bobs@one.test",
		"a' x@two.test '":             "'a x@two.test @one.test'",
		`Sales Main\`:                 "'Sales Main@one.test'",
		"Sales\n\napi shutdown \"x\"": "'Salesapi shutdown x@one.test'",
	} {
		if got := SwitchQueueName(in, "one.test"); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
