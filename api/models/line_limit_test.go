package models

import (
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func lineDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&TenantProfile{}, &Tenant{}, &Extension{}, &EmergencyCall{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestTenantLimitsOverrideThePlan(t *testing.T) {
	db := lineDB(t)
	plan := TenantProfile{Name: "small", MaxExtensions: 5, MaxChannels: 4}
	db.Create(&plan)
	tenant := Tenant{ID: 1, Name: "A", Domain: "a.test", Enabled: true}
	db.Create(&tenant)
	db.Create(&Extension{TenantID: 1, Extension: "1001", Enabled: true})
	db.Create(&Extension{TenantID: 1, Extension: "1002", Enabled: true})

	for _, c := range []struct {
		settings   string
		plan       *uint
		extensions bool // two more fit
		lines      int
	}{
		{`{}`, nil, true, -1},
		{`{}`, &plan.ID, true, 4},
		{`{"max_extensions":3,"max_channels":2}`, &plan.ID, false, 2},
		{`{"max_extensions":3,"max_channels":2}`, nil, false, 2}, // no plan at all
		{`{"max_extensions":null,"max_channels":""}`, &plan.ID, true, 4},
		{`{"max_extensions":0,"max_channels":0}`, &plan.ID, true, 4},
		{`{"max_extensions":-1,"max_channels":-1}`, &plan.ID, true, -1},
	} {
		if err := db.Model(&tenant).Updates(map[string]interface{}{"settings": c.settings, "profile_id": c.plan}).Error; err != nil {
			t.Fatal(err)
		}
		if err := CheckTenantLimit(db, 1, LimitExtensions, 2); (err == nil) != c.extensions {
			t.Errorf("%s: extensions: %v", c.settings, err)
		}
		if got := MaxLines(db, 1); got != c.lines {
			t.Errorf("%s: %d lines, want %d", c.settings, got, c.lines)
		}
	}
}

func TestLinesNeverStopEmergencyCalls(t *testing.T) {
	db := lineDB(t)
	db.Create(&Tenant{ID: 1, Name: "A", Domain: "a.test", Enabled: true, Settings: `{"max_channels":2}`})
	now := time.Now()

	if got := LineVars(db, 1, false); !strings.Contains(got, "callsign_lines 1 2 !NORMAL_CIRCUIT_CONGESTION'") {
		t.Error(got)
	}
	if got := LineVars(db, 1, true); !strings.Contains(got, "callsign_lines 1 -1 ") {
		t.Error(got)
	}
	if got := LineVarsFrom(1); SafeExpansion(got) != got {
		t.Error("the limit variable would not be filled in:", got)
	}
	in := func(want string) {
		t.Helper()
		if got := InboundLineLimit(db, 1, now); !strings.HasPrefix(got, "hash callsign_lines 1 "+want+" ") {
			t.Error(got)
		}
	}
	in("2")
	// Emergency services calling back get in.
	db.Create(&EmergencyCall{TenantID: 2, CallID: "other", StartedAt: now})
	in("2")
	db.Create(&EmergencyCall{TenantID: 1, CallID: "a", StartedAt: now.Add(-50 * time.Minute)})
	in("-1")
	now = now.Add(20 * time.Minute)
	in("2")
}

func TestLinesFull(t *testing.T) {
	db := lineDB(t)
	db.Create(&Tenant{ID: 1, Name: "A", Domain: "a.test", Enabled: true, Settings: `{"max_channels":2}`})
	db.Create(&Tenant{ID: 2, Name: "B", Domain: "b.test", Enabled: true})
	say := func(out string, err error) func(string) (string, error) {
		return func(string) (string, error) { return out, err }
	}
	for _, c := range []struct {
		tenant uint
		api    func(string) (string, error)
		want   bool
	}{
		{1, say("1\n", nil), false},
		{1, say("2\n", nil), true},
		{1, say("3", nil), true},
		{1, say("-ERR no", nil), false},
		{1, say("", errors.New("not connected")), false},
		{2, say("99", nil), false},
	} {
		if got := LinesFull(db, c.api, c.tenant); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestWithLegVars(t *testing.T) {
	if got := WithLegVars("a=1", "user/1@x"); got != "[a=1]user/1@x" {
		t.Error(got)
	}
	if got := WithLegVars("a=1", "[b=2]user/1@x"); got != "[a=1,b=2]user/1@x" {
		t.Error(got)
	}
}
