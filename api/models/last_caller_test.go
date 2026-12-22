package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newFCTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&LastCaller{}, &FeatureCode{}, &Tenant{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRecordLastCaller(t *testing.T) {
	db := newFCTestDB(t)
	if err := RecordLastCaller(db, 1, "1001", "4155550100", "Pat", false); err != nil {
		t.Fatal(err)
	}
	RecordLastCaller(db, 1, "1001", "1002", "Front Desk", false) // overwrites
	RecordLastCaller(db, 1, "1001", "1001", "Self", false)       // ignored
	RecordLastCaller(db, 2, "1001", "+442071234567", "", false)  // other tenant
	lc, ok := LastCallerOf(db, 1, "1001")
	if !ok || lc.Number != "1002" || lc.Name != "Front Desk" {
		t.Fatalf("got %+v %v", lc, ok)
	}
	RecordLastCaller(db, 1, "1001", "anonymous", "Anonymous", false)
	if lc, _ = LastCallerOf(db, 1, "1001"); !lc.Hidden {
		t.Fatal("an anonymous caller counts as withheld")
	}
	if _, ok := LastCallerOf(db, 1, "1009"); ok {
		t.Fatal("nobody called 1009")
	}
	var n int64
	db.Model(&LastCaller{}).Count(&n)
	if n != 2 {
		t.Fatalf("one row per tenant extension, got %d", n)
	}
}

func TestMigrateCallerIDFeatureCodes(t *testing.T) {
	db := newFCTestDB(t)
	a, b := Tenant{Name: "A", Domain: "a.test"}, Tenant{Name: "B", Domain: "b.test"}
	db.Create(&a)
	db.Create(&b)
	db.Create(&FeatureCode{TenantID: &a.ID, Code: "*67", CodeRegex: `^\*67(\d+)$`, Action: FCActionCallFlowToggle, Function: FnCallFlowToggle, Enabled: true})
	// B already uses *28 for something else: its *67 stays the call flow.
	for _, fc := range []FeatureCode{
		{TenantID: &b.ID, Code: "*67", Action: FCActionCallFlowToggle, Function: FnCallFlowToggle, Enabled: true},
		{TenantID: &b.ID, Code: "*28", Action: FCActionDND, Function: FnDNDSet, Params: FeatureParams{"mode": "toggle"}, Enabled: true},
	} {
		if err := db.Create(&fc).Error; err != nil {
			t.Fatalf("seed %s: %v", fc.Code, err)
		}
	}

	if err := MigrateCallerIDFeatureCodes(db); err != nil {
		t.Fatal(err)
	}
	code := func(tid uint, c string) FeatureCode {
		var fc FeatureCode
		db.Where("tenant_id = ? AND code = ?", tid, c).First(&fc)
		return fc
	}
	if fc := code(a.ID, "*28"); fc.Action != FCActionCallFlowToggle || fc.CodeRegex != `^\*28(\d+)$` {
		t.Fatalf("A's call flow should move to *28: %+v", fc)
	}
	if fc := code(a.ID, "*67"); fc.Function != FnCallerIDBlock {
		t.Fatalf("A should get *67 hide caller ID: %+v", fc)
	}
	if fc := code(a.ID, "*69"); fc.Function != FnCallReturn {
		t.Fatalf("A should get *69 call return: %+v", fc)
	}
	if fc := code(b.ID, "*67"); fc.Action != FCActionCallFlowToggle {
		t.Fatalf("B's *67 must stay its call flow: %+v", fc)
	}
	if fc := code(b.ID, "*69"); fc.Function != FnCallReturn {
		t.Fatalf("B still gets *69: %+v", fc)
	}
}
