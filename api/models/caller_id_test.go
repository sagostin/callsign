package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCallerIDResolution(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}, &Location{}, &SystemNumber{}); err != nil {
		t.Fatal(err)
	}
	tenant := Tenant{Name: "A", Domain: "a.test", Settings: `{"fallback_caller_id":" +14155550100 "}`}
	db.Create(&tenant)

	bare := Extension{TenantID: tenant.ID, Extension: "1001"}
	if got := OutboundCallerIDOf(db, &bare); got.Number != "+14155550100" || got.Name != "A" {
		t.Fatalf("tenant fallback: %+v", got)
	}
	if got := EmergencyCallerIDOf(db, &bare); got.Number != "+14155550100" {
		t.Fatalf("emergency falls back to outbound: %+v", got)
	}

	own := Extension{TenantID: tenant.ID, Extension: "1002", OutboundCallerIDName: "Sales", OutboundCallerIDNumber: "+14155550111"}
	if got := OutboundCallerIDOf(db, &own); got != (CallerID{"Sales", "+14155550111"}) {
		t.Fatalf("own caller ID: %+v", got)
	}

	// Default location's E911 number beats the outbound number; the
	// extension's own location beats the default; its own emergency
	// number beats both.
	def := Location{TenantID: tenant.ID, Name: "HQ", CallerID: "+14155550199", IsDefault: true}
	db.Create(&def)
	if got := EmergencyCallerIDOf(db, &own); got.Number != "+14155550199" || got.Name != "Sales" {
		t.Fatalf("default location: %+v", got)
	}
	sn := SystemNumber{PhoneNumber: "+14155550177"}
	db.Create(&sn)
	branch := Location{TenantID: tenant.ID, Name: "Branch", CallerID: "+1999", SystemNumberID: &sn.ID}
	db.Create(&branch)
	own.LocationID = &branch.ID
	if got := EmergencyCallerIDOf(db, &own); got.Number != "+14155550177" {
		t.Fatalf("own location's system number: %+v", got)
	}
	own.EmergencyCallerIDNumber = "+14155550123"
	if got := EmergencyCallerIDOf(db, &own); got.Number != "+14155550123" {
		t.Fatalf("own emergency number: %+v", got)
	}

	for s, want := range map[string]bool{"": true, "+14155550100": true, "4155550100": true, "+1 415": false, "abc": false, "+": false} {
		if ValidCallerIDNumber(s) != want {
			t.Errorf("ValidCallerIDNumber(%q) want %v", s, want)
		}
	}
}
