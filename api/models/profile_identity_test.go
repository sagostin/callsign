package models

import (
	"fmt"
	"math/rand"
	"testing"

	"gorm.io/gorm"
)

func identityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := profileCallsDB(t)
	if err := db.AutoMigrate(&Location{}, &SystemNumber{}, &Site{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// What an extension shows and where it is, over every mix of what it, its
// profile and the tenant set. Deleting the profile changes none of it.
func TestProfileCallerIDAndLocation(t *testing.T) {
	db := identityDB(t)
	r := rand.New(rand.NewSource(5))
	maybe := func(s string) string { return []string{"", s}[r.Intn(2)] }
	for i := range 400 {
		def, fallback := maybe("+15550000001"), maybe("+15550000002")
		tenant := Tenant{Name: "T", Domain: fmt.Sprint(i, ".test"), Settings: `{"fallback_caller_id":"` + fallback + `"}`}
		db.Create(&tenant)
		base := Location{TenantID: tenant.ID, Name: "Base", IsDefault: true, CallerID: def}
		shop := Location{TenantID: tenant.ID, Name: "Shop", CallerID: maybe("+15550000003")}
		home := Location{TenantID: tenant.ID, Name: "Home", CallerID: maybe("+15550000004")}
		for _, l := range []*Location{&base, &shop, &home} {
			db.Create(l)
		}
		p := ExtensionProfile{TenantID: tenant.ID, Name: "P", OutboundCallerIDName: maybe("Sales"), OutboundCallerIDNumber: maybe("+15550000005"),
			EmergencyCallerIDNumber: maybe("+15550000006"), AccountCode: maybe("P1")}
		if r.Intn(2) == 0 {
			p.LocationID = &shop.ID
		}
		db.Create(&p)
		e := Extension{TenantID: tenant.ID, Extension: "1001", ProfileID: &p.ID, OutboundCallerIDName: maybe("Ada"), OutboundCallerIDNumber: maybe("+15550000007"),
			EmergencyCallerIDNumber: maybe("+15550000008"), AccountCode: maybe("E1")}
		if r.Intn(2) == 0 {
			e.LocationID = &home.ID
		}
		db.Create(&e)

		first := func(list ...string) string {
			for _, s := range list {
				if s != "" {
					return s
				}
			}
			return ""
		}
		number := first(e.OutboundCallerIDNumber, p.OutboundCallerIDNumber, fallback)
		name := first(e.OutboundCallerIDName, p.OutboundCallerIDName)
		if name == "" && number != "" {
			name = "T"
		}
		// The place decides the emergency number, so a profile's counts only
		// for an extension that doesn't say where it is.
		place, sos := &base, first(e.EmergencyCallerIDNumber)
		switch {
		case e.LocationID != nil:
			place, sos = &home, first(sos, home.CallerID)
		case p.LocationID != nil:
			place, sos = &shop, first(sos, p.EmergencyCallerIDNumber, shop.CallerID)
		default:
			sos = first(sos, p.EmergencyCallerIDNumber)
		}
		want := fmt.Sprint(CallerID{name, number}, CallerID{name, first(sos, def, number)}, place.Name, first(e.AccountCode, p.AccountCode))
		now := func() string {
			var x Extension
			db.First(&x, e.ID)
			at := EffectivePermissionsOf(db, &x).Location
			loc := ExtensionLocation(db, tenant.ID, &x)
			if at != 0 && at != loc.ID {
				t.Errorf("mix %d: calls are routed from %d, people are told %d", i, at, loc.ID)
			}
			return fmt.Sprint(OutboundCallerIDOf(db, &x), EmergencyCallerIDOf(db, &x), loc.Name, WithProfile(db, &x).AccountCode)
		}
		if got := now(); got != want {
			t.Fatalf("mix %d: %s, want %s\nextension %+v\nprofile %+v", i, got, want, e, p)
		}
		if err := KeepProfileSettings(db, &p); err != nil {
			t.Fatal(err)
		}
		if got := now(); got != want {
			t.Fatalf("mix %d, profile deleted: %s, want %s", i, got, want)
		}
	}
	// Another tenant's profile counts for nothing.
	p := ExtensionProfile{TenantID: 1, Name: "P", OutboundCallerIDNumber: "+15550000009"}
	db.Create(&p)
	if e := (&Extension{TenantID: 2, ProfileID: &p.ID}); WithProfile(db, e).OutboundCallerIDNumber != "" {
		t.Error("another tenant's profile was used")
	}
}
