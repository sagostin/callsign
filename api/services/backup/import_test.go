package backup

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The schema of the round trip: a few tables with the kinds of links
// import has to follow.
var importSchema = []string{
	`CREATE TABLE tenant_profiles (id integer primary key, uuid text, name text, deleted_at datetime)`,
	`CREATE TABLE tenants (id integer primary key, uuid text, name text, domain text, settings text DEFAULT '{}', server text not null default '', profile_id integer REFERENCES tenant_profiles(id), created_at datetime, updated_at datetime, deleted_at datetime)`,
	`CREATE UNIQUE INDEX idx_tenants_domain ON tenants(domain)`,
	`CREATE TABLE extensions (id integer primary key, uuid text, tenant_id integer REFERENCES tenants(id), extension text, password text, deleted_at datetime)`,
	`CREATE TABLE extension_settings (id integer primary key, extension_uuid text, setting_name text)`,
	`CREATE TABLE voicemail_boxes (id integer primary key, tenant_id integer, extension_id integer, mailbox text)`,
	`CREATE TABLE dialplans (id integer primary key, uuid text, tenant_id integer, dialplan_name text, dialplan_xml text)`,
	`CREATE TABLE dialplan_details (id integer primary key, dialplan_uuid text, action_data text)`,
	`CREATE TABLE setting_values (id integer primary key, scope text, scope_id integer, module text, key text, value text)`,
	`CREATE TABLE number_groups (id integer primary key, name text, deleted_at datetime)`,
	`CREATE TABLE system_numbers (id integer primary key, tenant_id integer, phone_number text, number_group_id integer, destination_id integer REFERENCES destinations(id))`,
	`CREATE UNIQUE INDEX idx_numbers ON system_numbers(phone_number)`,
	`CREATE TABLE destinations (id integer primary key, tenant_id integer, destination_type text, destination_target text)`,
	`CREATE TABLE media_files (id integer primary key, tenant_id integer, path text)`,
	`CREATE TABLE broadcast_campaigns (id integer primary key, tenant_id integer, name text, status text, note text)`,
	`CREATE TABLE broadcast_recipients (id integer primary key, tenant_id integer, campaign_id integer, number text)`,
	`CREATE TABLE ivr_menus (id integer primary key, tenant_id integer, parent_id integer REFERENCES ivr_menus(id), name text)`,
	`CREATE TABLE gateways (id integer primary key, tenant_id integer, gateway_name text, username text, server text not null default '')`,
	`CREATE TABLE default_outbound_routes (id integer primary key, tenant_id integer, name text, gateway_id integer, gateway2_id integer, global_route_id integer, time_condition_id integer, number_list_id integer)`,
	`CREATE TABLE number_lists (id integer primary key, tenant_id integer, name text)`,
	`CREATE TABLE number_list_entries (id integer primary key, list_id integer, prefix text)`,
	`CREATE TABLE classes_of_service (id integer primary key, created_at datetime, updated_at datetime, tenant_id integer, key text, name text, description text, toll_allow text, tags text)`,
	`CREATE TABLE extension_profiles (id integer primary key, uuid text, created_at datetime, updated_at datetime, tenant_id integer, name text, color text, permissions text, call_handling text, class_of_service_id integer, tags text, deleted_at datetime)`,
	`CREATE TABLE routing_grants (id integer primary key, tenant_id integer, kind text, target_id integer)`,
}

func openDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+name+"?mode=memory&cache=shared"),
		&gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.BackupSettings{}, &models.Backup{}, &models.TenantExport{}, &models.TenantImport{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range importSchema {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return db
}

func run(t *testing.T, db *gorm.DB, qs ...string) {
	t.Helper()
	for _, q := range qs {
		if err := db.Exec(q).Error; err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

const (
	uTenant  = "6f1c0d2e-8a4b-4c1e-9d3a-000000000001"
	uExt     = "6f1c0d2e-8a4b-4c1e-9d3a-000000000002"
	uDialpl  = "6f1c0d2e-8a4b-4c1e-9d3a-000000000003"
	uProfile = "6f1c0d2e-8a4b-4c1e-9d3a-000000000004"
	pass     = "correct horse battery"
)

func roots(dir string) []Root {
	return []Root{
		{Name: "voicemail", Path: filepath.Join(dir, "vm")},
		{Name: "fax", Path: filepath.Join(dir, "fax")},
		{Name: "recordings", Path: filepath.Join(dir, "rec"), Recordings: true},
		{Name: "tenant-audio", Path: filepath.Join(dir, "tenants")},
		{Name: "tenant-music", Path: filepath.Join(dir, "music")},
	}
}

// exportFrom builds the source server, exports tenant 1 and returns the
// file's bytes.
func exportFrom(t *testing.T) []byte {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", "source-server-key")
	t.Setenv("ENCRYPTION_SALT", "source-salt")
	ScryptWorkFactor = 10
	t.Cleanup(func() { ScryptWorkFactor = 18 })
	db := openDB(t, "src")
	dir := t.TempDir()
	run(t, db,
		`INSERT INTO tenant_profiles VALUES (5, '`+uProfile+`', 'Small office', NULL)`,
		`INSERT INTO number_groups VALUES (8, 'Main carrier', NULL)`,
		`INSERT INTO tenants (id, uuid, name, domain, profile_id, settings) VALUES (1, '`+uTenant+`', 'Harbour Dental', 'harbour.example', 5, '`+models.SealTenantSettings(`{"smtp_password":"hunter2"}`)+`')`,
		`INSERT INTO extensions VALUES (10, '`+uExt+`', 1, '1001', '`+models.SealSecret("sip-pass")+`', NULL)`,
		`INSERT INTO extension_settings VALUES (11, '`+uExt+`', 'ring')`,
		`INSERT INTO voicemail_boxes VALUES (12, 1, 10, '1001')`,
		`INSERT INTO dialplans VALUES (20, '`+uDialpl+`', 1, 'main', '<x uuid="`+uDialpl+`"/>')`,
		`INSERT INTO dialplan_details VALUES (21, '`+uDialpl+`', 'ours')`,
		`INSERT INTO setting_values VALUES (30, 'tenant', 1, 'm', 'a', '1'), (31, 'extension', 10, 'm', 'b', '2')`,
		`INSERT INTO destinations VALUES (40, 1, 'extension', '1001')`,
		`INSERT INTO system_numbers VALUES (41, 1, '+15550100', 8, 40)`,
		`INSERT INTO media_files VALUES (50, 1, '`+filepath.Join(dir, "tenants", "1")+`/media/welcome.wav')`,
		`INSERT INTO media_files VALUES (51, 1, 'tenants/1/media/recording/hours.wav')`,
		`INSERT INTO ivr_menus VALUES (60, 1, NULL, 'main'), (61, 1, 60, 'sub')`,
		`INSERT INTO broadcast_campaigns VALUES (70, 1, 'now', 'running', ''), (71, 1, 'soon', 'scheduled', ''), (72, 1, 'done', 'completed', '')`,
		`INSERT INTO broadcast_recipients VALUES (80, 1, 70, '+15550101'), (81, 1, 71, '+15550102'), (82, 1, 72, '+15550103')`,
		`INSERT INTO gateways (id, tenant_id, gateway_name, username) VALUES (90, NULL, 'carrier', 'same'), (91, 1, 'theirs', 'same'), (92, NULL, 'only here', 'same')`,
		`INSERT INTO default_outbound_routes VALUES (95, NULL, 'World', 90, NULL, NULL, NULL, NULL), (96, 1, 'Out', 90, 91, NULL, NULL, 80), (97, 1, 'Via', 0, NULL, 95, NULL, 81), (98, 1, 'Lost', 92, NULL, NULL, NULL, 82)`,
		`INSERT INTO number_lists VALUES (80, 1, 'Local'), (81, NULL, 'Tollfree'), (82, NULL, 'Only there')`,
		`INSERT INTO number_list_entries VALUES (1, 80, '+1236338'), (2, 81, '+1800')`,
		`INSERT INTO routing_grants VALUES (1, 1, 'trunk', 90), (2, 1, 'rule', 95)`,
		`INSERT INTO classes_of_service (id, tenant_id, key, name, toll_allow, tags) VALUES (100, 1, 'sales', 'Sales', 'local,premium', '[]')`,
		`INSERT INTO extension_profiles (id, uuid, tenant_id, name, permissions, call_handling, class_of_service_id, tags) VALUES (110, '6f1c0d2e-8a4b-4c1e-9d3a-000000000110', 1, 'Sales', '{"portal":true}', '{}', 100, '[]'), (111, '6f1c0d2e-8a4b-4c1e-9d3a-000000000111', 1, 'Old lobby', '{"portal":true,"outbound":false,"international":true}', '{}', NULL, NULL)`,
	)
	write(t, filepath.Join(dir, "tenants/1/media/welcome.wav"), "welcome")
	write(t, filepath.Join(dir, "fax/1/"+uExt+"/inbox/f.tif"), "fax")
	write(t, filepath.Join(dir, "vm/default/harbour.example/1001/msg.wav"), "voicemail")
	src := &Service{DB: db, Dir: filepath.Join(dir, "backups"), Roots: roots(dir)}
	e, err := src.RunExport(1, 1, true, false, pass)
	if err != nil || e.Status != "done" {
		t.Fatalf("export: %+v %v", e, err)
	}
	b, err := os.ReadFile(src.ExportPath(e))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// target is the other server: its own key, and rows of its own so every
// id has to move.
func target(t *testing.T) (*Service, string) {
	t.Helper()
	db := openDB(t, "dst")
	dir := t.TempDir()
	run(t, db,
		`INSERT INTO tenant_profiles VALUES (1, 'x', 'Other profile', NULL), (2, 'y', 'Small office', NULL)`,
		`INSERT INTO number_groups VALUES (3, 'Main carrier', NULL)`,
		`INSERT INTO tenants (id, uuid, name, domain) VALUES (1, 'a', 'Existing', 'existing.example'), (2, 'b', 'Second', 'second.example')`,
		`INSERT INTO extensions VALUES (1, 'e1', 1, '100', 'x', NULL), (2, 'e2', 1, '101', 'x', NULL), (3, 'e3', 2, '200', 'x', NULL)`,
		`INSERT INTO dialplans VALUES (1, 'd1', 1, 'theirs', '')`,
		`INSERT INTO destinations VALUES (1, 1, 'extension', '100')`,
		`INSERT INTO gateways (id, tenant_id, gateway_name, username) VALUES (1, 2, 'carrier', 'same'), (2, NULL, 'other', 'same'), (3, NULL, 'carrier', 'same'), (4, 2, 'Theirs', 'same')`,
		`INSERT INTO default_outbound_routes VALUES (1, 2, 'World', 1, NULL, NULL, NULL, NULL), (2, NULL, 'World', 3, NULL, NULL, NULL, NULL)`,
		`INSERT INTO number_lists VALUES (5, NULL, 'Tollfree')`,
	)
	return &Service{DB: db, Dir: filepath.Join(dir, "backups"), Roots: roots(dir)}, dir
}

// A broadcast that was running or scheduled must not call the same people
// from the new server too.
func TestImportPausesBroadcasts(t *testing.T) {
	file := exportFrom(t)
	s, _ := target(t)
	run(t, s.DB, `INSERT INTO broadcast_campaigns VALUES (1, 1, 'theirs', 'running', '')`)
	imp := upload(t, s, file)
	d, err := s.openImport(imp, pass)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if _, err := s.applyImport(s.DB, d, d.preview()); err != nil {
		t.Fatal(err)
	}
	var got []string
	s.DB.Raw(`SELECT c.name || ' ' || c.status || ' ' || r.number FROM broadcast_campaigns c JOIN broadcast_recipients r ON r.campaign_id = c.id ORDER BY c.name`).Scan(&got)
	if want := "[done completed +15550103 now paused +15550101 soon paused +15550102]"; fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
	var theirs string
	s.DB.Raw(`SELECT status FROM broadcast_campaigns WHERE id = 1`).Scan(&theirs)
	if theirs != "running" {
		t.Errorf("another tenant's broadcast is %s", theirs)
	}
}

func upload(t *testing.T, s *Service, file []byte) *models.TenantImport {
	t.Helper()
	imp, err := s.NewImport(1, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	half := len(file) / 2
	if err := s.AppendImport(imp, 0, bytes.NewReader(file[:half])); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendImport(imp, 0, bytes.NewReader(file[half:])); err == nil {
		t.Fatal("a piece at the wrong offset was taken")
	}
	if err := s.AppendImport(imp, int64(half), bytes.NewReader(file[half:])); err != nil {
		t.Fatal(err)
	}
	if imp.Status != "uploaded" {
		t.Fatalf("upload: %+v", imp)
	}
	return imp
}

func TestTenantImportRoundTrip(t *testing.T) {
	models.ShareLoad("here")
	t.Cleanup(func() { models.ShareLoad("") })
	file := exportFrom(t)
	t.Setenv("ENCRYPTION_KEY", "target-server-key")
	t.Setenv("ENCRYPTION_SALT", "target-salt")
	s, dir := target(t)
	imp := upload(t, s, file)

	if _, err := s.PreviewImport(imp, "not the passphrase"); err != ErrWrongPassphrase {
		t.Fatalf("wrong passphrase: %v", err)
	}
	p, err := s.PreviewImport(imp, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !p.OK || p.Domain != "harbour.example" || p.Tables["extensions"] != 1 || p.Files["voicemail"] != 1 || imp.Status != "ready" {
		t.Fatalf("preview: %+v", p)
	}
	var n int64
	s.DB.Table("tenants").Count(&n)
	if n != 2 {
		t.Fatal("the preview changed the database")
	}

	if err := s.StartImport(imp, pass); err != nil {
		t.Fatal(err)
	}
	waitImport(t, s)
	s.DB.First(imp, imp.ID)
	if imp.Status != "done" || imp.TenantID == nil {
		t.Fatalf("import: %+v", imp)
	}
	tid := *imp.TenantID
	if tid != 3 {
		t.Fatalf("new tenant id %d", tid)
	}

	var tenant struct {
		UUID      string
		Domain    string
		ProfileID uint
	}
	s.DB.Table("tenants").Where("id = ?", tid).Scan(&tenant)
	if tenant.Domain != "harbour.example" || tenant.ProfileID != 2 || tenant.UUID == uTenant {
		t.Fatalf("tenant: %+v (profile matched by name, UUID renewed)", tenant)
	}
	// Exported before countries were written down: it worked as in the US.
	if c := models.TenantCountry(s.DB, tid).Code; c != "US" || !strings.Contains(settingsOf(s.DB, tid), `"country":"US"`) {
		t.Fatalf("country: %s, %s", c, settingsOf(s.DB, tid))
	}
	// Its mail server's password, sealed with this server's key now.
	if st := settingsOf(s.DB, tid); !strings.Contains(st, `"smtp_password":"enc:`) || !strings.Contains(models.OpenTenantSettings(st), `"smtp_password":"hunter2"`) {
		t.Fatal("the mail server's password didn't come along sealed")
	}
	var ext struct {
		ID       uint
		UUID     string
		TenantID uint
		Password string
	}
	s.DB.Table("extensions").Where("extension = ?", "1001").Scan(&ext)
	if ext.ID != 4 || ext.TenantID != tid || ext.UUID == uExt || ext.Password == "sip-pass" || models.OpenSecret(ext.Password) != "sip-pass" {
		t.Fatalf("extension: %+v (resealed with this server's key)", ext)
	}
	// A profile's class of service comes along; one from before classes gets
	// the class that allows the same.
	var calls []string
	s.DB.Raw(`SELECT p.name || ':' || c.toll_allow || ':' || (p.permissions LIKE '%outbound%') FROM extension_profiles p JOIN classes_of_service c ON c.id = p.class_of_service_id AND c.tenant_id = p.tenant_id WHERE p.tenant_id = ? ORDER BY p.id`, tid).Scan(&calls)
	if strings.Join(calls, " ") != "Sales:local,premium:0 Old lobby:none:0" {
		t.Fatalf("profiles: %q", calls)
	}
	var settingUUID string
	s.DB.Table("extension_settings").Select("extension_uuid").Scan(&settingUUID)
	if settingUUID != ext.UUID {
		t.Fatalf("extension setting points at %s, not %s", settingUUID, ext.UUID)
	}
	var box struct{ ExtensionID uint }
	s.DB.Table("voicemail_boxes").Scan(&box)
	if box.ExtensionID != ext.ID {
		t.Fatalf("voicemail box → extension %d", box.ExtensionID)
	}
	var dp struct {
		UUID        string
		DialplanXML string `gorm:"column:dialplan_xml"`
	}
	s.DB.Table("dialplans").Where("tenant_id = ?", tid).Scan(&dp)
	var detailUUID string
	s.DB.Table("dialplan_details").Select("dialplan_uuid").Scan(&detailUUID)
	if dp.UUID == uDialpl || detailUUID != dp.UUID || !strings.Contains(dp.DialplanXML, dp.UUID) {
		t.Fatalf("dialplan: %+v, detail %s (UUIDs renewed everywhere)", dp, detailUUID)
	}
	var scopes []struct {
		Scope   string
		ScopeID uint
	}
	s.DB.Table("setting_values").Order("key").Scan(&scopes)
	if len(scopes) != 2 || scopes[0].ScopeID != tid || scopes[1].ScopeID != ext.ID {
		t.Fatalf("settings: %+v", scopes)
	}
	var num struct {
		NumberGroupID uint
		DestinationID uint
	}
	s.DB.Table("system_numbers").Scan(&num)
	var destID uint
	s.DB.Table("destinations").Where("tenant_id = ?", tid).Pluck("id", &destID)
	if num.NumberGroupID != 3 || num.DestinationID != destID || destID == 40 {
		t.Fatalf("number: %+v, destination %d", num, destID)
	}
	var mediaPath string
	var relative int64
	s.DB.Table("media_files").Where("tenant_id = ? AND path = ?", tid, "tenants/3/media/recording/hours.wav").Count(&relative)
	if relative != 1 {
		t.Fatal("a recording's path still names the old tenant's folder")
	}
	s.DB.Table("media_files").Where("tenant_id = ? AND path LIKE ?", tid, "/%").Pluck("path", &mediaPath)
	// The path keeps the source server's folder, with the new tenant id.
	if !strings.Contains(mediaPath, "/tenants/3/media/welcome.wav") {
		t.Fatalf("media path %s", mediaPath)
	}
	var sub struct{ ParentID uint }
	s.DB.Table("ivr_menus").Where("name = ?", "sub").Scan(&sub)
	var mainID uint
	s.DB.Table("ivr_menus").Where("name = ?", "main").Pluck("id", &mainID)
	if sub.ParentID != mainID || mainID == 60 {
		t.Fatalf("IVR parent %d, main %d", sub.ParentID, mainID)
	}

	// Routing rules: the provider's trunks and rules by name, the tenant's
	// own trunk with it, and nothing allowed until this provider allows it.
	var rules []struct {
		Name                                 string
		GatewayID, Gateway2ID, GlobalRouteID uint
		NumberListID                         *uint
	}
	s.DB.Table("default_outbound_routes").Where("tenant_id = ?", tid).Order("id").Scan(&rules)
	var trunk uint
	s.DB.Table("gateways").Where("tenant_id = ?", tid).Pluck("id", &trunk)
	var trunkName string
	s.DB.Table("gateways").Where("tenant_id = ?", tid).Pluck("gateway_name", &trunkName)
	var on []string
	if s.DB.Table("gateways").Where("tenant_id = ?", tid).Pluck("server", &on); len(on) != 1 || on[0] != "here" {
		t.Errorf("the trunk is this server's now, not %q", on)
	}
	if trunkName != "theirs-2" { // the switch knows trunks by name
		t.Errorf("the tenant's trunk is named %q", trunkName)
	}
	if len(rules) != 3 || rules[0].GatewayID != 3 || rules[0].Gateway2ID != trunk || trunk == 0 || rules[1].GlobalRouteID != 2 || rules[2].GatewayID != 0 {
		t.Fatalf("routing rules: %+v, own trunk %d", rules, trunk)
	}
	// Its own list with the numbers, the provider's by name, and one that
	// isn't here as 0: without a list the rule would take every number.
	var list struct{ ID, Entries uint }
	s.DB.Raw(`SELECT id, (SELECT count(*) FROM number_list_entries WHERE list_id = l.id) AS entries FROM number_lists l WHERE tenant_id = ?`, tid).Scan(&list)
	for i, want := range []uint{list.ID, 5, 0} {
		if got := rules[i].NumberListID; got == nil || *got != want || list.Entries != 1 {
			t.Errorf("rule %s has list %v, want %d (own list %+v)", rules[i].Name, got, want, list)
		}
	}
	if s.DB.Table("routing_grants").Count(&n); n != 0 {
		t.Fatalf("%d grants came along", n)
	}
	if !strings.Contains(imp.Preview, "3 routing rules came with it") {
		t.Errorf("no word about the routing rules: %s", imp.Preview)
	}

	// Files under the new tenant id; the domain's folders as they were.
	for p, want := range map[string]string{
		"tenants/3/media/welcome.wav":             "welcome",
		"vm/default/harbour.example/1001/msg.wav": "voicemail",
	} {
		if b, _ := os.ReadFile(filepath.Join(dir, p)); string(b) != want {
			t.Fatalf("%s: %q", p, b)
		}
	}
	// A folder named by a row's UUID follows the row's new UUID.
	if b, _ := os.ReadFile(filepath.Join(dir, "fax/3", ext.UUID, "inbox/f.tif")); string(b) != "fax" {
		t.Fatalf("fax file not under the new UUID %s", ext.UUID)
	}
	if _, err := os.Stat(s.importPath(imp)); !os.IsNotExist(err) {
		t.Fatal("the upload was kept after the import")
	}

	// Again: the domain and the number are in use now.
	imp2 := upload(t, s, file)
	p, err = s.PreviewImport(imp2, pass)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p.Conflicts, "\n")
	if p.OK || !strings.Contains(joined, "The domain harbour.example is already used") || !strings.Contains(joined, "The number +15550100 is already on this server") || imp2.Status != "blocked" {
		t.Fatalf("second import: %+v", p)
	}
	if err := s.StartImport(imp2, pass); err != ErrImportState {
		t.Fatalf("a blocked import started: %v", err)
	}
}

func TestTenantImportWarnings(t *testing.T) {
	file := exportFrom(t)
	s, _ := target(t)
	// No such number group here, and an older schema without a column.
	run(t, s.DB, `DELETE FROM number_groups`, `ALTER TABLE media_files DROP COLUMN path`)
	imp := upload(t, s, file)
	p, err := s.PreviewImport(imp, pass)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p.Warnings, "\n")
	if !p.OK || !strings.Contains(joined, `No number groups named "Main carrier"`) || !strings.Contains(joined, "media_files table has no path") {
		t.Fatalf("warnings: %+v", p)
	}
}

func TestTenantImportNotAnExport(t *testing.T) {
	s, _ := target(t)
	imp := upload(t, s, []byte("hello, this is not an export at all"))
	if _, err := s.PreviewImport(imp, pass); err == nil {
		t.Fatal("previewed a file that isn't an export")
	}
}

func waitImport(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		busy := s.importing
		s.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the import didn't finish")
}

func settingsOf(db *gorm.DB, tenantID uint) string {
	var settings string
	db.Table("tenants").Select("settings").Where("id = ?", tenantID).Scan(&settings)
	return settings
}
