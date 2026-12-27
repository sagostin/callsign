package models

import (
	"encoding/json"
	"testing"
)

func TestForwardingDefaults(t *testing.T) {
	db := settingsDB(t, "setfwd")
	tn := Tenant{Name: "A", Domain: "a.test"}
	db.Create(&tn)
	set := func(scope SettingScope, id uint, key, v string) error {
		return SetSettingValue(db, scope, id, SettingsCallHandling, key, SettingSet{Value: json.RawMessage(v)})
	}
	// What was off before follows the default; what was on stays.
	was, on := Extension{TenantID: tn.ID, Extension: "101", ForwardBusyEnabled: boolp(false), ForwardBusyDestination: "9"},
		Extension{TenantID: tn.ID, Extension: "102", ForwardBusyEnabled: boolp(true), ForwardBusyDestination: "555"}
	db.Create(&was)
	db.Create(&on)
	if err := MigrateInheritedSettings(db); err != nil {
		t.Fatal(err)
	}
	db.First(&was, was.ID)
	db.First(&on, on.ID)
	if got := EffectiveForward(db, &was, RuleOnPhone); got != "" || was.ForwardBusyEnabled != nil {
		t.Fatalf("without a default: %q %v", got, was.ForwardBusyEnabled)
	}

	if err := set(SettingScopeTenant, tn.ID, SetCHForwardBusy, `"(100)"`); err != nil {
		t.Fatal(err)
	}
	off := Extension{TenantID: tn.ID, Extension: "103"}
	off.SetForward(RuleOnPhone, strp(""))
	desk := Extension{TenantID: tn.ID, Extension: "100"}
	aka := Extension{TenantID: tn.ID, Extension: "104", NumberAlias: "100"}
	for name, c := range map[string]struct {
		e    *Extension
		ev   RuleEvent
		want string
	}{
		"inherits":                 {&was, RuleOnPhone, "100"},
		"own number":               {&on, RuleOnPhone, "555"},
		"own off":                  {&off, RuleOnPhone, ""},
		"other events":             {&was, RuleNoAnswer, ""},
		"the default itself":       {&desk, RuleOnPhone, ""},
		"the default by its alias": {&aka, RuleOnPhone, ""},
	} {
		if got := EffectiveForward(db, c.e, c.ev); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	for _, bad := range []string{`"abc"`, `"1000@evil"`, `"100,200"`, `"911"`, `5`, `"1+2"`} {
		if set(SettingScopeTenant, tn.ID, SetCHForwardBusy, bad) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	// Extension numbers differ between tenants, so it starts at the tenant.
	if err := set(SettingScopeSystem, 0, SetCHForwardBusy, `"100"`); err != ErrSettingScope {
		t.Errorf("system scope: %v", err)
	}
	l := tenantLayers(db, tn.ID)
	for _, e := range l.All(SettingScopeSystem) {
		if e.Type == SettingNumber {
			t.Errorf("%s is listed for the system", e.Key)
		}
	}

	// Following the default again.
	on.SetForward(RuleOnPhone, nil)
	if got := EffectiveForward(db, &on, RuleOnPhone); got != "100" {
		t.Errorf("after clearing: %q", got)
	}
}

func strp(s string) *string { return &s }
