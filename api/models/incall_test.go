package models

import (
	"strings"
	"testing"
)

func TestInCallCodeMustFitTheKeypad(t *testing.T) {
	for code, ok := range map[string]bool{"*1": true, "#7": true, "**2": true, "*12345678": false, "12": false, "*": false, "*1a": false} {
		fc := FeatureCode{Code: code, Name: "x", Function: FnTransferBlind}
		if err := fc.Validate(); (err == nil) != ok {
			t.Errorf("%s: %v", code, err)
		}
	}
	fc := FeatureCode{Code: "*1", CodeRegex: `^\*1(\d+)$`, Name: "x", Function: FnTransferAttended}
	if fc.Validate() == nil {
		t.Error("a pattern was accepted: the number is asked for after the code")
	}
}

func TestInCallVars(t *testing.T) {
	db := modulesDB(t, "incall")
	if err := db.AutoMigrate(&ExtensionProfile{}, &Extension{}, &Tenant{}); err != nil {
		t.Fatal(err)
	}
	one, two := uint(1), uint(2)
	codes := []FeatureCode{
		{TenantID: &one, Code: "*1", Name: "blind", Function: FnTransferBlind, Enabled: true, Order: 1},
		{TenantID: &one, Code: "*92", Name: "ask first", Function: FnTransferAttended, Enabled: true, Order: 2},
		{TenantID: &one, Code: "*78", Name: "dnd", Function: FnDNDSet, Params: FeatureParams{"mode": "toggle"}, Enabled: true},
		{TenantID: &two, Code: "*3", Name: "someone else's", Function: FnTransferBlind, Enabled: true},
	}
	for i := range codes {
		if err := db.Create(&codes[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	bound := func(ext *Extension) string {
		var out []string
		for _, v := range InCallVars(db, ext, "pbx.test") {
			if strings.HasPrefix(v[0], "execute_on_pre_bridge_code_") {
				out = append(out, v[1])
			}
		}
		return strings.Join(out, "|")
	}
	const blind = "bind_digit_action callsign,*1,exec:execute_extension,*1 XML pbx.test"
	const ask = "bind_digit_action callsign,*92,exec:execute_extension,*92 XML pbx.test"

	ext := &Extension{TenantID: 1, Extension: "1001", Enabled: true}
	if got := bound(ext); got != blind+"|"+ask {
		t.Errorf("tenant's codes: %s", got)
	}
	vars := InCallVars(db, ext, "pbx.test")
	if last := vars[len(vars)-1]; last != [2]string{InCallExtVar, "1001@pbx.test"} {
		t.Errorf("who the leg is: %v", last)
	}

	// Turned off for a profile, then for the tenant.
	p := ExtensionProfile{TenantID: 1, Name: "Lobby", Permissions: ExtensionPermissions{DisabledFeatureCodes: []uint{codes[0].ID}}}
	db.Create(&p)
	lobby := &Extension{TenantID: 1, Extension: "1002", Enabled: true, ProfileID: &p.ID}
	if got := bound(lobby); got != ask {
		t.Errorf("profile without *1: %s", got)
	}
	codes[1].Enabled = false
	if err := db.Save(&codes[1]).Error; err != nil {
		t.Fatal(err)
	}
	if got := bound(ext); got != blind {
		t.Errorf("*92 off: %s", got)
	}
	if got := InCallVars(db, lobby, "pbx.test"); got != nil {
		t.Errorf("no codes left: %v", got)
	}
}

func TestDialStringCarriesVars(t *testing.T) {
	if got, want := ExtensionDialString("1001", "pbx.test", nil), "{presence_id=1001@pbx.test}${sofia_contact(1001@pbx.test)}"; got != want {
		t.Errorf("without: %s", got)
	}
	// The values have commas of their own.
	got := ExtensionDialString("1001", "pbx.test", nil, [2]string{"a", "b,c"})
	if want := "{^^;presence_id=1001@pbx.test;a=b,c}${sofia_contact(1001@pbx.test)}"; got != want {
		t.Errorf("with: %s", got)
	}
}

func TestInCallRecordCodeFollowsItsModule(t *testing.T) {
	db := modulesDB(t, "incallrec")
	if err := db.AutoMigrate(&ExtensionProfile{}, &Extension{}, &Tenant{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{ID: 1, Name: "T", Domain: "pbx.test"})
	one, two := uint(1), uint(2)
	db.Create(&FeatureCode{TenantID: &one, Code: "*82", Name: "on", Action: FCActionRecord, Function: FnRecordingSet, Params: FeatureParams{"mode": "enable"}, Enabled: true})
	db.Create(&FeatureCode{TenantID: &two, Code: "*3", Name: "theirs", Function: FnDNDSet, Params: FeatureParams{"mode": "toggle"}, Enabled: true})
	db.Create(&FeatureCode{TenantID: &two, Code: "*82", Name: "on", Action: FCActionRecord, Function: FnRecordingSet, Params: FeatureParams{"mode": "enable"}, Enabled: true})
	for i := 0; i < 2; i++ {
		if err := MigrateRecordCallFeatureCode(db); err != nil {
			t.Fatal(err)
		}
	}
	var n int64
	if db.Model(&FeatureCode{}).Where("code = ?", "*3").Count(&n); n != 2 {
		t.Fatalf("%d *3 codes, want one each", n)
	}
	ext := &Extension{TenantID: 1, Extension: "1001", Enabled: true}
	vars := InCallVars(db, ext, "pbx.test")
	if len(vars) == 0 || !strings.Contains(vars[0][1], "callsign,*3,exec:execute_extension,*3 XML pbx.test") {
		t.Errorf("not bound: %v", vars)
	}
	if got := InCallVars(db, &Extension{TenantID: 2, Extension: "1001", Enabled: true}, "x.test"); got != nil {
		t.Errorf("the tenant's own *3 was taken: %v", got)
	}
	off := false
	if err := SetTenantModule(db, 1, ModuleRecording, &off); err != nil {
		t.Fatal(err)
	}
	if got := InCallVars(db, ext, "pbx.test"); got != nil {
		t.Errorf("recording off: %v", got)
	}
}
