package models

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func numbersDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(NumberModels()...); err != nil {
		t.Fatal(err)
	}
	return db
}

func mustCreate(t *testing.T, db *gorm.DB, v interface{}) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatal(err)
	}
}

func tid(id uint) *uint { return &id }

func conflicts(t *testing.T, db *gorm.DB, tenant uint, cand NumberCandidate) []NumberConflict {
	t.Helper()
	out, err := FindNumberConflicts(db, tenant, cand)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantOne(t *testing.T, got []NumberConflict, kind, number, reasonPart string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("want 1 conflict, got %+v", got)
	}
	c := got[0]
	if c.Kind != kind || c.Number != number || !strings.Contains(c.Reason, reasonPart) {
		t.Fatalf("got %+v, want kind %s number %s reason containing %q", c, kind, number, reasonPart)
	}
}

func TestNumberConflictLiteral(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &Extension{TenantID: 1, Extension: "1001", NumberAlias: "501"})
	mustCreate(t, db, &RingGroup{TenantID: 1, Name: "Sales", Extension: "2000"})
	mustCreate(t, db, &CallFlow{TenantID: 1, Name: "Night", Extension: "3000", FeatureCode: "*30"})

	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindRingGroup, 0, "1001")), NumberKindExtension, "1001", "Extension 1001 already uses 1001")
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindQueue, 0, "501")), NumberKindExtension, "501", "already uses 501")
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "2000")), NumberKindRingGroup, "2000", `Ring group "Sales" already uses 2000`)
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*30"})), NumberKindCallFlow, "*30", "")
	if got := conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "1002")); len(got) != 0 {
		t.Fatalf("free number reported: %+v", got)
	}
}

func TestNumberConflictRegexCodeVsLiteral(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &RingGroup{TenantID: 1, Name: "Lot", Extension: "*5799"})
	mustCreate(t, db, &Extension{TenantID: 1, Extension: "9001"})

	// A new pattern code against existing literals.
	park := FeatureCode{Code: "*57", CodeRegex: `^\*57(\d{2})$`}
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&park)), NumberKindRingGroup, "*5799", `also matches Ring group "Lot"`)
	outside := FeatureCode{Code: "*9", CodeRegex: `^9(\d{3})$`}
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&outside)), NumberKindExtension, "9001", "")

	// A regex code's bare Code is not dialable on its own (the dialplan
	// routes it by the regex), so *57 alone is free once the lot moved.
	if got := conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*57", CodeRegex: `^\*57(\d{3})$`})); len(got) != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestNumberConflictLiteralVsExistingRegexCode(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*80", CodeRegex: `^\*80(\d+)$`, Name: "Intercom", Action: FCActionIntercom})
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*1", CodeRegex: `^1(\d{3})$`, Name: "Thousands", Action: FCActionIntercom})

	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "1001")), NumberKindFeatureCode, "1001", "Feature code *1 (Thousands) pattern")
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindPageGroup, 0, "*8012")), NumberKindFeatureCode, "*8012", "Intercom")
	if got := conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "10001")); len(got) != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestNumberConflictSpeedDialOverlap(t *testing.T) {
	db := numbersDB(t)
	// The default provisioned speed dial code.
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*0", CodeRegex: `^\*0(\d)$`, Name: "Speed Dial", Action: FCActionSpeedDial})

	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*05"})), NumberKindFeatureCode, "*05", "Speed Dial")
	// Regex vs regex, found by sampling: *0 + digits.
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*0", CodeRegex: `^\*0(\d+)$`})), NumberKindFeatureCode, "*00", "both match *00")
	// Disjoint lengths don't overlap.
	if got := conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*0", CodeRegex: `^\*0(\d{2})$`})); len(got) != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
	// A speed dial group dialled as *0 + slot.
	group := SpeedDialEntries{{Slot: 5, Label: "Boss", Destination: "1001"}}
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindSpeedDialGroup, 0, SpeedDialNumbers("*0", group)...)), NumberKindFeatureCode, "*05", "")

	// Stored speed dial groups count too (entries read back from sqlite text).
	mustCreate(t, db, &SpeedDialGroup{TenantID: 1, Name: "Exec", Prefix: "#7", Entries: SpeedDialEntries{{Slot: 12}}})
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "#712"})), NumberKindSpeedDialGroup, "#712", `Speed dial group "Exec"`)
}

// A speed dial list whose prefix is a speed dial code's digits is served by
// that code, so the two don't clash; any other code on those digits does.
func TestNumberConflictSpeedDialServedByCode(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*0", CodeRegex: `^\*0(\d)$`, Name: "Speed Dial",
		Action: FCActionSpeedDial, Function: FnSpeedDial, Enabled: true})
	group := SpeedDialEntries{{Slot: 5, Label: "Boss", Destination: "1001"}}
	if got := conflicts(t, db, 1, SpeedDialCandidate(0, "*0", group)); len(got) != 0 {
		t.Errorf("list served by its speed dial code reported: %+v", got)
	}
	mustCreate(t, db, &SpeedDialGroup{TenantID: 1, Name: "Main", Prefix: "*0", Entries: group, Enabled: true})
	if got := conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*0", CodeRegex: `^\*0(\d)$`, Function: FnSpeedDial})); len(got) != 1 {
		t.Errorf("second speed dial code on *0: want only the first code, got %+v", got)
	}
	if got := conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*05", Function: FnDNDSet})); len(got) != 2 {
		t.Errorf("*05 DND code: want the list and the speed dial code, got %+v", got)
	}
}

func TestNumberConflictRegexVsRegex(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*57", CodeRegex: `^\*57(\d{2})$`, Name: "Park to Slot", Action: FCActionParkSlot})
	wantOne(t, conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*5", CodeRegex: `^\*5(\d{3})$`})), NumberKindFeatureCode, "*5700", "overlaps")
	if got := conflicts(t, db, 1, FeatureCodeCandidate(&FeatureCode{Code: "*58", CodeRegex: `^\*58(\d{2})$`})); len(got) != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestNumberConflictScope(t *testing.T) {
	db := numbersDB(t)
	ext := Extension{TenantID: 1, Extension: "1001"}
	mustCreate(t, db, &ext)
	mustCreate(t, db, &Extension{TenantID: 2, Extension: "2001"})
	off := Queue{TenantID: 1, Name: "Off", Extension: "3000"}
	mustCreate(t, db, &off)
	db.Model(&off).Update("enabled", false)
	gone := Conference{TenantID: 1, Name: "Gone", Extension: "4000"}
	mustCreate(t, db, &gone)
	db.Delete(&gone)
	mustCreate(t, db, &FeatureCode{TenantID: nil, Code: "*72", Name: "Global", Action: FCActionCallForward})

	// Tenant isolation.
	if got := conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, 0, "2001")); len(got) != 0 {
		t.Fatalf("other tenant's number reported: %+v", got)
	}
	// Disabled, deleted and tenant-less rows don't hold numbers.
	for _, n := range []string{"3000", "4000", "*72"} {
		if got := conflicts(t, db, 1, LiteralCandidate(NumberKindRingGroup, 0, n)); len(got) != 0 {
			t.Fatalf("%s: unexpected %+v", n, got)
		}
	}
	// Excluding self on update; same id of another kind is still a conflict.
	if got := conflicts(t, db, 1, LiteralCandidate(NumberKindExtension, ext.ID, "1001")); len(got) != 0 {
		t.Fatalf("self reported: %+v", got)
	}
	wantOne(t, conflicts(t, db, 1, LiteralCandidate(NumberKindRingGroup, ext.ID, "1001")), NumberKindExtension, "1001", "")
}
