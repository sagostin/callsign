package handlers

import (
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestValidFaxBoxMode(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	db.AutoMigrate(&models.Extension{})
	db.Create(&models.Extension{TenantID: 1, Extension: "1009", Password: "x"})
	for _, c := range []struct {
		mode, ext string
		ok        bool
	}{
		{"", "", true},
		{"receive", "", true},
		{"ring_extension", "", false},
		{"ring_extension", " 1009 ", true},
		{"ring_extension", "1010", false},
		{"forward", "1009", false},
	} {
		box := models.FaxBox{InboundMode: c.mode, Extension: c.ext}
		if msg := validFaxBoxMode(db, 1, &box); (msg == "") != c.ok {
			t.Errorf("%q %q: %q", c.mode, c.ext, msg)
		}
	}
	// Another tenant's extension doesn't count.
	if validFaxBoxMode(db, 2, &models.FaxBox{InboundMode: "ring_extension", Extension: "1009"}) == "" {
		t.Error("cross-tenant extension accepted")
	}
}
