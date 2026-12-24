package models

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{" Room ", "floor 2", "room", "", "ward_3"})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(got); string(b) != `["floor-2","room","ward_3"]` {
		t.Fatalf("got %s", b)
	}
	for _, bad := range [][]string{{"a,b"}, {"-x"}, {"x\"y"}, {"%"}, {string(make([]byte, 40))}} {
		if _, err := NormalizeTags(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	many := []string{}
	for i := 0; i < MaxExtensionTags+1; i++ {
		many = append(many, string(rune('a'+i)))
	}
	if _, err := NormalizeTags(many); err == nil {
		t.Error("too many tags accepted")
	}
}

func TestWhereTagAndClassOfService(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:tagcos?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Extension{}, &ExtensionProfile{}, &ClassOfService{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Extension{TenantID: 1, Extension: "101", Tags: []string{"room"}})
	db.Create(&Extension{TenantID: 1, Extension: "102", Tags: []string{"roomx", "ward_3"}})
	db.Create(&Extension{TenantID: 1, Extension: "103", Tags: []string{"wardx3"}})
	var got []string
	WhereTag(db.Model(&Extension{}), "room").Order("extension").Pluck("extension", &got)
	if len(got) != 1 || got[0] != "101" {
		t.Fatalf("room: %v", got)
	}
	got = nil
	WhereTag(db.Model(&Extension{}), "ward_3").Pluck("extension", &got)
	if len(got) != 1 || got[0] != "102" { // "_" isn't a wildcard
		t.Fatalf("ward_3: %v", got)
	}

	cos := ClassOfService{TenantID: 1, Key: " Local ", Name: "Local calls", TollAllow: "local, domestic"}
	if err := cos.Validate(); err != nil || cos.Key != "local" || cos.TollAllow != "local,domestic" {
		t.Fatalf("validate: %v %+v", err, cos)
	}
	db.Create(&cos)
	for _, bad := range []ClassOfService{{Key: "x y", Name: "n"}, {Key: "k", Name: ""}, {Key: "k", Name: "n", TollAllow: "a;b"}} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}

	// The class decides over the extension's own toll_allow and its profile.
	p := ExtensionProfile{TenantID: 1, Name: "All", Permissions: ExtensionPermissions{Outbound: true, International: true, Portal: true}}
	db.Create(&p)
	e := Extension{TenantID: 1, TollAllow: "", ProfileID: &p.ID, ClassOfServiceID: &cos.ID}
	if got := EffectivePermissionsOf(db, &e); got.TollAllow != "local,domestic" || !got.Portal {
		t.Fatalf("with class: %+v", got)
	}
	other := ClassOfService{TenantID: 2, Key: "all", Name: "All", TollAllow: ""}
	db.Create(&other)
	e.ClassOfServiceID = &other.ID // another tenant's: fails closed
	if got := EffectivePermissionsOf(db, &e); got.TollAllow != TollNone {
		t.Fatalf("other tenant's class: %+v", got)
	}
	if c, err := ClassOfServiceByKey(db, 1, "LOCAL"); err != nil || c.ID != cos.ID {
		t.Fatalf("by key: %v", err)
	}
}

func TestPinFromOwnSetting(t *testing.T) {
	db := settingsDB(t, "pinown")
	if err := db.AutoMigrate(&FeatureCode{}); err != nil {
		t.Fatal(err)
	}
	a, b := Tenant{Name: "A", Domain: "a.test"}, Tenant{Name: "B", Domain: "b.test"}
	db.Create(&a)
	db.Create(&b)
	db.Create(&FeatureCode{TenantID: &a.ID, Code: "*97", Params: FeatureParams{"pin": "skip_own"}})
	db.Create(&FeatureCode{TenantID: &b.ID, Code: "*97", Params: FeatureParams{"pin": "always"}})
	if err := MigrateInheritedSettings(db); err != nil {
		t.Fatal(err)
	}
	boxA := VoicemailBox{TenantID: a.ID, Extension: "100"}
	boxB := VoicemailBox{TenantID: b.ID, Extension: "100"}
	if !VoicemailSettingsFor(db, &boxA).SkipPINFromOwn || VoicemailSettingsFor(db, &boxB).SkipPINFromOwn {
		t.Fatal("migration: tenant A keeps its skip, B asks")
	}
	req := PinFromOwnRequired
	boxA.PinFromOwnEndpoint = &req
	if VoicemailSettingsFor(db, &boxA).SkipPINFromOwn {
		t.Fatal("the mailbox's own value wins")
	}
	skip := PinFromOwnSkip
	boxB.PinFromOwnEndpoint = &skip
	if !VoicemailSettingsFor(db, &boxB).SkipPINFromOwn {
		t.Fatal("mailbox skip")
	}
	// Runs once: a later change isn't undone.
	db.Where("scope = ? AND key = ?", SettingScopeTenant, SetVMPinFromOwn).Delete(&SettingValue{})
	MigrateInheritedSettings(db)
	if VoicemailSettingsFor(db, &VoicemailBox{TenantID: a.ID}).SkipPINFromOwn {
		t.Fatal("migration ran twice")
	}
}
