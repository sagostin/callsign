package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"callsign/models"
	"callsign/services/peer"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Deleting a tenant erases what an export with everything in it would
// take, and the live state exports leave out: every row with its
// tenant_id, the rows under those, and its folders. A table added later is
// erased too, unless it's listed in deleteKeeps.

// ErrTenantBusy: an export or import is running, which reads or writes the
// same rows and files.
var ErrTenantBusy = errors.New("an export or import is running")

// The provider's own rows that only point at the tenant. They stay, and
// stop pointing at it. Each ? is the tenant's id.
var deleteKeeps = []struct{ table, set, where string }{
	{"system_numbers", "destination_id = NULL", "destination_id IN (SELECT id FROM destinations WHERE tenant_id = ?)"},
	{"system_numbers", "status = 'available'", "status = 'assigned' AND tenant_id = ?"},
	{"system_numbers", "tenant_id = NULL, caller_id_name = '', description = ''", "tenant_id = ?"},
	{"messaging_numbers", "tenant_id = NULL, extension_id = NULL, friendly_name = '', description = ''", "tenant_id = ?"},
	{"banned_ips", "tenant_id = NULL", "tenant_id = ?"},
	{"tenant_imports", "tenant_id = NULL", "tenant_id = ?"},
	{"users", "tenant_id = NULL", "role = 'system_admin' AND tenant_id = ?"},
}

// More rows under a tenant's own, which an export leaves out.
var deleteChildren = []struct{ table, where string }{
	{"mfa_recovery_codes", "user_id IN (SELECT id FROM users WHERE tenant_id = ?) OR extension_id IN (SELECT id FROM extensions WHERE tenant_id = ?)"},
	{"password_reset_tokens", "user_id IN (SELECT id FROM users WHERE tenant_id = ?)"},
	{"user_identities", "user_id IN (SELECT id FROM users WHERE tenant_id = ?) OR provider_id IN (SELECT id FROM identity_providers WHERE tenant_id = ?)"},
	{"sso_sign_ins", "user_id IN (SELECT id FROM users WHERE tenant_id = ?) OR provider_id IN (SELECT id FROM identity_providers WHERE tenant_id = ?)"},
	{"api_idempotencies", "api_key_id IN (SELECT id FROM api_keys WHERE tenant_id = ?)"},
	{"message_status_pendings", "connector_id IN (SELECT id FROM connectors WHERE tenant_id = ?)"},
}

// Deletion is what deleting a tenant erases, or erased.
type Deletion struct {
	Tables    map[string]int64 `json:"tables"` // rows per table; the preview leaves out rows deleted before
	Numbers   int64            `json:"numbers"`
	Files     int              `json:"files"`
	FileBytes int64            `json:"file_bytes"`
	// Leftover says what couldn't be erased once the rows were gone.
	Leftover []string `json:"leftover,omitempty"`
}

// deletePlan lists the tables to erase: the children first, as they're
// found through their parents, then every table with a tenant_id.
func (s *Service) deletePlan() (children, own []exportTable, err error) {
	names, err := s.DB.Migrator().GetTables()
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	add := func(table, where string) {
		if have[table] {
			children = append(children, exportTable{table, where, strings.Count(where, "?")})
		}
	}
	for _, c := range deleteChildren {
		add(c.table, c.where)
	}
	for _, c := range exportChildren {
		if c.table != "tenants" {
			add(c.table, c.where)
		}
	}
	for _, n := range names {
		if s.DB.Migrator().HasColumn(n, "tenant_id") {
			own = append(own, exportTable{n, "tenant_id = ?", 1})
		}
	}
	return children, own, nil
}

func keeps(table string) bool {
	for _, k := range deleteKeeps {
		if k.table == table && table != "users" {
			return true
		}
	}
	return false
}

// PreviewDelete counts what deleting a tenant would erase.
func (s *Service) PreviewDelete(t models.Tenant) (*Deletion, error) {
	children, own, err := s.deletePlan()
	if err != nil {
		return nil, err
	}
	d := &Deletion{Tables: map[string]int64{}}
	for _, x := range append(children, own...) {
		if keeps(x.table) {
			continue
		}
		q := s.DB.Table(x.table).Where("("+x.where+")", x.args(t.ID)...)
		if s.DB.Migrator().HasColumn(x.table, "deleted_at") {
			q = q.Where("deleted_at IS NULL")
		}
		if x.table == "users" {
			q = q.Where("role <> 'system_admin'")
		}
		var n int64
		if err := q.Count(&n).Error; err != nil {
			return nil, fmt.Errorf("%s: %w", x.table, err)
		}
		if n > 0 {
			d.Tables[x.table] = n
		}
	}
	if s.DB.Migrator().HasTable("system_numbers") {
		if err := s.DB.Table("system_numbers").Where("tenant_id = ? AND deleted_at IS NULL", t.ID).Count(&d.Numbers).Error; err != nil {
			return nil, err
		}
	}
	dirs, _ := s.tenantDirs(t)
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				if i, err := e.Info(); err == nil {
					d.Files++
					d.FileBytes += i.Size()
				}
			}
			return nil
		})
	}
	return d, nil
}

