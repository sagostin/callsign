package backup

import (
	"archive/tar"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
)

// exportDB has two tenants' rows in a small schema of its own, built
// with SQL: export finds tables by their columns, not by model.
func exportDB(t *testing.T) *Service {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "test-key-for-tenant-export")
	t.Setenv("ENCRYPTION_SALT", "test-salt")
	db := testDB(t)
	if err := db.AutoMigrate(&models.TenantExport{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tenant_profiles (id integer primary key, uuid text, name text, deleted_at datetime)`,
		`CREATE TABLE tenants (id integer primary key, uuid text, name text, domain text, profile_id integer, created_at datetime, updated_at datetime, deleted_at datetime)`,
		`CREATE TABLE extensions (id integer primary key, uuid text, tenant_id integer, extension text, password text, deleted_at datetime)`,
		`CREATE TABLE dialplans (id integer primary key, uuid text, tenant_id integer, dialplan_name text)`,
		`CREATE TABLE dialplan_details (id integer primary key, dialplan_uuid text, action_data text)`,
		`CREATE TABLE setting_values (id integer primary key, scope text, scope_id integer, module text, key text, value text)`,
		`CREATE TABLE call_records (id integer primary key, tenant_id integer, caller text)`,
		`CREATE TABLE banned_ips (id integer primary key, tenant_id integer, ip text)`,
		`CREATE TABLE gateways (id integer primary key, tenant_id integer, name text)`,
		`INSERT INTO tenant_profiles VALUES (3, '6f1c0d2e-8a4b-4c1e-9d3a-333333333333', 'Small office', NULL)`,
		`INSERT INTO tenants (id, uuid, name, domain, profile_id) VALUES (1, '6f1c0d2e-8a4b-4c1e-9d3a-111111111111', 'Harbour Dental', 'harbour.example', 3), (2, '6f1c0d2e-8a4b-4c1e-9d3a-222222222222', 'Other', 'other.example', NULL)`,
		`INSERT INTO extensions VALUES (10, 'e10', 1, '1001', '` + models.SealSecret("sip-pass-1001") + `', NULL), (11, 'e11', 1, '1002', 'plain', '2026-01-01'), (12, 'e12', 2, '2001', 'x', NULL)`,
		`INSERT INTO dialplans VALUES (20, 'd20', 1, 'main'), (21, 'd21', 2, 'theirs')`,
		`INSERT INTO dialplan_details VALUES (30, 'd20', 'ours'), (31, 'd21', 'theirs')`,
		`INSERT INTO setting_values VALUES (40, 'tenant', 1, 'm', 'k', '1'), (41, 'extension', 10, 'm', 'k', '2'), (42, 'tenant', 2, 'm', 'k', '3'), (43, 'extension', 12, 'm', 'k', '4'), (44, 'system', 0, 'm', 'k', '5')`,
		`INSERT INTO call_records VALUES (50, 1, '+15550100'), (51, 2, '+15550199')`,
		`INSERT INTO banned_ips VALUES (60, 1, '203.0.113.9')`,
		`INSERT INTO gateways VALUES (70, NULL, 'system trunk'), (71, 1, 'their trunk')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	src := t.TempDir()
	write(t, filepath.Join(src, "tenants/1/media/ivr/welcome.wav"), "ours")
	write(t, filepath.Join(src, "tenants/2/media/ivr/welcome.wav"), "theirs")
	write(t, filepath.Join(src, "vm/default/harbour.example/1001/msg.wav"), "voicemail")
	write(t, filepath.Join(src, "vm/default/other.example/2001/msg.wav"), "theirs")
	write(t, filepath.Join(src, "rec/harbour.example/2026/12/24/call.wav"), "recording")
	write(t, filepath.Join(src, "fax/1/inbox/f.tif"), "fax")
	ScryptWorkFactor = 10
	t.Cleanup(func() { ScryptWorkFactor = 18 })
	return &Service{DB: db, Dir: filepath.Join(src, "backups"), Roots: []Root{
		{Name: "voicemail", Path: filepath.Join(src, "vm")},
		{Name: "fax", Path: filepath.Join(src, "fax")},
		{Name: "recordings", Path: filepath.Join(src, "rec"), Recordings: true},
		{Name: "tenant-audio", Path: filepath.Join(src, "tenants")},
		{Name: "greetings", Path: filepath.Join(src, "greetings")},
		{Name: "tenant-music", Path: filepath.Join(src, "music")},
	}}
}

// openExport decrypts an export with the passphrase and returns its entries.
func openExport(t *testing.T, path, pass string) (map[string][]byte, Manifest) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, _ := age.NewScryptIdentity(pass)
	r, err := age.Decrypt(f, id)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	zr, _ := zstd.NewReader(r)
	defer zr.Close()
	tr := tar.NewReader(zr)
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = b
	}
	var man Manifest
	if err := json.Unmarshal(out["manifest.json"], &man); err != nil {
		t.Fatal(err)
	}
	return out, man
}

