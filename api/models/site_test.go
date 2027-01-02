package models

import (
	"fmt"
	"math/rand"
	"testing"
)

func firstOf(list ...string) string {
	for _, s := range list {
		if s != "" {
			return s
		}
	}
	return ""
}

// What someone shows and where they are, over every mix of what they, their
// profile, their site and the tenant set: the site's caller ID comes after
// the profile's, its address before. Deleting the profile changes none of it.
func TestSiteCallerIDAndAddress(t *testing.T) {
	db := identityDB(t)
	r := rand.New(rand.NewSource(7))
	maybe := func(s string) string { return []string{"", s}[r.Intn(2)] }
	for i := range 400 {
		def, fallback := maybe("+15550000001"), maybe("+15550000002")
		tenant := Tenant{Name: "T", Domain: fmt.Sprint(i, ".test"), Settings: `{"fallback_caller_id":"` + fallback + `"}`}
		db.Create(&tenant)
		base := Location{TenantID: tenant.ID, Name: "Base", IsDefault: true, CallerID: def}
		shop := Location{TenantID: tenant.ID, Name: "Shop", CallerID: maybe("+15550000003")}
		home := Location{TenantID: tenant.ID, Name: "Home", CallerID: maybe("+15550000004")}
		denver := Location{TenantID: tenant.ID, Name: "Denver", CallerID: maybe("+15550000010")}
		for _, l := range []*Location{&base, &shop, &home, &denver} {
			db.Create(l)
		}
		s := Site{TenantID: tenant.ID, Name: "Denver office", CallerIDName: maybe("Denver"), CallerIDNumber: maybe("+15550000011")}
		if r.Intn(2) == 0 {
			s.LocationID = &denver.ID
		}
		db.Create(&s)
		p := ExtensionProfile{TenantID: tenant.ID, Name: "P", OutboundCallerIDName: maybe("Sales"), OutboundCallerIDNumber: maybe("+15550000005"),
			EmergencyCallerIDNumber: maybe("+15550000006")}
		if r.Intn(2) == 0 {
			p.LocationID = &shop.ID
		}
		db.Create(&p)
		e := Extension{TenantID: tenant.ID, Extension: "1001", SiteID: &s.ID, ProfileID: &p.ID, OutboundCallerIDName: maybe("Ada"),
			OutboundCallerIDNumber: maybe("+15550000007"), EmergencyCallerIDNumber: maybe("+15550000008")}
		if r.Intn(2) == 0 {
			e.LocationID = &home.ID
		}
		db.Create(&e)

		number := firstOf(e.OutboundCallerIDNumber, p.OutboundCallerIDNumber, s.CallerIDNumber, fallback)
		name := firstOf(e.OutboundCallerIDName, p.OutboundCallerIDName, s.CallerIDName)
		if name == "" && number != "" {
			name = "T"
		}
		place, sos := "Base", e.EmergencyCallerIDNumber
		switch {
		case e.LocationID != nil:
			place, sos = "Home", firstOf(sos, home.CallerID)
		case s.LocationID != nil:
			place, sos = "Denver", firstOf(sos, denver.CallerID)
		case p.LocationID != nil:
			place, sos = "Shop", firstOf(sos, p.EmergencyCallerIDNumber, shop.CallerID)
		default:
			sos = firstOf(sos, p.EmergencyCallerIDNumber)
		}
		want := fmt.Sprint(CallerID{name, number}, CallerID{name, firstOf(sos, def, number)}, place)
		now := func() string {
			var x Extension
			db.First(&x, e.ID)
			at := EffectivePermissionsOf(db, &x).Location
			loc := ExtensionLocation(db, tenant.ID, &x)
			if at != 0 && at != loc.ID {
				t.Errorf("mix %d: calls are routed from %d, people are told %d", i, at, loc.ID)
			}
			return fmt.Sprint(OutboundCallerIDOf(db, &x), EmergencyCallerIDOf(db, &x), loc.Name)
		}
		if got := now(); got != want {
			t.Fatalf("mix %d: %s, want %s\nextension %+v\nprofile %+v\nsite %+v", i, got, want, e, p, s)
		}
		if err := KeepProfileSettings(db, &p); err != nil {
			t.Fatal(err)
		}
		if got := now(); got != want {
			t.Fatalf("mix %d, profile deleted: %s, want %s", i, got, want)
		}
	}
	// Another tenant's site counts for nothing.
	s := Site{TenantID: 1, Name: "S", CallerIDNumber: "+15550000009"}
	db.Create(&s)
	if e := (&Extension{TenantID: 2, SiteID: &s.ID}); WithProfile(db, e).OutboundCallerIDNumber != "" {
		t.Error("another tenant's site was used")
	}
}

