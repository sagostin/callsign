package models

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestSeparateReusedMailboxes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:reusedboxes?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}, &VoicemailBox{}, &VoicemailMessage{}, &OnCallList{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return time.Date(2026, 12, n, 12, 0, 0, 0, time.UTC) }
	ext := func(id uint, number, pin string, made int, gone int) {
		e := Extension{ID: id, TenantID: 1, Extension: number, CreatedAt: day(made), VoicemailEnabled: true, VoicemailPassword: pin}
		if gone > 0 {
			e.DeletedAt = gorm.DeletedAt{Time: day(gone), Valid: true}
		}
		if err := db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}
	box := func(id, ext uint, number string) {
		if err := db.Create(&VoicemailBox{ID: id, TenantID: 1, ExtensionID: ext, Extension: number, Password: "0000"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	msg := func(box uint, name string, on int) {
		if err := db.Create(&VoicemailMessage{TenantID: 1, BoxID: box, CallerIDName: name, IsNew: true, CreatedAt: day(on)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 1001: deleted on the 10th, somebody new since the 12th.
	ext(1, "1001", "1111", 1, 10)
	ext(2, "1001", "2222", 12, 0)
	box(1, 1, "1001")
	box(2, 2, "1001")
	msg(1, "old", 5)
	msg(1, "between", 11)
	msg(1, "new", 13)
	msg(2, "new too", 14)
	// 1002 was never reused; calls may still go to its mailbox on purpose.
	ext(3, "1002", "", 1, 10)
	box(3, 3, "1002")
	msg(3, "kept", 5)
	// 1003 was always one person's, and 1004's owner is unknown.
	ext(4, "1003", "", 5, 0)
	box(4, 4, "1003")
	msg(4, "imported", 1)
	ext(5, "1004", "", 5, 0)
	box(5, 999, "1004")
	msg(5, "unknown", 1)

	for i := 0; i < 2; i++ { // the second run changes nothing
		if err := SeparateReusedMailboxes(db); err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		var boxes []VoicemailBox
		db.Order("id").Find(&boxes)
		for _, b := range boxes {
			names := []string{}
			db.Model(&VoicemailMessage{}).Where("box_id = ?", b.ID).Order("id").Pluck("caller_id_name", &names)
			got[b.Extension] += fmt.Sprintf("%d %d %s %d %v", b.ID, b.ExtensionID, b.Password, b.NewMessages, names)
		}
		want := map[string]string{"1001": "1 2 2222 2 [new new too]", "1002": "3 3 0000 0 [kept]", "1003": "4 4 0000 0 [imported]", "1004": "5 999 0000 0 [unknown]"}
		for k, w := range want {
			if g := got[k]; g != w {
				t.Errorf("run %d, %s: %q, want %q", i+1, k, g, w)
			}
		}
	}
}
