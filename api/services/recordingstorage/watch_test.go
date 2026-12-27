package recordingstorage

import (
	"errors"
	"strings"
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCheck(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.User{}, &models.CallRecording{}); err != nil {
		t.Fatal(err)
	}
	plan := models.TenantProfile{Name: "P", RecordingStorage: 10}
	db.Create(&plan)
	db.Create(&models.Tenant{ID: 1, Name: "Acme", Domain: "a.test", ProfileID: &plan.ID, Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "No plan", Domain: "b.test", Enabled: true})
	one := uint(1)
	db.Create(&models.User{TenantID: &one, Username: "admin", Email: "admin@a.test", Password: "x", Role: models.RoleTenantAdmin, Enabled: true})
	db.Create(&models.User{TenantID: &one, Username: "user", Email: "user@a.test", Password: "x", Role: models.RoleUser, Enabled: true})
	rec := models.CallRecording{TenantID: 1}
	db.Create(&rec)
	db.Create(&models.CallRecording{TenantID: 2, FileSize: 500 << 30})

	var sent []string
	var mailErr error
	changes := 0
	w := &Watcher{DB: db, Changed: func() { changes++ }, SendEmail: func(_, to, subject, _ string) error {
		if mailErr == nil {
			sent = append(sent, to+": "+subject)
		}
		return mailErr
	}}
	step := func(gb int64, wantMail string, wantChanges int) {
		t.Helper()
		db.Model(&rec).Update("file_size", gb<<30)
		sent = nil
		w.Check()
		w.Check() // told once
		if got := strings.Join(sent, "|"); got != wantMail || changes != wantChanges {
			t.Errorf("%d GB: sent %q, %d changes", gb, got, changes)
		}
	}
	full := "admin@a.test: Calls are no longer being recorded: storage is full"
	step(7, "", 0)
	mailErr = errors.New("down")
	step(8, "", 0)
	mailErr = nil
	step(8, "admin@a.test: Call recording storage is 80% full", 0)
	step(10, full, 1)
	step(9, "", 2) // room again, still over 80%
	step(10, full, 3)
	step(1, "", 4)
}
