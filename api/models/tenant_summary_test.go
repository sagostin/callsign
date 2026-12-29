package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The list of tenants shows what the limits themselves go by.
func TestTenantSummaries(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:tenant_summaries?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&TenantProfile{}, &Tenant{}, &Extension{}, &CallRecording{}); err != nil {
		t.Fatal(err)
	}
	plan := TenantProfile{Name: "Small", MaxExtensions: 10, RecordingStorage: 5}
	none := TenantProfile{Name: "Open", MaxExtensions: -1, RecordingStorage: -1}
	db.Create(&plan)
	db.Create(&none)
	for _, x := range []Tenant{
		{Name: "On the plan", Domain: "a.test", ProfileID: &plan.ID},
		{Name: "Its own", Domain: "b.test", ProfileID: &plan.ID, Settings: `{"max_extensions": 25, "recording_storage_gb": 2}`},
		{Name: "Its own, none", Domain: "c.test", ProfileID: &plan.ID, Settings: `{"max_extensions": -1, "recording_storage_gb": -1}`},
		{Name: "No limits", Domain: "d.test", ProfileID: &none.ID},
		{Name: "No plan", Domain: "e.test"},
	} {
		if err := db.Create(&x).Error; err != nil {
			t.Fatal(err)
		}
	}
	gone := Extension{TenantID: 1, Extension: "103"}
	for _, e := range []*Extension{{TenantID: 1, Extension: "101"}, {TenantID: 1, Extension: "102"}, &gone, {TenantID: 2, Extension: "101"}} {
		if err := db.Create(e).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Delete(&gone)
	for _, r := range []CallRecording{{TenantID: 1, FileSize: 100}, {TenantID: 1, FileSize: 50}, {TenantID: 2, FileSize: 7}} {
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}

	var tenants []Tenant
	db.Preload("Profile").Order("id").Find(&tenants)
	got, err := TenantSummaries(db, tenants)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint]TenantSummary{
		1: {2, 10, RecordingStorage{150, 5 * recordingGB}},
		2: {1, 25, RecordingStorage{7, 2 * recordingGB}},
		3: {0, -1, RecordingStorage{0, -1}},
		4: {0, -1, RecordingStorage{0, -1}},
		5: {0, -1, RecordingStorage{0, -1}},
	} {
		if got[id] != want {
			t.Errorf("tenant %d: %+v, want %+v", id, got[id], want)
		}
		if s, err := RecordingStorageOf(db, id); err != nil || s != want.Recordings {
			t.Errorf("tenant %d: storage %+v, %v", id, s, err)
		}
	}
	for id, room := range map[uint]int{1: 8, 2: 24} {
		if CheckTenantLimit(db, id, LimitExtensions, room) != nil || CheckTenantLimit(db, id, LimitExtensions, room+1) == nil {
			t.Errorf("tenant %d: the limit isn't %d more", id, room)
		}
	}
}
