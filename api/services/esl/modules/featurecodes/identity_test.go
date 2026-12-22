package featurecodes

import (
	"errors"
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// A feature code changes the settings of the extension the caller signed in
// as, never of whatever number the phone put in its caller ID.
func TestLookupCallerExtension(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:fcident?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Extension{}); err != nil {
		t.Fatal(err)
	}
	a := models.Tenant{Name: "A", Domain: "a.test"}
	b := models.Tenant{Name: "B", Domain: "b.test"}
	db.Create(&a)
	db.Create(&b)
	db.Create(&models.Extension{TenantID: a.ID, Extension: "1001", Domain: "a.test", Password: "x", Enabled: true})
	db.Create(&models.Extension{TenantID: b.ID, Extension: "2001", Domain: "b.test", Password: "x", Enabled: true})

	ext, err := lookupCallerExtension(db, a.ID, "1001")
	if err != nil || ext.Extension != "1001" {
		t.Fatalf("signed in as 1001: got %v, %v", ext, err)
	}
	// Not signed in (a trunk, a transfer, a spoofed caller ID): refused,
	// whatever the caller ID says.
	if _, err := lookupCallerExtension(db, a.ID, ""); !errors.Is(err, errNotSignedIn) {
		t.Errorf("no signed-in extension: want errNotSignedIn, got %v", err)
	}
	// Another tenant's extension number never matches.
	if _, err := lookupCallerExtension(db, a.ID, "2001"); err == nil {
		t.Error("another tenant's extension should not be found")
	}
}
