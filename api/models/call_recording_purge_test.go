package models

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPurgeExpiredRecordings(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&CallRecording{}, &Transcription{}, &TranscriptionSegment{}, &TranscriptSummary{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep.wav")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	file := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	_ = os.WriteFile(outside, []byte("x"), 0o644)
	recs := []CallRecording{
		{TenantID: 1, CallUUID: "a", FilePath: file("expired.wav"), ExpiresAt: now.Add(-time.Hour)},
		{TenantID: 1, CallUUID: "b", FilePath: file("current.wav"), ExpiresAt: now.Add(time.Hour)},
		{TenantID: 1, CallUUID: "c", FilePath: file("noexpiry.wav")},
		{TenantID: 1, CallUUID: "d", FilePath: file("archived.wav"), ExpiresAt: now.Add(-time.Hour), Archived: true},
		{TenantID: 1, CallUUID: "e", FilePath: outside, ExpiresAt: now.Add(-time.Hour)}, // row goes, the file outside root stays
	}
	for i := range recs {
		if err := db.Create(&recs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&Transcription{TenantID: 1, CallRecordingID: recs[0].ID}).Error; err != nil {
		t.Fatal(err)
	}

	n, err := PurgeExpiredRecordings(db, root, now, 100)
	if err != nil || n != 2 {
		t.Fatalf("purged %d, %v; want 2", n, err)
	}
	var left []string
	db.Model(&CallRecording{}).Order("call_uuid").Pluck("call_uuid", &left)
	if len(left) != 3 || left[0] != "b" || left[1] != "c" || left[2] != "d" {
		t.Fatalf("left %v", left)
	}
	if _, err := os.Stat(filepath.Join(root, "expired.wav")); !os.IsNotExist(err) {
		t.Fatal("expired file kept")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("file outside the recordings folder was removed")
	}
	var tc int64
	db.Model(&Transcription{}).Count(&tc)
	if tc != 0 {
		t.Fatal("transcript kept")
	}
}
