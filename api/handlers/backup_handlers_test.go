package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

	t.Setenv("ENCRYPTION_KEY", "test-key-for-backup-settings")
	t.Setenv("ENCRYPTION_SALT", "test-salt")
	// Off-site: the secret key is stored sealed and never sent back; a
	// save without one keeps it; bad settings are refused.
	app.Post("/system/backups/offsite/test", h.TestBackupOffsite)
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>")
		}
	}))
	defer s3.Close()
	offsite := `{"enabled":true,"hour":3,"keep":5,"offsite_enabled":true,"s3_endpoint":"` + s3.URL + `","s3_bucket":"b","s3_access_key":"AK","s3_path_style":true,"offsite_keep":10`
	if code, raw := doJSON(t, app, "PUT", "/system/backups/settings", offsite+`}`); code != 400 || !jsonHas(raw, "secret key") {
		t.Fatalf("no secret: %d %s", code, raw)
	}
	if code, raw := doJSON(t, app, "POST", "/system/backups/offsite/test", offsite+`,"s3_secret_key":"TOPSECRET"}`); code != 200 {
		t.Fatalf("test: %d %s", code, raw)
	}
	if code, raw := doJSON(t, app, "PUT", "/system/backups/settings", offsite+`,"s3_secret_key":"TOPSECRET"}`); code != 200 || jsonHas(raw, "TOPSECRET") || !jsonHas(raw, `"s3_secret_set":true`) {
		t.Fatalf("save: %d %s", code, raw)
	}
	var stored models.BackupSettings
	db.First(&stored, 1)
	if stored.S3SecretKey == "TOPSECRET" || models.OpenSecret(stored.S3SecretKey) != "TOPSECRET" {
		t.Fatal("the secret key isn't stored sealed")
	}
	if code, raw := doJSON(t, app, "PUT", "/system/backups/settings", offsite+`,"age_recipient":"AGE-SECRET-KEY-1ABC"}`); code != 400 || !jsonHas(raw, "private key") {
		t.Fatalf("private key pasted: %d %s", code, raw)
	}
	if _, raw := doJSON(t, app, "GET", "/system/backups", ""); jsonHas(raw, "TOPSECRET") || !jsonHas(raw, `"s3_secret_set":true`) {
		t.Fatalf("list: %s", raw)
	}
	// Off again, so the backup below doesn't upload.
	doJSON(t, app, "PUT", "/system/backups/settings", `{"enabled":true,"hour":3,"keep":5,"include_recordings":false,"offsite_keep":10}`)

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

func TestTenantExportRoutes(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.TenantExport{})
	db.Exec(`INSERT INTO tenants (id, uuid, name, domain, created_at, updated_at) VALUES (1, '6f1c0d2e-8a4b-4c1e-9d3a-111111111111', 'Harbour', 'harbour.example', ?, ?)`, time.Now(), time.Now())
	backup.ScryptWorkFactor = 10
	defer func() { backup.ScryptWorkFactor = 18 }()
	h := &Handler{DB: db, Config: &config.Config{JWTSecret: "s3cret"},
		Backups: &backup.Service{DB: db, Dir: filepath.Join(t.TempDir(), "backups")}}
	app := fiber.New()
	app.Get("/system/tenants/:id/exports", h.ListTenantExports)
	app.Post("/system/tenants/:id/exports", h.ExportTenant)
	app.Post("/system/tenant-exports/:id/link", h.TenantExportLink)
	app.Delete("/system/tenant-exports/:id", h.DeleteTenantExport)
	app.Get("/api/tenant-exports/download/:token", h.DownloadTenantExport)
	app.Get("/api/backups/download/:token", h.DownloadBackup)

	if code, _ := doJSON(t, app, "POST", "/system/tenants/9/exports", `{"passphrase":"correct horse battery"}`); code != 404 {
		t.Fatalf("unknown tenant: %d", code)
	}
	if code, raw := doJSON(t, app, "POST", "/system/tenants/1/exports", `{"passphrase":"short"}`); code != 400 || !jsonHas(raw, "12 characters") {
		t.Fatalf("short passphrase: %d %s", code, raw)
	}
	if code, raw := doJSON(t, app, "POST", "/system/tenants/1/exports", `{"passphrase":"correct horse battery"}`); code != 202 {
		t.Fatalf("start: %d %s", code, raw)
	}
	deadline := time.Now().Add(10 * time.Second)
	for h.Backups.Exporting() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	_, raw := doJSON(t, app, "GET", "/system/tenants/1/exports", "")
	if !jsonHas(raw, `"status":"done"`) || jsonHas(raw, "correct horse") || !jsonHas(raw, `"min_passphrase":12`) {
		t.Fatalf("list: %s", raw)
	}
	var e models.TenantExport
	db.First(&e)
	_, raw = doJSON(t, app, "POST", "/system/tenant-exports/"+itoa(e.ID)+"/link", "")
	var link struct{ URL string }
	json.Unmarshal([]byte(raw), &link)
	res, _ := app.Test(httptest.NewRequest("GET", link.URL, nil))
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.HasPrefix(string(body), "age-encryption.org/v1\n") {
		t.Fatalf("download: %d", res.StatusCode)
	}
	// The export's token doesn't open a backup with the same id.
	res, _ = app.Test(httptest.NewRequest("GET", strings.Replace(link.URL, "tenant-exports", "backups", 1), nil))
	if res.StatusCode != 404 {
		t.Fatalf("export link on the backup route: %d", res.StatusCode)
	}
	if code, _ := doJSON(t, app, "DELETE", "/system/tenant-exports/"+itoa(e.ID), ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(h.Backups.ExportPath(&e)); !os.IsNotExist(err) {
		t.Fatal("archive left after delete")
	}
}
