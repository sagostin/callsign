package models

import (
	"regexp"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTollAllowFor(t *testing.T) {
	for _, c := range []struct {
		out, intl bool
		want      string
	}{{false, false, "none"}, {false, true, "none"}, {true, false, TollNoInternational}, {true, true, ""}} {
		if got := TollAllowFor(c.out, c.intl); got != c.want {
			t.Errorf("TollAllowFor(%v,%v)=%q want %q", c.out, c.intl, got, c.want)
		}
	}
}

func TestTollAllowed(t *testing.T) {
	for _, c := range []struct {
		caller, route string
		emergency     bool
		want          bool
	}{
		{"", "international", false, true},
		{"none", "local", false, false},
		{"none", "", false, false},
		{"none", "emergency", false, true},
		{"none", "local", true, true},
		// International is decided by the number (NumberBarred), not the
		// route; premium and other classes are the route's.
		{TollNoInternational, "international", false, true},
		{TollNoInternational, "premium", false, false},
		{"", "premium", false, true},
		{TollNoInternational, "domestic", false, true},
		{TollNoInternational, "", false, true},
		{"local, all", "international", false, true},
	} {
		if got := TollAllowed(c.caller, c.route, c.emergency); got != c.want {
			t.Errorf("TollAllowed(%q,%q,%v)=%v want %v", c.caller, c.route, c.emergency, got, c.want)
		}
	}
}

// The dialplan's per-route regex must agree with TollAllowed. FreeSWITCH
// uses PCRE; these patterns avoid lookahead except the "none" one.
func TestTollAllowConditionMatchesTollAllowed(t *testing.T) {
	for _, route := range []string{"local", "domestic", "international", "premium"} {
		cond := TollAllowCondition(route, false)
		if cond == `^(?!none$)` { // lookahead: Go can't run it; FreeSWITCH can
			if route == "premium" || !TollAllowed(TollNoInternational, route, false) || TollAllowed(TollNone, route, false) {
				t.Errorf("route %s: classless condition disagrees with TollAllowed", route)
			}
			continue
		}
		re := regexp.MustCompile(cond)
		for _, caller := range []string{"", "local", "local,domestic", TollNoInternational, "local,international", "all"} {
			if re.MatchString(caller) != TollAllowed(caller, route, false) {
				t.Errorf("route %s caller %q: regex %v, TollAllowed %v", route, caller, re.MatchString(caller), TollAllowed(caller, route, false))
			}
		}
	}
	if TollAllowCondition("international", true) != "" || TollAllowCondition("emergency", false) != "" {
		t.Error("emergency routes need no condition")
	}
}

func TestNumberBarred(t *testing.T) {
	us, gb := CountryByCode("US"), CountryByCode("GB")
	for _, c := range []struct {
		toll, dest string
		want       bool
	}{
		{"", "+442071234567", false},
		{"none", "911", false},
		{"none", "1002", false},
		{"none", "5551234", true},
		{"none", "+15551234567", true},
		{TollNoInternational, "15551234567", false},
		{TollNoInternational, "+15551234567", false},
		{TollNoInternational, "011442071234567", true},
		{TollNoInternational, "+442071234567", true},
		{"local,international", "+442071234567", false},
	} {
		if got := NumberBarred(c.toll, c.dest, us); got != c.want {
			t.Errorf("US NumberBarred(%q,%q)=%v want %v", c.toll, c.dest, got, c.want)
		}
	}
	// The same numbers from a UK tenant.
	if NumberBarred(TollNoInternational, "+442071234567", gb) {
		t.Error("UK tenant: +44 is national")
	}
	if !NumberBarred(TollNoInternational, "+14155550100", gb) || !NumberBarred(TollNoInternational, "0014155550100", gb) {
		t.Error("UK tenant: +1 and 00… are international")
	}
}

func TestOutboundRouteClass(t *testing.T) {
	for _, c := range []struct {
		r    DefaultOutboundRoute
		want string
	}{
		{DefaultOutboundRoute{DigitPrefix: "011", DigitMin: 10, DigitMax: 20}, TollInternational},
		{DefaultOutboundRoute{DigitPrefix: "911", DigitMin: 3, DigitMax: 3}, TollEmergency},
		{DefaultOutboundRoute{DigitPrefix: "1", DigitMin: 11, DigitMax: 11}, "domestic"},
		{DefaultOutboundRoute{DigitMin: 7, DigitMax: 11}, "local"},
	} {
		if got := OutboundRouteClass(&c.r); got != c.want {
			t.Errorf("%+v: %q want %q", c.r, got, c.want)
		}
	}
}

func TestEffectivePermissionsOf(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ExtensionProfile{}, &Extension{}, &ClassOfService{}); err != nil {
		t.Fatal(err)
	}
	p := ExtensionProfile{TenantID: 1, Name: "Lobby", Permissions: ExtensionPermissions{OldOutbound: boolp(true), Recording: boolp(true)}}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}

	own := Extension{TollAllow: "none", PortalDisabled: true}
	if e := EffectivePermissionsOf(db, &own); e.TollAllow != "none" || e.Portal || e.Source != "extension" {
		t.Fatalf("own settings: %+v", e)
	}
	withProfile := Extension{ProfileID: &p.ID, TollAllow: ""}
	e := EffectivePermissionsOf(db, &withProfile)
	if e.TollAllow != TollNoInternational || e.Portal || !e.RecordInbound || e.Source != "profile" {
		t.Fatalf("profile: %+v", e)
	}
	if r := WithEffectiveRecording(db, &withProfile); !r.RecordsReceived() || !r.RecordsMade() || withProfile.RecordInbound != nil {
		t.Fatalf("recording override should copy: %+v", r)
	}

	// Monitoring is off unless given; the profile decides over the extension.
	if e.Monitor {
		t.Fatal("a profile without Monitor allowed monitoring")
	}
	if !EffectivePermissionsOf(db, &Extension{MonitorCalls: true}).Monitor {
		t.Fatal("the extension's own Monitor calls was ignored")
	}
	sup := ExtensionProfile{TenantID: 1, Name: "Supervisor", Permissions: ExtensionPermissions{Monitor: true}}
	db.Create(&sup)
	if !EffectivePermissionsOf(db, &Extension{ProfileID: &sup.ID}).Monitor {
		t.Fatal("the profile's Monitor was ignored")
	}
}
