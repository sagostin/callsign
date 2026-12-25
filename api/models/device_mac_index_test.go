package models

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDeletedMACCanBeAddedAgain(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mac_index?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// An install from before: the old unique index over every row.
	db.AutoMigrate(&Device{})
	db.Exec("CREATE UNIQUE INDEX idx_devices_mac ON devices (mac)")
	if err := MigrateDeviceMACIndex(db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDeviceMACIndex(db); err != nil { // runs on every start
		t.Fatal(err)
	}

	first := Device{TenantID: 1, MAC: "805ec0a1b2c3"}
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&Device{TenantID: 1, MAC: "805ec0a1b2c3"}).Error; err == nil {
		t.Fatal("two live devices with one MAC")
	}
	db.Delete(&first)
	if err := db.Create(&Device{TenantID: 1, MAC: "805ec0a1b2c3"}).Error; err != nil {
		t.Fatalf("re-adding a deleted MAC: %v", err)
	}
}
