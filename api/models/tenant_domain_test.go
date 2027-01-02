package models

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Tenants renamed when only their own row changed are put right once, even
// when another tenant has the old domain now.
func TestRepairTenantDomains(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}, &Dialplan{}, &ParkSlot{}, &QueueAgent{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	one, two := uint(1), uint(2)
	for _, v := range []interface{}{
		// Renamed twice: first.test, then second.test, now third.test.
		&Tenant{ID: one, Name: "A", Domain: "third.test"},
		&Tenant{ID: two, Name: "B", Domain: "first.test"},
		&ParkSlot{TenantID: one, Domain: "first.test", SlotNumber: 1},
		&Extension{TenantID: one, Extension: "101", Domain: "second.test", UserContext: "second.test"},
		&Extension{TenantID: one, Extension: "102", Domain: "third.test", UserContext: "lobby"},
		&Dialplan{TenantID: &one, DialplanName: "Local Extension", DialplanContext: "first.test", DialplanXML: oldLocalExtensionXML("first.test")},
		&Dialplan{TenantID: &one, DialplanName: "From outside", DialplanContext: "public"},
		&QueueAgent{TenantID: one, QueueID: 1, AgentName: "101@first.test", Contact: "user/101@first.test"},
		&Extension{TenantID: two, Extension: "101", Domain: "first.test", UserContext: "first.test"},
		&Dialplan{TenantID: &two, DialplanName: "Local Extension", DialplanContext: "first.test", DialplanXML: localExtensionXML("first.test")},
		&QueueAgent{TenantID: two, QueueID: 2, AgentName: "101@first.test", Contact: "user/101@first.test"},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := RepairTenantDomains(db); err != nil {
			t.Fatal(err)
		}
	}

	for _, want := range []struct {
		tenant uint
		domain string
		user   string // the context of 102, if it has one
	}{{one, "third.test", "lobby"}, {two, "first.test", ""}} {
		var exts []Extension
		db.Where("tenant_id = ?", want.tenant).Order("extension").Find(&exts)
		if exts[0].Domain != want.domain || exts[0].UserContext != want.domain {
			t.Errorf("tenant %d: extension has %q, %q", want.tenant, exts[0].Domain, exts[0].UserContext)
		}
		if want.user != "" && exts[1].UserContext != want.user {
			t.Errorf("tenant %d: its own context became %q", want.tenant, exts[1].UserContext)
		}
		var plans []Dialplan
		db.Where("tenant_id = ?", want.tenant).Order("id").Find(&plans)
		if plans[0].DialplanContext != want.domain || plans[0].DialplanXML != localExtensionXML(want.domain) {
			t.Errorf("tenant %d: dial plan in %q:\n%s", want.tenant, plans[0].DialplanContext, plans[0].DialplanXML)
		}
		if len(plans) > 1 && plans[1].DialplanContext != "public" {
			t.Errorf("tenant %d: inbound plan moved to %q", want.tenant, plans[1].DialplanContext)
		}
		var a QueueAgent
		db.Where("tenant_id = ?", want.tenant).First(&a)
		if a.AgentName != "101@"+want.domain || a.Contact != "user/101@"+want.domain {
			t.Errorf("tenant %d: agent %q, %q", want.tenant, a.AgentName, a.Contact)
		}
	}
	var slot ParkSlot
	db.Where("tenant_id = ?", one).First(&slot)
	if slot.Domain != "third.test" {
		t.Errorf("parking slot has %q", slot.Domain)
	}
}
