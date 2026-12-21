package queue

import (
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExitAction(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:exit?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	db.AutoMigrate(&models.RingGroup{})
	db.Create(&models.RingGroup{TenantID: 1, Name: "Sales", Extension: "6000", Enabled: true})
	db.Create(&models.RingGroup{TenantID: 2, Name: "Theirs", Extension: "6999", Enabled: true})

	cases := []struct{ typ, val, app, data string }{
		{"", "", "hangup", "NORMAL_CLEARING"},
		{"voicemail", "1001", "transfer", "vmdeposit-1001 XML a.test"},
		{"ring_group", "1", "transfer", "6000 XML a.test"},
		{"ring_group", "2", "hangup", "NORMAL_CLEARING"}, // other tenant's
		{"extension", "1002", "transfer", "1002 XML a.test"},
		{"external", "15551234567", "transfer", "15551234567 XML a.test"},
		{"external", "x; bad", "hangup", "NORMAL_CLEARING"},
	}
	for _, c := range cases {
		app, data := exitAction(db, 1, "a.test", c.typ, c.val)
		if app != c.app || data != c.data {
			t.Errorf("%s %q → %s %q, want %s %q", c.typ, c.val, app, data, c.app, c.data)
		}
	}
}
