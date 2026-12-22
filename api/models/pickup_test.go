package models

import (
	"reflect"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPickupTargets(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Extension{}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []Extension{
		{TenantID: 1, Extension: "1001", CallGroup: "Sales", Enabled: true},
		{TenantID: 1, Extension: "1002", CallGroup: "sales, support", Enabled: true},
		{TenantID: 1, Extension: "1003", CallGroup: "support", Enabled: true},
		{TenantID: 1, Extension: "1004", CallGroup: "", PickupGroup: "support", Enabled: true},
		{TenantID: 1, Extension: "1005", CallGroup: "sales", Enabled: false},
		{TenantID: 1, Extension: "1006"},
		{TenantID: 2, Extension: "1007", CallGroup: "sales", Enabled: true},
	} {
		e := e
		if err := db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}
	// false is the zero value, so Create stored the column default (true).
	db.Model(&Extension{}).Where("extension = ?", "1005").Update("enabled", false)
	cases := map[string][]string{
		"1001": {"1002"},         // own group; disabled and other tenant left out
		"1002": {"1001", "1003"}, // both its groups
		"1004": {"1002", "1003"}, // pickup group without being in one
		"1006": nil,              // no groups
		"9999": nil,              // no such extension
	}
	for ext, want := range cases {
		if got := PickupTargets(db, 1, ext); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", ext, got, want)
		}
	}
	if g := SplitGroups(" Sales,,support , sales "); !reflect.DeepEqual(g, []string{"sales", "support"}) {
		t.Errorf("SplitGroups: %v", g)
	}
	if v, err := NormalizeGroups("Sales,support "); err != nil || v != "sales, support" {
		t.Errorf("NormalizeGroups: %q %v", v, err)
	}
	if _, err := NormalizeGroups("sales\"/><x"); err == nil {
		t.Error("NormalizeGroups accepted markup")
	}
}
