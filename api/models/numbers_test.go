package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// What an upgraded server may hold ends up as one list, and running it again
// changes nothing.
func TestSyncNumbers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Destination{}, &NumberGroup{}, &SystemNumber{}, &Location{}); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"One", "Two"} {
		db.Create(&Tenant{ID: uint(i + 1), Name: name, Domain: name + ".test"})
	}
	one, gone, dest := uint(1), uint(99), uint(77)
	trunk := uint(5)
	db.Create(&[]Destination{
		{TenantID: 1, DestinationNumber: "5125550101", Enabled: true},                          // stored without + and 1
		{TenantID: 1, DestinationNumber: "+15125550102", Enabled: true, OwnTrunkID: &trunk},    // a duplicate that loses
		{TenantID: 2, DestinationNumber: "+15125550102", Enabled: true, DestinationOrder: 900}, // the provider's
		{TenantID: 1, DestinationNumber: "+15125550103", Enabled: true, OwnTrunkID: &trunk},
	})
	rows := []SystemNumber{
		{PhoneNumber: "+15125550101", Status: NumberStatusAvailable},
		{PhoneNumber: "+15125550104", TenantID: &one, Description: "Fax", Status: NumberStatusAssigned},         // never reached its tenant
		{PhoneNumber: "+15125550105", TenantID: &one, DestinationID: &dest, Status: NumberStatusAssigned},       // its entry is gone
		{PhoneNumber: "+15125550106", TenantID: &one, DestinationID: &dest, ByTenant: true, Status: "assigned"}, // the same, of its own
		{PhoneNumber: "+15125550107", TenantID: &gone, Status: NumberStatusAssigned},                            // the tenant is gone
		{PhoneNumber: "+15125550108", Status: NumberStatusReserved},                                             // spare
	}
	db.Create(&rows)

	type state struct {
		tenant uint
		own    bool
		status string
	}
	want := map[string]state{
		"+15125550101": {1, false, "assigned"}, "+15125550102": {2, false, "assigned"}, "+15125550103": {1, true, "assigned"},
		"+15125550104": {1, false, "assigned"}, "+15125550105": {0, false, "available"}, "+15125550107": {0, false, "available"},
		"+15125550108": {0, false, "reserved"},
	}
	for run := 1; run <= 2; run++ {
		if err := SyncNumbers(db); err != nil {
			t.Fatal(err)
		}
		var got []SystemNumber
		db.Preload("Destination").Find(&got)
		if len(got) != len(want) {
			t.Errorf("run %d: %d rows, want %d", run, len(got), len(want))
		}
		for _, n := range got {
			s := state{own: n.ByTenant, status: string(n.Status)}
			if n.TenantID != nil {
				s.tenant = *n.TenantID
				if n.Destination == nil || n.Destination.TenantID != s.tenant {
					t.Errorf("run %d: %s has no entry of its tenant", run, n.PhoneNumber)
				}
			}
			if s != want[n.PhoneNumber] {
				t.Errorf("run %d: %s is %+v, want %+v", run, n.PhoneNumber, s, want[n.PhoneNumber])
			}
		}
		dups, err := DuplicateNumbers(db, got)
		if err != nil || len(dups) != 1 {
			t.Errorf("duplicates: %v %v", dups, err)
		}
		var entries int64
		if db.Model(&Destination{}).Count(&entries); entries != 5 {
			t.Errorf("run %d: %d entries, want 5", run, entries)
		}
	}
}
