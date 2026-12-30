package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPeopleConditions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:people?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}, &Contact{}, &PersonalContact{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "A", Domain: "a.test", Settings: `{"country":"GB"}`})
	db.Create(&Tenant{Name: "B", Domain: "b.test", Settings: `{"country":"US"}`})
	for _, e := range []Extension{{TenantID: 1, Extension: "1001", EffectiveCallerIDName: "Ann", Enabled: true}, {TenantID: 1, Extension: "1002", Enabled: true},
		{TenantID: 1, Extension: "1003", Enabled: true, DoNotDisturb: true}, {TenantID: 1, Extension: "1005", Enabled: true, UserStatus: "away"}, {TenantID: 1, Extension: "1006", Enabled: true, UserStatus: "busy"}, {TenantID: 2, Extension: "1009", Enabled: true}} {
		if err := db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Create(&Contact{TenantID: 1, FirstName: "Typed", Phone: "(020) 7946-0012 ext. 5"})
	db.Create(&Contact{TenantID: 1, FirstName: "Mobile", MobilePhone: "+33 1 42 68 53 00"})
	db.Create(&Contact{TenantID: 1, FirstName: "Inside", PhoneAlt: "1002"})
	db.Create(&Contact{TenantID: 1, FirstName: "Gone", Phone: "+447700900111", Status: "archived"})
	db.Create(&Contact{TenantID: 2, FirstName: "US", Phone: "(512) 555-0142"})
	db.Create(&PersonalContact{TenantID: 1, ExtensionID: 1, Name: "Mum", Phone: "07700 900 123"})
	db.Create(&PersonalContact{TenantID: 1, ExtensionID: 2, Name: "Theirs", Phone: "07700 900 456"})

	var ext Extension
	db.First(&ext, 1)
	is := func(tenant uint, typ, op, val string, call RuleCall) bool {
		r := HandlingRow{Conditions: CallHandlingConditions{{Type: typ, Op: op, Value: val}}, db: db, tenantID: tenant, ext: &ext}
		return r.Applies(call, nil)
	}
	for _, c := range []struct {
		tenant        uint
		whose, caller string
		want          bool
	}{
		{1, "any", "+442079460012", true}, {1, "shared", "02079460012", true}, {1, "own", "+442079460012", false},
		{1, "any", "+12079460012", false}, // the same end, another country
		{1, "any", "+33142685300", true}, {1, "any", "0033142685300", true}, {1, "any", "1002", true}, {1, "any", "1003", false},
		{1, "any", "+447700900111", false}, {1, "own", "+447700900123", true}, {1, "shared", "+447700900123", false},
		{1, "any", "+447700900456", false}, {1, "any", "anonymous", false}, {1, "any", "", false}, {1, "any", "2", false},
		{2, "shared", "+15125550142", true}, {2, "shared", "5125550142", true}, {2, "shared", "15125550142", true}, {1, "any", "+15125550142", false},
	} {
		if got := is(c.tenant, "contact", "in", c.whose, RuleCall{CallerNumber: c.caller}); got != c.want {
			t.Errorf("%s in %s: %v", c.caller, c.whose, got)
		}
		if got := is(c.tenant, "contact", "not_in", c.whose, RuleCall{CallerNumber: c.caller}); got == c.want {
			t.Errorf("%s not in %s: %v", c.caller, c.whose, got)
		}
	}

	line := func(in, on, ok bool) LineState { return func(*Extension) (bool, bool, bool) { return in, on, ok } }
	for _, c := range []struct {
		who  string
		line LineState
		want string // the operators that match
	}{
		{"own", line(true, false, true), "free"}, {"1002", line(true, true, true), "not_free on_call"}, {"1002", line(false, false, true), "not_free offline"},
		{"1003", line(true, false, true), "not_free dnd"}, {"1003", nil, "not_free dnd"}, {"1005", line(true, false, true), "not_free away"}, {"1005", line(true, true, true), "not_free on_call away"}, {"1005", nil, "not_free away"}, {"1006", line(true, false, true), "not_free busy"},
		{"1002", line(false, false, false), ""}, {"1002", nil, ""}, {"1009", line(true, false, true), ""}, {"", line(true, false, true), ""},
	} {
		got := ""
		for _, op := range []string{"free", "not_free", "on_call", "offline", "dnd", "away", "busy"} {
			if is(1, "availability", op, c.who, RuleCall{Line: c.line}) {
				if got != "" {
					got += " "
				}
				got += op
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.who, got, c.want)
		}
	}
	for want, c := range map[string]CallHandlingCondition{
		"the caller is in the contacts":                    {Type: "contact", Op: "in", Value: "any"},
		"the caller isn't in the extension's own contacts": {Type: "contact", Op: "not_in", Value: "own"},
		"1002 isn't free":                                  {Type: "availability", Op: "not_free", Value: "1002"},
		"the extension itself is on a call":                {Type: "availability", Op: "on_call", Value: "own"},
		"an extension that's gone has do not disturb on":   {Type: "availability", Op: "dnd", Value: "1099"},
	} {
		if got := c.Describe(db, 1); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
