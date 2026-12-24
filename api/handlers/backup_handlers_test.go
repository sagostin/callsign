package handlers

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/backup"

	"github.com/gofiber/fiber/v2"
)

func TestBackupRoutes(t *testing.T) {
	db := newTestDB(t, &models.BackupSettings{}, &models.Backup{})
	dir := t.TempDir()
	h := &Handler{DB: db, Config: &config.Config{JWTSecret: "s3cret"},
		Backups: &backup.Service{DB: db, Dir: filepath.Join(dir, "backups"),
			Dump: func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, "PGDMP"); return err }}}
	app := fiber.New()
	app.Get("/system/backups", h.ListBackups)
	app.Post("/system/backups", h.RunBackup)
	app.Put("/system/backups/settings", h.UpdateBackupSettings)
	app.Post("/system/backups/:id/link", h.BackupDownloadLink)
	app.Delete("/system/backups/:id", h.DeleteBackup)
	app.Get("/api/backups/download/:token", h.DownloadBackup)

	// Defaults before anything is saved.
	_, raw := doJSON(t, app, "GET", "/system/backups", "")
	if !jsonHas(raw, `"enabled":true`) || !jsonHas(raw, `"hour":2`) || !jsonHas(raw, `"keep":7`) || !jsonHas(raw, `"free_bytes":`) {
		t.Fatalf("list: %s", raw)
	}
	for _, bad := range []string{`{"hour":24,"keep":7}`, `{"hour":2,"keep":0}`} {
		if code, _ := doJSON(t, app, "PUT", "/system/backups/settings", bad); code != 400 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code, raw := doJSON(t, app, "PUT", "/system/backups/settings", `{"enabled":true,"hour":3,"keep":5,"include_recordings":false}`); code != 200 || !jsonHas(raw, `"hour":3`) {
		t.Fatalf("save: %d %s", code, raw)
	}

	code, raw := doJSON(t, app, "POST", "/system/backups", "")
	if code != 202 {
		t.Fatalf("run: %d %s", code, raw)
	}
	var started struct{ Data models.Backup }
	json.Unmarshal(raw, &started)
	for h.Backups.Running() {
		time.Sleep(5 * time.Millisecond)
	}
	var b models.Backup
	db.First(&b, started.Data.ID)
	if b.Status != models.BackupDone || b.StartedBy != "manual" || b.IncludesRecordings {
		t.Fatalf("backup: %+v", b)
	}

	// A link downloads the archive; tampered or expired, it doesn't.
	_, raw = doJSON(t, app, "POST", "/system/backups/"+itoa(b.ID)+"/link", "")
	var link struct{ URL string }
	json.Unmarshal(raw, &link)
	if !strings.HasPrefix(link.URL, "/api/backups/download/") {
		t.Fatalf("link: %s", raw)
	}
	code, body := doJSON(t, app, "GET", link.URL, "")
	want, _ := os.ReadFile(h.Backups.Path(&b))
	if code != 200 || len(body) == 0 || string(body) != string(want) {
		t.Fatalf("download: %d, %d bytes", code, len(body))
	}
	flip := "0"
	if strings.HasSuffix(link.URL, "0") {
		flip = "1"
	}
	if code, _ := doJSON(t, app, "GET", link.URL[:len(link.URL)-1]+flip, ""); code != 404 {
		t.Fatalf("tampered: %d", code)
	}
	backupNow = func() time.Time { return time.Now().Add(10 * time.Minute) }
	defer func() { backupNow = time.Now }()
	if code, _ := doJSON(t, app, "GET", link.URL, ""); code != 404 {
		t.Fatalf("expired: %d", code)
	}
	if code, _ := doJSON(t, app, "POST", "/system/backups/999/link", ""); code != 404 {
		t.Fatalf("missing: %d", code)
	}

	// An archive that isn't there is listed as missing.
	os.Rename(h.Backups.Path(&b), h.Backups.Path(&b)+".moved")
	if _, raw := doJSON(t, app, "GET", "/system/backups", ""); !jsonHas(raw, `"missing":true`) {
		t.Fatalf("missing: %s", raw)
	}
	os.Rename(h.Backups.Path(&b)+".moved", h.Backups.Path(&b))

	if code, _ := doJSON(t, app, "DELETE", "/system/backups/"+itoa(b.ID), ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(h.Backups.Path(&b)); !os.IsNotExist(err) {
		t.Fatal("archive still there")
	}
}
