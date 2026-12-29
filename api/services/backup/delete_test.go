package backup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
)

func deleteDB(t *testing.T) (*Service, string) {
	t.Helper()
	s := exportDB(t)
	src := filepath.Dir(s.Dir)
	run(t, s.DB,
		`CREATE TABLE users (id integer primary key, tenant_id integer, role text)`,
		`CREATE TABLE api_keys (id integer primary key, tenant_id integer)`,
		`CREATE TABLE api_idempotencies (id integer primary key, api_key_id integer)`,
		`CREATE TABLE destinations (id integer primary key, tenant_id integer)`,
		`CREATE TABLE system_numbers (id integer primary key, tenant_id integer, destination_id integer, status text, phone_number text, caller_id_name text, description text, deleted_at datetime)`,
		`CREATE TABLE call_recordings (id integer primary key, tenant_id integer, file_path text)`,
		`CREATE TABLE auth_sessions (id integer primary key, tenant_id integer)`,
		`INSERT INTO users VALUES (1, 1, 'tenant_admin'), (2, 2, 'tenant_admin'), (3, 1, 'system_admin')`,
		`INSERT INTO api_keys VALUES (1, 1), (2, 2)`,
		`INSERT INTO api_idempotencies VALUES (1, 1), (2, 2)`,
		`INSERT INTO destinations VALUES (1, 1), (2, 2)`,
		`INSERT INTO system_numbers VALUES (1, 1, 1, 'assigned', '+15550100', 'Harbour', 'front desk', NULL), (2, 2, 2, 'assigned', '+15550101', 'Other', '', NULL), (3, 1, NULL, 'porting', '+15550102', '', '', NULL)`,
	)
	for _, p := range []string{"rec/old.example/a.wav", "rec/other.example/b.wav", "outside.wav"} {
		write(t, filepath.Join(src, p), "x")
	}
	for i, p := range []string{"rec/old.example/a.wav", "rec/other.example/b.wav", "outside.wav", "rec/../outside.wav"} {
		if err := s.DB.Exec(`INSERT INTO call_recordings VALUES (?, 1, ?)`, i+1, src+"/"+p).Error; err != nil {
			t.Fatal(err)
		}
	}
	return s, src
}

