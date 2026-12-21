package models

import (
	"os"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestVoicemailRecountAndSharedFile(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:vm?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&VoicemailBox{}, &VoicemailMessage{}); err != nil {
		t.Fatal(err)
	}
	box := VoicemailBox{TenantID: 1, Extension: "1001", Enabled: true, NewMessages: -1, SavedMessages: 7}
	db.Create(&box)

	file := filepath.Join(t.TempDir(), "msg_a.wav")
	os.WriteFile(file, []byte("x"), 0o644)
	m1 := VoicemailMessage{BoxID: box.ID, TenantID: 1, FilePath: file, IsNew: true}
	m2 := VoicemailMessage{BoxID: box.ID, TenantID: 1, FilePath: file, IsNew: true} // forwarded copy
	m3 := VoicemailMessage{BoxID: box.ID, TenantID: 1, FilePath: "other", IsNew: false}
	db.Create(&m1)
	db.Create(&m2)
	db.Create(&m3)
	db.Model(&m3).Update("is_new", false) // default:true ignores false on Create

	if n, s := box.Recount(db); n != 2 || s != 1 {
		t.Fatalf("recount = %d/%d, want 2/1", n, s)
	}
	var stored VoicemailBox
	db.First(&stored, box.ID)
	if stored.NewMessages != 2 || stored.SavedMessages != 1 {
		t.Fatalf("stored counters = %d/%d, want 2/1", stored.NewMessages, stored.SavedMessages)
	}

	db.Delete(&m1)
	RemoveVoicemailFileIfUnused(db, file)
	if _, err := os.Stat(file); err != nil {
		t.Fatal("file removed while a forwarded copy still uses it")
	}
	db.Delete(&m2)
	RemoveVoicemailFileIfUnused(db, file)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("file kept after its last message was deleted")
	}
}