// Hold music and language: a site's come before the tenant's and after the
// profile's and the extension's own.
func TestSiteSettings(t *testing.T) {
	db := identityDB(t)
	if err := db.AutoMigrate(&SettingValue{}, &TenantProfile{}); err != nil {
		t.Fatal(err)
	}
	tenant := Tenant{Name: "T", Domain: "t.test"}
	db.Create(&tenant)
	s := Site{TenantID: tenant.ID, Name: "Montréal", Language: "fr/ca/june", HoldMusic: "local_stream://site"}
	p := ExtensionProfile{TenantID: tenant.ID, Name: "P", Settings: map[string]interface{}{"call_handling.hold_music": "local_stream://profile"}}
	db.Create(&s)
	db.Create(&p)
	for _, c := range []struct {
		name, music, source, from string
		ext                       Extension
	}{
		{"site only", "site", SourceSite, "Montréal", Extension{SiteID: &s.ID}},
		{"profile wins", "profile", SourceExtensionProfile, "P", Extension{SiteID: &s.ID, ProfileID: &p.ID}},
		{"own wins", "own", string(SettingScopeExtension), "", Extension{SiteID: &s.ID, ProfileID: &p.ID, HoldMusic: "local_stream://own"}},
	} {
		c.ext.TenantID = tenant.ID
		l := extensionLayers(db, tenant.ID, &c.ext)
		got := map[string]EffectiveSetting{}
		for _, e := range l.All(SettingScopeExtension) {
			got[string(e.Module)+"."+e.Key] = e
		}
		if m := got["call_handling.hold_music"]; m.Value != "local_stream://"+c.music || m.Source != c.source || m.SourceName != c.from {
			t.Errorf("%s: music %v from %s %q", c.name, m.Value, m.Source, m.SourceName)
		}
		if l := got["call_handling.language"]; l.Value != "fr/ca/june" {
			t.Errorf("%s: language %v", c.name, l.Value)
		}
	}
}

func TestSiteTimeZone(t *testing.T) {
	db := identityDB(t)
	tenant := Tenant{Name: "T", Domain: "t.test", Settings: `{"timezone":"America/New_York"}`}
	db.Create(&tenant)
	denver, plain := Site{TenantID: tenant.ID, Name: "Denver", Timezone: "America/Denver"}, Site{TenantID: tenant.ID, Name: "Plain"}
	db.Create(&denver)
	db.Create(&plain)
	home := TenantLocation(db, tenant.ID).String()
	db.Create(&Extension{TenantID: tenant.ID, Extension: "1", SiteID: &denver.ID})
	db.Create(&Extension{TenantID: tenant.ID, Extension: "2", SiteID: &plain.ID})
	db.Create(&Extension{TenantID: tenant.ID, Extension: "3"})
	for n, want := range map[string]string{"1": "America/Denver", "2": home, "3": home, "9": home, "": home} {
		if got := ZoneOfNumber(db, tenant.ID, n).String(); got != want {
			t.Errorf("extension %q: %s, want %s", n, got, want)
		}
	}
	if ZoneOf(db, tenant.ID, nil).String() != home {
		t.Error("nobody isn't in the tenant's zone")
	}
}

func TestSiteClean(t *testing.T) {
	db := identityDB(t)
	db.Create(&Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&Site{TenantID: 1, Name: "Denver"})
	good := Site{TenantID: 1, Name: "  Salt   Lake ", CallerIDNumber: "(415) 555-0100", Timezone: "America/Denver"}
	if err := good.Clean(db); err != nil || good.Name != "Salt Lake" || good.CallerIDNumber != "+14155550100" {
		t.Errorf("%v %+v", err, good)
	}
	for _, bad := range []Site{{}, {Name: "denver"}, {Name: "A", CallerIDNumber: "1;2"}, {Name: "A", Timezone: "Mars/One"},
		{Name: "A", Timezone: "Local"}, {Name: "A", CallerIDName: "a\nb"}} {
		bad.TenantID = 1
		if bad.Clean(db) == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}
