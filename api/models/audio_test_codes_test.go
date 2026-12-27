package models

import "testing"

func TestAudioTestCodesAddedOnce(t *testing.T) {
	db := seedTestDB(t)
	if err := db.AutoMigrate(&Tenant{}, &FeatureCode{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	a := Tenant{Name: "A", Domain: "a.test"}
	db.Create(&a)
	// *44 is already this tenant's own code.
	db.Create(&FeatureCode{TenantID: &a.ID, Code: "*44", Name: "Ours", Function: FnDNDSet, Params: FeatureParams{"mode": "toggle"}})
	run := func() {
		t.Helper()
		if err := MigrateAudioTestFeatureCodes(db); err != nil {
			t.Fatal(err)
		}
	}
	run()
	get := func(code string) (fc FeatureCode, ok bool) {
		return fc, db.Where("tenant_id = ? AND code = ?", a.ID, code).First(&fc).Error == nil
	}
	if fc, _ := get("*43"); fc.Function != FnAudioTest || fc.Params["test"] != "echo" || !fc.Enabled {
		t.Errorf("*43: %+v", fc)
	}
	if fc, _ := get("*44"); fc.Name != "Ours" {
		t.Errorf("*44 was the tenant's own: %+v", fc)
	}
	if fc, _ := get("*45"); fc.Params["test"] != "tone" {
		t.Errorf("*45: %+v", fc)
	}
	// A code somebody deletes stays deleted.
	db.Where("tenant_id = ? AND code = ?", a.ID, "*43").Delete(&FeatureCode{})
	run()
	if _, ok := get("*43"); ok {
		t.Error("a deleted code came back")
	}
}
