package backup

import (
	"archive/tar"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"callsign/models"

	"filippo.io/age"
	"github.com/klauspost/compress/zstd"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// A tenant export is one tenant's data as an archive, for moving it to
// another server or keeping a copy before a big change:
//
//   - db/<table>.json: the tenant's rows of each table, as a JSON array of
//     objects (column → value), so import can remap ids and read them into
//     a newer schema. Soft-deleted rows are left out.
//   - files/<root>/…: the tenant's own folder of each root.
//   - manifest.json, last, with every entry's checksum.
//
// Credentials sealed with this server's ENCRYPTION_KEY are opened, so
// the other server can seal them with its own; the manifest lists those
// columns. That's why the whole archive is always encrypted, with age to
// a passphrase the admin chooses.

// ExportFormat is the version of the export layout.
const ExportFormat = 1

// ExportTTL is how long an export stays on the server.
var ExportTTL = 72 * time.Hour

// ScryptWorkFactor is age's passphrase cost (2^n); tests lower it.
var ScryptWorkFactor = 18

// MinPassphrase is the shortest passphrase an export takes.
const MinPassphrase = 12

// ErrNoTenant: no tenant with that id.
var ErrNoTenant = errors.New("no such tenant")

// ErrExportBusy: an export is already running.
var ErrExportBusy = errors.New("an export is already running")

// Tables with a tenant_id that aren't exported: live state that's
// rebuilt, queues of work in flight, and the export bookkeeping.
var exportSkip = map[string]bool{
	"banned_ips": true, "client_registrations": true, "extension_presences": true,
	"event_outboxes": true, "event_deliveries": true, "message_queue_items": true,
	"media_transcode_jobs": true, "fax_prepareds": true, "fax_pair_states": true,
	"fax_number_healths": true, "conference_sessions": true, "conference_participants": true,
	"call_requests": true, "outside_calls": true, "ai_jobs": true, "speech_usage": true, "spoken_by_provider": true, "last_callers": true, "live_streams": true,
	"routing_grants": true, "emergency_routes": true, // the provider's trunks, on each server
	"push_subscriptions": true,                         // tied to this server's key and sign-ins
	"tenant_exports":     true, "tenant_imports": true, // the exports and imports themselves
	"tenant_moves": true, "tenant_copies": true, "server_alerts": true, // between this install's servers
}

// Tables with a tenant_id that are history, exported only when asked.
var exportHistory = map[string]bool{
	"alerts": true, "audit_logs": true, "call_events": true, "call_limit_hits": true, "call_notes": true, "call_records": true, "call_recordings": true,
	"chat_messages": true, "chat_attachments": true, "chat_thread_reads": true, "chat_threads": true,
	"conversations": true, "messages": true, "message_events": true, "message_media": true,
	"fax_jobs": true, "fax_attempts": true, "fax_deliveries": true, "voicemail_messages": true,
	"missed_call_records": true, "transcriptions": true, "transcript_summaries": true,
	"queue_callbacks": true, "queue_visits": true, "call_surveys": true, "wakeup_calls": true, "on_call_alerts": true, "voicemail_emails": true,
}

// Tables without a tenant_id that belong to a tenant through a parent row.
// Each ? is the tenant's id.
var exportChildren = []struct {
	table, where string
	history      bool
}{
	{"tenants", "id = ?", false},
	{"dialplan_details", "dialplan_uuid IN (SELECT uuid FROM dialplans WHERE tenant_id = ?)", false},
	{"extension_settings", "extension_uuid IN (SELECT uuid FROM extensions WHERE tenant_id = ?)", false},
	{"chat_queue_agents", "queue_id IN (SELECT id FROM chat_queues WHERE tenant_id = ?)", false},
	{"chat_room_members", "room_id IN (SELECT id FROM chat_rooms WHERE tenant_id = ?)", false},
	{"number_list_entries", "list_id IN (SELECT id FROM number_lists WHERE tenant_id = ?)", false},
	{"device_lines", "device_id IN (SELECT id FROM devices WHERE tenant_id = ?)", false},
	{"setting_values", "(scope = 'tenant' AND scope_id = ?) OR (scope = 'extension' AND scope_id IN (SELECT id FROM extensions WHERE tenant_id = ?))", false},
	{"module_states", "scope = 'tenant' AND scope_id = ?", false},
	{"chat_read_receipts", "message_id IN (SELECT id FROM chat_messages WHERE tenant_id = ?)", true},
	{"fax_notification_logs", "fax_job_id IN (SELECT id FROM fax_jobs WHERE tenant_id = ?)", true},
	{"fax_page_results", "fax_job_id IN (SELECT id FROM fax_jobs WHERE tenant_id = ?)", true},
	{"transcription_segments", "transcription_id IN (SELECT id FROM transcriptions WHERE tenant_id = ?)", true},
	{"messaging_connector_logs", "connector_id IN (SELECT id FROM connectors WHERE tenant_id = ?)", true},
}

// TenantInfo is what a tenant export's manifest says about it.
type TenantInfo struct {
	ID         uint                `json:"id"`
	Domain     string              `json:"domain"`
	Name       string              `json:"name"`
	Profile    string              `json:"profile,omitempty"` // its tenant profile's name, matched on import
	History    bool                `json:"history"`
	Recordings bool                `json:"recordings"`
	Tables     map[string]int      `json:"tables"`            // rows per table
	Secrets    map[string][]string `json:"secrets,omitempty"` // columns whose sealed values were opened
	Unreadable int                 `json:"unreadable,omitempty"`
	// SystemRefs names the rows outside the tenant its rows point at
	// (table → id → name), so import can find the same rows on another
	// server: its tenant profile, number groups, shared trunks.
	SystemRefs map[string]map[string]string `json:"system_refs,omitempty"`
}

// tenantRoots are the tenant's own folders in each root.
func tenantRoots(roots []Root, t models.Tenant, history, recordings bool) []Root {
	id := strconv.FormatUint(uint64(t.ID), 10)
	var out []Root
	for _, r := range roots {
		var sub string
		switch r.Name {
		case "voicemail":
			if history {
				sub = filepath.Join("default", t.Domain)
			}
		case "fax":
			if history {
				sub = id
			}
		case "recordings":
			if recordings {
				sub = t.Domain
			}
		case "tenant-audio", "tenant-music":
			sub = id
		}
		if sub != "" {
			out = append(out, Root{Name: r.Name, Path: filepath.Join(r.Path, sub), Recordings: r.Recordings})
		}
	}
	return out
}

var safeDomain = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// ExportDir is where exports are kept.
func (s *Service) ExportDir() string { return filepath.Join(s.Dir, "exports") }

// ExportPath is a finished export's archive on disk.
func (s *Service) ExportPath(e *models.TenantExport) string {
	if e.FileName == "" || strings.ContainsAny(e.FileName, `/\`) {
		return ""
	}
	return filepath.Join(s.ExportDir(), e.FileName)
}

// Exporting reports whether an export is running.
func (s *Service) Exporting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exporting
}

// StartExport begins an export of a tenant in the background.
func (s *Service) StartExport(tenantID, by uint, history, recordings bool, passphrase string) (*models.TenantExport, error) {
	e, t, err := s.beginExport(tenantID, by, history, recordings, passphrase)
	if err != nil {
		return nil, err
	}
	go s.finishExport(e, t, passphrase)
	return e, nil
}

// RunExport exports a tenant and waits for it.
func (s *Service) RunExport(tenantID, by uint, history, recordings bool, passphrase string) (*models.TenantExport, error) {
	e, t, err := s.beginExport(tenantID, by, history, recordings, passphrase)
	if err != nil {
		return nil, err
	}
	s.finishExport(e, t, passphrase)
	return e, nil
}

func (s *Service) beginExport(tenantID, by uint, history, recordings bool, passphrase string) (*models.TenantExport, models.Tenant, error) {
	var t models.Tenant
	if len([]rune(passphrase)) < MinPassphrase {
		return nil, t, fmt.Errorf("the passphrase needs at least %d characters", MinPassphrase)
	}
	if err := s.DB.First(&t, tenantID).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, t, ErrNoTenant
	} else if err != nil {
		return nil, t, err
	}
	if !safeDomain.MatchString(t.Domain) || strings.Contains(t.Domain, "..") {
		return nil, t, fmt.Errorf("the tenant's domain %q can't be used as a folder name", t.Domain)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exporting {
		return nil, t, ErrExportBusy
	}
	e := &models.TenantExport{CreatedAt: s.now(), TenantID: t.ID, CreatedBy: by, Status: models.BackupRunning,
		History: history || recordings, Recordings: recordings}
	if err := s.DB.Create(e).Error; err != nil {
		return nil, t, err
	}
	s.exporting = true
	return e, t, nil
}

func (s *Service) finishExport(e *models.TenantExport, t models.Tenant, passphrase string) {
	defer func() {
		s.mu.Lock()
		s.exporting = false
		s.mu.Unlock()
	}()
	err := s.writeExport(e, t, passphrase)
	now := s.now()
	e.FinishedAt = &now
	if err != nil {
		e.Status, e.Error = models.BackupFailed, err.Error()
		log.WithError(err).WithField("tenant", t.Domain).Warn("tenant export failed")
	} else {
		e.Status = models.BackupDone
	}
	s.DB.Save(e)
	s.PruneExports()
}

func (s *Service) writeExport(e *models.TenantExport, t models.Tenant, passphrase string) (err error) {
	if s.Dir == "" {
		return errors.New("no backup folder (BACKUP_PATH)")
	}
	dir := s.ExportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("export folder: %w", err)
	}
	name := "tenant-" + t.Domain + "-" + e.CreatedAt.Format("20060102-150405") + ".tar.zst.age"
	tmp := filepath.Join(dir, "."+name+".part")
	work, err := os.MkdirTemp(dir, ".work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()

	info := TenantInfo{ID: t.ID, Domain: t.Domain, Name: t.Name, History: e.History, Recordings: e.Recordings,
		Tables: map[string]int{}, Secrets: map[string][]string{}}
	if t.ProfileID != nil {
		var p models.TenantProfile
		if s.DB.First(&p, *t.ProfileID).Error == nil {
			info.Profile = p.Name
		}
	}

	// Each table to a file first: tar needs each entry's size up front.
	tables, err := s.exportTables(e.History)
	if err != nil {
		return err
	}
	var dbFiles []string
	declared := declaredFKs(s.DB)
	exported := map[string]map[uint64]bool{}   // table → ids taken
	referenced := map[string]map[uint64]bool{} // table → ids pointed at
	for _, tb := range tables {
		path := filepath.Join(work, tb.table+".json")
		refs := refsFor(tb.table, declared)
		poly := polyColumns[tb.table]
		seen := func(row map[string]interface{}) {
			if id, ok := toID(row["id"]); ok {
				mark(exported, tb.table, id)
			}
			for c, target := range refs {
				if id, ok := toID(row[c]); ok && id > 0 {
					mark(referenced, target, id)
				}
			}
			for c, p := range poly {
				kind, _ := row[p.by].(string)
				if target := p.tables[kind]; target != "" {
					if id, ok := toID(row[c]); ok && id > 0 {
						mark(referenced, target, id)
					}
				}
			}
		}
		n, secrets, unreadable, err := s.dumpTable(path, tb.table, tb.where, tb.args(t.ID), seen)
		if err != nil {
			return fmt.Errorf("%s: %w", tb.table, err)
		}
		if n == 0 {
			os.Remove(path)
			continue
		}
		info.Tables[tb.table] = n
		if len(secrets) > 0 {
			info.Secrets[tb.table] = secrets
		}
		info.Unreadable += unreadable
		e.Rows += n
		dbFiles = append(dbFiles, tb.table)
	}
	info.SystemRefs = s.systemRefs(referenced, exported)

	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	recipient.SetWorkFactor(ScryptWorkFactor)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	enc, err := age.Encrypt(out, recipient)
	if err != nil {
		return err
	}
	zw, err := zstd.NewWriter(enc)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	host, _ := os.Hostname()
	man := Manifest{Format: ExportFormat, Scope: "tenant:" + t.Domain, CreatedAt: e.CreatedAt.UTC(), Host: host,
		IncludesRecordings: e.Recordings, Tenant: &info}

	for _, tb := range dbFiles {
		if err := addFile(tw, &man, "db/"+tb+".json", filepath.Join(work, tb+".json")); err != nil {
			return err
		}
	}
	for _, r := range tenantRoots(s.Roots, t, e.History, e.Recordings) {
		st, err := os.Stat(r.Path)
		if err != nil || !st.IsDir() {
			continue
		}
		man.Roots = append(man.Roots, r)
		err = filepath.WalkDir(r.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(r.Path, p)
			if err := addFile(tw, &man, "files/"+r.Name+"/"+filepath.ToSlash(rel), p); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			e.FileCount++
			return nil
		})
		if err != nil {
			return err
		}
	}

	mj, _ := json.MarshalIndent(man, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mj)), ModTime: e.CreatedAt}); err != nil {
		return err
	}
	if _, err := tw.Write(mj); err != nil {
		return err
	}
	for _, c := range []io.Closer{tw, zw, enc} {
		if err := c.Close(); err != nil {
			return err
		}
	}
	if err := out.Sync(); err != nil {
		return err
	}
	st, err := out.Stat()
	if err != nil {
		return err
	}
	out.Close()
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		return err
	}
	e.FileName, e.Size = name, st.Size()
	return nil
}

type exportTable struct {
	table, where string
	params       int
}

func (x exportTable) args(id uint) []interface{} {
	a := make([]interface{}, x.params)
	for i := range a {
		a[i] = id
	}
	return a
}

// exportTables lists what to take: every table with a tenant_id (but
// live state, and history unless asked), then the child tables. A table
// added later is taken as configuration unless listed otherwise.
func (s *Service) exportTables(history bool) ([]exportTable, error) {
	names, err := s.DB.Migrator().GetTables()
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []exportTable
	for _, n := range names {
		if exportSkip[n] || (exportHistory[n] && !history) {
			continue
		}
		cols, err := s.DB.Migrator().ColumnTypes(n)
		if err != nil {
			return nil, err
		}
		var tenant, deleted bool
		for _, c := range cols {
			switch c.Name() {
			case "tenant_id":
				tenant = true
			case "deleted_at":
				deleted = true
			}
		}
		if !tenant {
			continue
		}
		w := "tenant_id = ?"
		if deleted {
			w += " AND deleted_at IS NULL"
		}
		out = append(out, exportTable{n, w, 1})
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	for _, c := range exportChildren {
		if !have[c.table] || (c.history && !history) {
			continue
		}
		w := c.where
		if c.table == "tenants" {
			w += " AND deleted_at IS NULL"
		}
		out = append(out, exportTable{c.table, w, strings.Count(c.where, "?")})
	}
	return out, nil
}

// dumpTable writes a table's matching rows as a JSON array, one row per
// line, and returns how many there were, the columns whose sealed values
// it opened and how many of those it couldn't open.
func (s *Service) dumpTable(path, table, where string, args []interface{}, seen func(map[string]interface{})) (n int, secrets []string, unreadable int, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, nil, 0, err
	}
	defer f.Close()
	q := s.DB.Table(table).Where(where, args...)
	if s.DB.Migrator().HasColumn(table, "id") {
		q = q.Order("id")
	}
	rows, err := q.Rows()
	if err != nil {
		return 0, nil, 0, err
	}
	defer rows.Close()
	w := bufio.NewWriter(f)
	w.WriteString("[")
	opened := map[string]bool{}
	for rows.Next() {
		row := map[string]interface{}{}
		if err := s.DB.ScanRows(rows, &row); err != nil {
			return 0, nil, 0, err
		}
		for k, v := range row {
			if b, ok := v.([]byte); ok && utf8.Valid(b) {
				v = string(b)
				row[k] = v
			}
			if str, ok := v.(string); ok && strings.HasPrefix(str, "enc:") {
				plain := models.OpenSecret(str)
				if plain == "" {
					unreadable++
				}
				row[k] = plain
				opened[k] = true
			} else if ok && table == "tenants" && k == "settings" {
				row[k] = models.OpenTenantSettings(str)
			}
		}
		if seen != nil {
			seen(row)
		}
		line, err := json.Marshal(row)
		if err != nil {
			return 0, nil, 0, err
		}
		if n > 0 {
			w.WriteString(",")
		}
		w.WriteString("\n")
		w.Write(line)
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, nil, 0, err
	}
	w.WriteString("\n]\n")
	if err := w.Flush(); err != nil {
		return 0, nil, 0, err
	}
	for k := range opened {
		secrets = append(secrets, k)
	}
	sort.Strings(secrets)
	return n, secrets, unreadable, f.Close()
}

// systemRefs names each row pointed at that isn't in the export, by its
// table's key column, so import can match it on another server.
func (s *Service) systemRefs(referenced, exported map[string]map[uint64]bool) map[string]map[string]string {
	out := map[string]map[string]string{}
	for table, ids := range referenced {
		if table == "tenants" || !s.DB.Migrator().HasTable(table) {
			continue
		}
		key := systemKey(s.DB, table)
		if key == "" {
			continue
		}
		for id := range ids {
			if exported[table][id] {
				continue
			}
			var name string
			if s.DB.Table(table).Where("id = ?", id).Limit(1).Pluck(key, &name).Error != nil || name == "" {
				continue
			}
			if out[table] == nil {
				out[table] = map[string]string{}
			}
			out[table][strconv.FormatUint(id, 10)] = name
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mark(m map[string]map[uint64]bool, table string, id uint64) {
	if m[table] == nil {
		m[table] = map[uint64]bool{}
	}
	m[table][id] = true
}

// toID reads an id column's value, however the driver or JSON gave it.
func toID(v interface{}) (uint64, bool) {
	switch x := v.(type) {
	case int64:
		return uint64(x), x >= 0
	case int32:
		return uint64(x), x >= 0
	case int:
		return uint64(x), x >= 0
	case uint64:
		return x, true
	case uint:
		return uint64(x), true
	case float64:
		return uint64(x), x >= 0 && x == float64(uint64(x))
	case json.Number:
		n, err := strconv.ParseUint(string(x), 10, 64)
		return n, err == nil
	case string:
		n, err := strconv.ParseUint(x, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// DeleteExport removes an export's archive and row.
func (s *Service) DeleteExport(e *models.TenantExport) error {
	if p := s.ExportPath(e); p != "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return s.DB.Delete(e).Error
}

// PruneExports removes exports older than ExportTTL.
func (s *Service) PruneExports() {
	var old []models.TenantExport
	models.OnThisServer(s.DB).Where("status <> ? AND created_at < ?", models.BackupRunning, s.now().Add(-ExportTTL)).Find(&old)
	for i := range old {
		if err := s.DeleteExport(&old[i]); err != nil {
			log.WithError(err).Warn("tenant export: couldn't remove an old export")
		}
	}
}

func (s *Service) recoverExports() {
	models.OnThisServer(s.DB).Model(&models.TenantExport{}).Where("status = ?", models.BackupRunning).
		Updates(map[string]interface{}{"status": models.BackupFailed, "error": "didn't finish: the API restarted while it ran", "finished_at": s.now()})
	for _, pat := range []string{".tenant-*", ".work-*"} {
		matches, _ := filepath.Glob(filepath.Join(s.ExportDir(), pat))
		for _, m := range matches {
			os.RemoveAll(m)
		}
	}
}

// ExportToken signs a download link for an export, under a key of its
// own, so a backup's link never opens an export with the same id.
func ExportToken(secret string, id uint, expires time.Time) string {
	payload := fmt.Sprintf("%d.%d", id, expires.Unix())
	return payload + "." + signFor("callsign-tenant-export:", secret, payload)
}

// ParseExportToken returns the export a link names, if valid.
func ParseExportToken(secret, token string, now time.Time) (uint, bool) {
	return parseSigned("callsign-tenant-export:", secret, token, now)
}