func tenant(t *testing.T, s *Service, id uint) models.Tenant {
	t.Helper()
	var out models.Tenant
	if err := s.DB.Select("id", "domain").First(&out, id).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func count(s *Service, table, where string) (n int64) {
	s.DB.Table(table).Where(where).Count(&n)
	return
}

func TestDeleteTenantErasesEverythingOfItsOwn(t *testing.T) {
	s, src := deleteDB(t)
	export, err := s.RunExport(1, 1, false, false, "correct horse battery")
	if err != nil || export.Status != models.BackupDone {
		t.Fatalf("export: %v %+v", err, export)
	}
	one := tenant(t, s, 1)
	p, err := s.PreviewDelete(one)
	if err != nil || p.Numbers != 2 || p.Tables["extensions"] != 1 || p.Tables["users"] != 1 || p.Tables["banned_ips"] != 0 || p.Files != 4 {
		t.Fatalf("preview: %v %+v", err, p)
	}
	d, err := s.DeleteTenant(one)
	if err != nil || len(d.Leftover) != 0 {
		t.Fatalf("delete: %v %+v", err, d)
	}

	// Nothing with its id is left in any table, deleted rows included.
	children, own, err := s.deletePlan()
	if err != nil || len(own) < 10 || len(children) != 3 {
		t.Fatalf("plan: %v, %d tables, %d under them", err, len(own), len(children))
	}
	for _, x := range own {
		if n := count(s, x.table, "tenant_id = 1"); n != 0 {
			t.Errorf("%s: %d rows left", x.table, n)
		}
	}
	for table, want := range map[string]int64{
		"tenants": 1, "extensions": 1, "dialplans": 1, "dialplan_details": 1, "setting_values": 3, "call_records": 1,
		"gateways": 1, "api_keys": 1, "api_idempotencies": 1, "users": 2, "destinations": 1, "tenant_exports": 0,
		// The provider's own stay.
		"banned_ips": 1, "system_numbers": 3, "tenant_profiles": 1,
	} {
		if n := count(s, table, "1 = 1"); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	if count(s, "system_numbers", "id = 1 AND tenant_id IS NULL AND destination_id IS NULL AND status = 'available' AND caller_id_name = ''") != 1 ||
		count(s, "system_numbers", "id = 3 AND tenant_id IS NULL AND status = 'porting'") != 1 ||
		count(s, "system_numbers", "id = 2 AND tenant_id = 2 AND destination_id = 2 AND caller_id_name = 'Other'") != 1 {
		t.Error("numbers not handed back as they should be")
	}
	if count(s, "users", "id = 3 AND tenant_id IS NULL") != 1 {
		t.Error("a system admin went with the tenant")
	}

	for p, want := range map[string]bool{
		"tenants/1": false, "vm/default/harbour.example": false, "rec/harbour.example": false, "fax/1": false,
		"rec/old.example/a.wav": false, "backups/exports/" + export.FileName: false,
		"tenants/2/media/ivr/welcome.wav": true, "vm/default/other.example/2001/msg.wav": true,
		"rec/other.example/b.wav": true, "outside.wav": true,
	} {
		if _, err := os.Stat(filepath.Join(src, p)); (err == nil) != want {
			t.Errorf("%s: there = %v, want %v", p, err == nil, want)
		}
	}
	// What its last calls wrote goes too, but not a new tenant's folder.
	run(t, s.DB, `INSERT INTO call_records VALUES (90, 1, 'late')`)
	late := filepath.Join(src, "rec/harbour.example/late.wav")
	write(t, late, "x")
	if err := s.SweepTenant(one); err != nil || count(s, "call_records", "tenant_id = 1") != 0 {
		t.Errorf("sweep: %v", err)
	}
	if _, err := os.Stat(late); err == nil {
		t.Error("a late recording stays")
	}
	run(t, s.DB, `INSERT INTO tenants (id, domain) VALUES (5, 'harbour.example')`)
	write(t, late, "the new tenant's")
	if err := s.SweepTenant(one); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(late); err != nil {
		t.Error("the sweep took a new tenant's recording")
	}
	if s.SweepTenant(tenant(t, s, 2)) == nil || count(s, "extensions", "tenant_id = 2") != 1 {
		t.Error("swept a live tenant")
	}
	if _, err := s.DeleteTenant(one); !errors.Is(err, ErrNoTenant) {
		t.Errorf("deleting it again: %v", err)
	}
}

func TestDeleteTenantAllOrNothing(t *testing.T) {
	s, src := deleteDB(t)
	run(t, s.DB, `CREATE TRIGGER keep BEFORE DELETE ON gateways BEGIN SELECT RAISE(ABORT, 'still used'); END`)
	if _, err := s.DeleteTenant(tenant(t, s, 1)); err == nil || !strings.HasPrefix(err.Error(), "gateways: ") {
		t.Fatalf("err = %v", err)
	}
	if count(s, "extensions", "tenant_id = 1") != 2 || count(s, "tenants", "id = 1") != 1 || count(s, "system_numbers", "tenant_id = 1 AND status = 'assigned'") != 1 ||
		count(s, "api_idempotencies", "api_key_id = 1") != 1 {
		t.Error("rows went though the deletion failed")
	}
	if _, err := os.Stat(filepath.Join(src, "rec/harbour.example/2026/12/24/call.wav")); err != nil {
		t.Error("files went though the deletion failed")
	}
	if s.Exporting() {
		t.Error("exports stay blocked")
	}
	s.exporting = true
	if _, err := s.DeleteTenant(tenant(t, s, 1)); !errors.Is(err, ErrTenantBusy) {
		t.Errorf("during an export: %v", err)
	}
}

func TestDeleteTenantOddDomain(t *testing.T) {
	for _, domain := range []string{"", "..", "../tenants", "a..b"} {
		s, src := deleteDB(t)
		one := tenant(t, s, 1)
		one.Domain = domain
		d, err := s.DeleteTenant(one)
		if err != nil || len(d.Leftover) != 1 {
			t.Fatalf("%q: %v %+v", domain, err, d)
		}
		for _, p := range []string{"rec/other.example/b.wav", "vm/default/other.example/2001/msg.wav", "tenants/2/media/ivr/welcome.wav"} {
			if _, err := os.Stat(filepath.Join(src, p)); err != nil {
				t.Errorf("%q: %s went", domain, p)
			}
		}
		if db, err := s.DB.DB(); err == nil {
			db.Close() // the next one starts from an empty database
		}
	}
}