func rowsOf(t *testing.T, b []byte) []map[string]interface{} {
	t.Helper()
	var rows []map[string]interface{}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return rows
}

func TestTenantExportSetupOnly(t *testing.T) {
	s := exportDB(t)
	const pass = "correct horse battery"
	if _, err := s.RunExport(1, 7, false, false, "short"); err == nil {
		t.Fatal("a short passphrase was taken")
	}
	if _, err := s.RunExport(99, 7, false, false, pass); err == nil {
		t.Fatal("exported a tenant that isn't there")
	}
	e, err := s.RunExport(1, 7, false, false, pass)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != "done" || e.FileName != "tenant-harbour.example-"+e.CreatedAt.Format("20060102-150405")+".tar.zst.age" {
		t.Fatalf("export: %+v", e)
	}
	path := s.ExportPath(e)
	raw, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(raw), "age-encryption.org/v1\n") || strings.Contains(string(raw), "sip-pass-1001") {
		t.Fatal("the export isn't encrypted")
	}
	if _, err := age.Decrypt(strings.NewReader(string(raw)), mustScrypt(t, "wrong passphrase!")); err == nil {
		t.Fatal("opened with the wrong passphrase")
	}

	files, man := openExport(t, path, pass)
	if man.Scope != "tenant:harbour.example" || man.Tenant == nil || man.Tenant.Profile != "Small office" || man.Tenant.History {
		t.Fatalf("manifest: %+v %+v", man, man.Tenant)
	}
	// Only this tenant's rows; soft-deleted ones left out; the sealed
	// password opened and listed.
	ext := rowsOf(t, files["db/extensions.json"])
	if len(ext) != 1 || ext[0]["extension"] != "1001" || ext[0]["password"] != "sip-pass-1001" {
		t.Fatalf("extensions: %v", ext)
	}
	if got := man.Tenant.Secrets["extensions"]; len(got) != 1 || got[0] != "password" {
		t.Fatalf("secrets: %v", man.Tenant.Secrets)
	}
	if d := rowsOf(t, files["db/dialplan_details.json"]); len(d) != 1 || d[0]["action_data"] != "ours" {
		t.Fatalf("dialplan details: %v", d)
	}
	sv := rowsOf(t, files["db/setting_values.json"])
	if len(sv) != 2 || man.Tenant.Tables["setting_values"] != 2 {
		t.Fatalf("settings: %v", sv)
	}
	if tn := rowsOf(t, files["db/tenants.json"]); len(tn) != 1 || tn[0]["domain"] != "harbour.example" {
		t.Fatalf("tenant: %v", tn)
	}
	if g := rowsOf(t, files["db/gateways.json"]); len(g) != 1 || g[0]["name"] != "their trunk" {
		t.Fatalf("gateways: %v", g)
	}
	// No history, no live state; the tenant's audio but nobody else's,
	// and no voicemail without history.
	for _, name := range []string{"db/call_records.json", "db/banned_ips.json", "db/tenant_exports.json", "files/voicemail/1001/msg.wav", "files/tenant-audio/media/ivr/welcome.wav"} {
		_, ok := files[name]
		if want := name == "files/tenant-audio/media/ivr/welcome.wav"; ok != want {
			t.Fatalf("%s: in the export = %v", name, ok)
		}
	}
	if string(files["files/tenant-audio/media/ivr/welcome.wav"]) != "ours" || e.FileCount != 1 {
		t.Fatalf("audio: %q, %d files", files["files/tenant-audio/media/ivr/welcome.wav"], e.FileCount)
	}
	// Every entry is in the manifest with its checksum.
	if len(man.Files) != len(files)-1 {
		t.Fatalf("manifest lists %d of %d entries", len(man.Files), len(files)-1)
	}
}