// tenantDirs are the tenant's folders, and whether its domain can't be a
// folder name (so nothing under it is touched).
func (s *Service) tenantDirs(t models.Tenant) (dirs []string, badDomain bool) {
	badDomain = !safeDomain.MatchString(t.Domain) || strings.Contains(t.Domain, "..")
	for _, r := range tenantRoots(s.Roots, t, true, true) {
		if badDomain && (r.Name == "voicemail" || r.Name == "recordings") {
			continue
		}
		dirs = append(dirs, r.Path)
	}
	return dirs, badDomain
}

// DeleteTenant erases a tenant for good. Either all its rows go or, with an
// error, nothing does. Its files go once its rows have: Leftover names any
// that couldn't be. Sessions are left for the caller to end.
func (s *Service) DeleteTenant(t models.Tenant) (*Deletion, error) {
	if t.ID == 0 {
		return nil, ErrNoTenant
	}
	s.mu.Lock()
	if s.exporting || s.importing {
		s.mu.Unlock()
		return nil, ErrTenantBusy
	}
	// Neither may start while this runs.
	s.exporting, s.importing = true, true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.exporting, s.importing = false, false
		s.mu.Unlock()
	}()

	children, own, err := s.deletePlan()
	if err != nil {
		return nil, err
	}
	stray, err := s.strayFiles(t)
	if err != nil {
		return nil, err
	}
	var exports []models.TenantExport
	if s.DB.Migrator().HasTable(&models.TenantExport{}) {
		if err := s.DB.Where("tenant_id = ?", t.ID).Find(&exports).Error; err != nil {
			return nil, err
		}
	}

	d := &Deletion{Tables: map[string]int64{}}
	// Failures are expected below (a row another one still needs), so they
	// aren't logged one by one.
	quiet := s.DB.Session(&gorm.Session{Logger: logger.Discard})
	err = quiet.Transaction(func(tx *gorm.DB) error {
		var held []uint
		if err := tx.Table("tenants").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", t.ID).Pluck("id", &held).Error; err != nil {
			return err
		}
		if len(held) == 0 {
			return ErrNoTenant
		}
		erase := func(x exportTable) error {
			r := tx.Exec(`DELETE FROM "`+x.table+`" WHERE `+x.where, x.args(t.ID)...)
			if r.Error == nil && r.RowsAffected > 0 {
				d.Tables[x.table] += r.RowsAffected
			}
			return r.Error
		}
		for _, k := range deleteKeeps {
			if !tx.Migrator().HasTable(k.table) {
				continue
			}
			if err := tx.Exec(`UPDATE "`+k.table+`" SET `+k.set+` WHERE `+k.where, t.ID).Error; err != nil {
				return fmt.Errorf("%s: %w", k.table, err)
			}
		}
		for _, x := range children {
			if err := erase(x); err != nil {
				return fmt.Errorf("%s: %w", x.table, err)
			}
		}
		// A row can't go before the ones that point at it. Rather than
		// keep the tables in order by hand, go round until all are done.
		for left := own; len(left) > 0; {
			var later []exportTable
			var last error
			for _, x := range left {
				if x.table == "auth_sessions" {
					continue // ended, then removed, by the caller
				}
				if err := tx.SavePoint("erase").Error; err != nil {
					return err
				}
				if err := erase(x); err != nil {
					if rb := tx.RollbackTo("erase").Error; rb != nil {
						return rb
					}
					later, last = append(later, x), fmt.Errorf("%s: %w", x.table, err)
				}
			}
			if len(later) == len(left) {
				return last
			}
			left = later
		}
		return erase(exportTable{"tenants", "id = ?", 1})
	})
	if err != nil {
		return nil, err
	}

	// The rows are gone: from here on, what fails is reported, not undone.
	fail := func(what string, err error) {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			d.Leftover = append(d.Leftover, what+": "+err.Error())
		}
	}
	dirs, badDomain := s.tenantDirs(t)
	for _, dir := range dirs {
		fail(dir, os.RemoveAll(dir))
	}
	if badDomain {
		d.Leftover = append(d.Leftover, fmt.Sprintf("the recordings and voicemail folders of %q: not a folder name", t.Domain))
	}
	for _, p := range stray {
		fail(p, os.Remove(p))
	}
	for i := range exports {
		if p := s.ExportPath(&exports[i]); p != "" {
			fail(p, os.Remove(p))
		}
	}
	return d, nil
}

