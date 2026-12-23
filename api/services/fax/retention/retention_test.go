package retention

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.FaxBox{}, &models.FaxJob{}, &models.FaxAttempt{}, &models.FaxDelivery{},
		&models.FaxPageResult{}, &models.FaxNotificationLog{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPurge(t *testing.T) {
	db := testDB(t)
	root := t.TempDir()
	old := esl.FaxRoot
	esl.FaxRoot = root
	defer func() { esl.FaxRoot = old }()

	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	ago := func(days int) *time.Time { t := now.AddDate(0, 0, -days); return &t }

	short := models.FaxBox{TenantID: 1, Name: "Short", DID: "1", RetentionDays: 7}
	forever := models.FaxBox{TenantID: 1, Name: "Forever", DID: "2"}
	gone := models.FaxBox{TenantID: 1, Name: "Gone", DID: "3", RetentionDays: 1}
	for _, b := range []*models.FaxBox{&short, &forever, &gone} {
		if err := db.Create(b).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&forever).Update("retention_days", 0) // 0 keeps faxes for good
	db.Delete(&gone)                               // its faxes fall back to the default

	job := func(name string, box *models.FaxBox, status string, done *time.Time) uint {
		j := models.FaxJob{UUID: uuid.New(), TenantID: 1, Direction: "inbound", Status: status, CompletedAt: done,
			CallerNumber: name, FileName: filepath.Join(root, name+".tif")}
		if box != nil {
			j.FaxBoxID = &box.ID
		}
		if err := os.WriteFile(j.FileName, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&j).Error; err != nil {
			t.Fatal(err)
		}
		db.Create(&models.FaxAttempt{FaxJobID: j.ID, TenantID: 1, Kind: models.FaxLegReception})
		return j.ID
	}
	job("short-old", &short, models.FaxStatusComplete, ago(8))
	job("short-new", &short, models.FaxStatusComplete, ago(6))
	job("short-failed-old", &short, models.FaxStatusFailed, ago(30))
	job("short-sending", &short, models.FaxStatusRetry, ago(30)) // not finished: kept
	job("forever-old", &forever, models.FaxStatusComplete, ago(4000))
	job("gone-recent", &gone, models.FaxStatusComplete, ago(30)) // default 90 days
	job("gone-old", &gone, models.FaxStatusComplete, ago(91))
	job("nobox-old", nil, models.FaxStatusCancelled, ago(100))

	if n := Purge(db, now); n != 4 {
		t.Fatalf("purged %d, want 4", n)
	}
	var left []string
	db.Unscoped().Model(&models.FaxJob{}).Pluck("caller_number", &left)
	sort.Strings(left)
	want := []string{"forever-old", "gone-recent", "short-new", "short-sending"}
	if len(left) != len(want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	for i := range want {
		if left[i] != want[i] {
			t.Fatalf("left %v, want %v", left, want)
		}
	}
	var legs int64
	db.Model(&models.FaxAttempt{}).Count(&legs)
	if legs != 4 {
		t.Fatalf("%d legs left, want 4", legs)
	}
	if _, err := os.Stat(filepath.Join(root, "short-old.tif")); !os.IsNotExist(err) {
		t.Fatal("the purged fax's file is still there")
	}
	if _, err := os.Stat(filepath.Join(root, "short-new.tif")); err != nil {
		t.Fatal("a kept fax's file was removed")
	}
}