func mustScrypt(t *testing.T, pass string) age.Identity {
	id, err := age.NewScryptIdentity(pass)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTenantExportHistoryAndRecordings(t *testing.T) {
	s := exportDB(t)
	const pass = "correct horse battery"
	e, err := s.RunExport(1, 7, false, true, pass) // recordings bring history
	if err != nil {
		t.Fatal(err)
	}
	if !e.History || !e.Recordings || e.Status != "done" {
		t.Fatalf("export: %+v", e)
	}
	files, man := openExport(t, s.ExportPath(e), pass)
	if cr := rowsOf(t, files["db/call_records.json"]); len(cr) != 1 || cr[0]["caller"] != "+15550100" {
		t.Fatalf("calls: %v", cr)
	}
	for name, want := range map[string]string{
		"files/voicemail/1001/msg.wav":         "voicemail",
		"files/recordings/2026/12/24/call.wav": "recording",
		"files/fax/inbox/f.tif":                "fax",
	} {
		if string(files[name]) != want {
			t.Fatalf("%s: %q", name, files[name])
		}
	}
	if _, ok := files["db/banned_ips.json"]; ok || !man.IncludesRecordings {
		t.Fatal("live state exported, or recordings not marked")
	}
}

func TestTenantExportPruneAndRecover(t *testing.T) {
	s := exportDB(t)
	clock := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	e, err := s.RunExport(1, 7, false, false, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	path := s.ExportPath(e)
	stale := &models.TenantExport{TenantID: 1, Status: models.BackupRunning, CreatedAt: clock}
	s.DB.Create(stale)
	write(t, filepath.Join(s.ExportDir(), ".tenant-x.part"), "partial")
	s.Recover()
	s.DB.First(stale, stale.ID)
	if stale.Status != models.BackupFailed {
		t.Fatalf("left running: %+v", stale)
	}
	if _, err := os.Stat(filepath.Join(s.ExportDir(), ".tenant-x.part")); !os.IsNotExist(err) {
		t.Fatal("partial file left")
	}

	clock = clock.Add(ExportTTL - time.Minute)
	s.PruneExports()
	if _, err := os.Stat(path); err != nil {
		t.Fatal("pruned too soon")
	}
	clock = clock.Add(2 * time.Minute)
	s.PruneExports()
	var n int64
	s.DB.Model(&models.TenantExport{}).Count(&n)
	if _, err := os.Stat(path); !os.IsNotExist(err) || n != 0 {
		t.Fatalf("old exports left: %d rows", n)
	}
}

func TestExportTokens(t *testing.T) {
	now := time.Now()
	tok := ExportToken("secret", 5, now.Add(time.Minute))
	if id, ok := ParseExportToken("secret", tok, now); !ok || id != 5 {
		t.Fatal("export link refused")
	}
	if _, ok := ParseToken("secret", tok, now); ok {
		t.Fatal("an export link opened a backup")
	}
	if _, ok := ParseExportToken("secret", Token("secret", 5, now.Add(time.Minute)), now); ok {
		t.Fatal("a backup link opened an export")
	}
}
