package models

import (
	"sort"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Profiles seeded with only localnet.auto get wan.auto too, once; any other
// candidate ACL is left as it is.
func TestMigrateCandidateACL(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&SIPProfileSetting{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	seeded, custom, off, none := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, s := range []SIPProfileSetting{
		{SIPProfileUUID: seeded, SettingName: "apply-candidate-acl", SettingValue: "localnet.auto", Enabled: true},
		{SIPProfileUUID: custom, SettingName: "apply-candidate-acl", SettingValue: "my-office", Enabled: true},
		{SIPProfileUUID: off, SettingName: "apply-candidate-acl", SettingValue: "localnet.auto", Enabled: false},
		{SIPProfileUUID: none, SettingName: "ws-binding", SettingValue: ":5066", Enabled: true},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	acls := func(id uuid.UUID) []string {
		var rows []SIPProfileSetting
		db.Where(&SIPProfileSetting{SIPProfileUUID: id, SettingName: "apply-candidate-acl"}).Find(&rows)
		var out []string
		for _, r := range rows {
			out = append(out, r.SettingValue)
		}
		sort.Strings(out)
		return out
	}
	if err := MigrateCandidateACL(db); err != nil {
		t.Fatal(err)
	}
	if got := acls(seeded); len(got) != 2 || got[0] != "localnet.auto" || got[1] != "wan.auto" {
		t.Fatalf("seeded profile: %v", got)
	}
	if got := acls(custom); len(got) != 1 || got[0] != "my-office" {
		t.Fatalf("custom profile: %v", got)
	}
	if got := acls(off); len(got) != 1 {
		t.Fatalf("turned-off ACL: %v", got)
	}
	if got := acls(none); len(got) != 0 {
		t.Fatalf("profile without one: %v", got)
	}

	// Once only: an admin who removes wan.auto keeps it removed.
	db.Where(&SIPProfileSetting{SIPProfileUUID: seeded, SettingValue: "wan.auto"}).Delete(&SIPProfileSetting{})
	if err := MigrateCandidateACL(db); err != nil {
		t.Fatal(err)
	}
	if got := acls(seeded); len(got) != 1 {
		t.Fatalf("after a second run: %v", got)
	}

	// New installs get both.
	var n int
	for _, s := range DefaultInternalProfileSettings() {
		if s.SettingName == "apply-candidate-acl" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("default candidate ACLs: %d", n)
	}
}

// The softphone's way in through the website is turned on where it still had
// the shipped setting; one an admin set stays.
func TestMigrateLocalWebSocket(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&SIPProfileSetting{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	shipped, on, moved := uuid.New(), uuid.New(), uuid.New()
	for _, s := range []SIPProfileSetting{
		{SIPProfileUUID: shipped, SettingName: "ws-binding", SettingValue: ":5066", Enabled: false},
		{SIPProfileUUID: on, SettingName: "ws-binding", SettingValue: ":5066", Enabled: true},
		{SIPProfileUUID: moved, SettingName: "ws-binding", SettingValue: "10.0.0.5:5066", Enabled: false},
	} {
		enabled := s.Enabled
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		db.Model(&SIPProfileSetting{}).Where("sip_profile_uuid = ?", s.SIPProfileUUID).Update("enabled", enabled)
	}
	if err := MigrateLocalWebSocket(db); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]SIPProfileSetting{
		shipped: {SettingValue: "127.0.0.1:5066", Enabled: true},
		on:      {SettingValue: ":5066", Enabled: true},
		moved:   {SettingValue: "10.0.0.5:5066", Enabled: false},
	} {
		var got SIPProfileSetting
		db.Where(&SIPProfileSetting{SIPProfileUUID: id}).First(&got)
		if got.SettingValue != want.SettingValue || got.Enabled != want.Enabled {
			t.Errorf("got %q %v, want %q %v", got.SettingValue, got.Enabled, want.SettingValue, want.Enabled)
		}
	}
}