// SweepTenant erases what a deleted tenant's last calls wrote as they were
// ended. Its folders are left once another tenant has the domain.
func (s *Service) SweepTenant(t models.Tenant) error {
	var there int64
	if err := s.DB.Table("tenants").Where("id = ?", t.ID).Count(&there).Error; err != nil {
		return err
	}
	if t.ID == 0 || there > 0 {
		return fmt.Errorf("tenant %d isn't deleted", t.ID)
	}
	_, own, err := s.deletePlan()
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range own {
		if keeps(x.table) || x.table == "users" {
			continue
		}
		errs = append(errs, s.DB.Exec(`DELETE FROM "`+x.table+`" WHERE tenant_id = ?`, t.ID).Error)
	}
	var taken int64
	if err := s.DB.Table("tenants").Where("domain = ?", t.Domain).Count(&taken).Error; err != nil || taken > 0 {
		return errors.Join(append(errs, err)...)
	}
	dirs, _ := s.tenantDirs(t)
	for _, dir := range dirs {
		errs = append(errs, os.RemoveAll(dir))
	}
	return errors.Join(errs...)
}

// TenantFolders are where a tenant's files are on this server, by the folders
// a backup takes: its own folders, and what it has under an earlier domain.
func (s *Service) TenantFolders(t models.Tenant) ([]peer.Root, error) {
	if t.ID == 0 {
		return nil, ErrNoTenant
	}
	if !safeDomain.MatchString(t.Domain) || strings.Contains(t.Domain, "..") {
		return nil, fmt.Errorf("its files can't be told from others': %q isn't a folder name", t.Domain)
	}
	stray, err := s.strayFiles(t)
	if err != nil {
		return nil, err
	}
	own := map[string]string{}
	for _, r := range tenantRoots(s.Roots, t, true, true) {
		own[r.Name] = r.Path
	}
	var out []peer.Root
	for _, r := range s.Roots {
		dir, ok := own[r.Name]
		if !ok {
			continue
		}
		f := peer.Root{Name: r.Name, Path: r.Path}
		for _, p := range append([]string{dir}, stray...) {
			if rel, err := filepath.Rel(r.Path, p); err == nil && rel != "." && filepath.IsLocal(rel) {
				f.Under = append(f.Under, filepath.ToSlash(rel))
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// strayFiles are the tenant's recordings and voicemail outside its folders:
// those kept under a domain it had before.
func (s *Service) strayFiles(t models.Tenant) ([]string, error) {
	var out []string
	for _, r := range s.Roots {
		table, sub := "", ""
		switch r.Name {
		case "recordings":
			table = "call_recordings"
		case "voicemail":
			table, sub = "voicemail_messages", "default"
		}
		if table == "" || !s.DB.Migrator().HasColumn(table, "file_path") {
			continue
		}
		var paths []string
		if err := s.DB.Table(table).Where("tenant_id = ? AND file_path <> ''", t.ID).Pluck("file_path", &paths).Error; err != nil {
			return nil, err
		}
		root := filepath.Join(r.Path, sub)
		others := map[string]bool{}
		for _, p := range paths {
			rel, err := filepath.Rel(root, filepath.Clean(p))
			if err != nil || !filepath.IsLocal(rel) {
				continue
			}
			domain, rest, ok := strings.Cut(rel, string(filepath.Separator))
			if !ok || rest == "" || domain == t.Domain {
				continue
			}
			// Never a file in another tenant's folder.
			theirs, known := others[domain]
			if !known {
				var n int64
				if err := s.DB.Table("tenants").Where("domain = ? AND id <> ?", domain, t.ID).Count(&n).Error; err != nil {
					return nil, err
				}
				theirs = n > 0
				others[domain] = theirs
			}
			if !theirs {
				out = append(out, filepath.Join(root, rel))
			}
		}
	}
	return out, nil
}
