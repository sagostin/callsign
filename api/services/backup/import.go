package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	"filippo.io/age"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Importing a tenant export creates the tenant on this server:
//
//  1. The file is uploaded in pieces (it can be larger than a request).
//  2. Preview opens it with the passphrase, checks every entry against the
//     manifest, refuses what's already in use here (the domain, numbers,
//     user names, phones' MAC addresses: any unique value outside a
//     tenant), and runs the whole import in a transaction it rolls back,
//     so it hits every problem the import would.
//  3. Import does the same and commits, then writes the files.
//
// Every row gets a new id, and every reference to one is renumbered:
// the database's foreign keys, the columns refs.go lists, and the
// destinations that are stored by id (destinations.go). References
// to rows outside the tenant (its tenant profile, a shared trunk) are
// matched by name; one with no match here is cleared, with a warning.
// Every UUID is renewed wherever it appears, JSON included, and paths
// with the tenant's id in them follow the new id. Sealed credentials are
// sealed with this server's key.

// ImportTTL is how long an uploaded file is kept.
var ImportTTL = 24 * time.Hour

// MaxImportSize is the largest file taken.
const MaxImportSize = 1 << 40

// Import errors.
var (
	ErrWrongPassphrase = errors.New("that passphrase doesn't open this file")
	ErrImportState     = errors.New("that import can't do that now")
)

// ImportPreview is what an import will create, or why it can't.
type ImportPreview struct {
	Domain     string         `json:"domain"`
	Name       string         `json:"name"`
	Profile    string         `json:"profile,omitempty"`
	ExportedAt time.Time      `json:"exported_at"`
	Host       string         `json:"host"`
	History    bool           `json:"history"`
	Recordings bool           `json:"recordings"`
	Tables     map[string]int `json:"tables"` // rows created per table
	Rows       int            `json:"rows"`
	Files      map[string]int `json:"files"`
	FileBytes  int64          `json:"file_bytes"`
	Conflicts  []string       `json:"conflicts"` // what blocks the import
	Warnings   []string       `json:"warnings"`
	OK         bool           `json:"ok"`
}

// ImportDir is where uploads are kept while they're imported.
func (s *Service) ImportDir() string { return filepath.Join(s.Dir, "imports") }

func (s *Service) importPath(imp *models.TenantImport) string {
	if imp.FileName == "" || strings.ContainsAny(imp.FileName, `/\`) {
		return ""
	}
	return filepath.Join(s.ImportDir(), imp.FileName)
}

// NewImport starts an upload of size bytes.
func (s *Service) NewImport(by uint, size int64) (*models.TenantImport, error) {
	if s.Dir == "" {
		return nil, errors.New("no backup folder (BACKUP_PATH)")
	}
	if size <= 0 || size > MaxImportSize {
		return nil, errors.New("that file size isn't one an export can have")
	}
	if err := os.MkdirAll(s.ImportDir(), 0o700); err != nil {
		return nil, err
	}
	if free := FreeBytes(s.ImportDir()); free >= 0 && free < size {
		return nil, fmt.Errorf("not enough space: the file needs %d bytes and %d are free", size, free)
	}
	imp := &models.TenantImport{CreatedAt: s.now(), CreatedBy: by, Status: "uploading", Size: size}
	if err := s.DB.Create(imp).Error; err != nil {
		return nil, err
	}
	imp.FileName = fmt.Sprintf("import-%d-%s.age", imp.ID, imp.CreatedAt.Format("20060102-150405"))
	f, err := os.OpenFile(s.importPath(imp), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.DB.Delete(imp)
		return nil, err
	}
	f.Close()
	return imp, s.DB.Save(imp).Error
}

// AppendImport adds the piece of the upload that starts at offset.
func (s *Service) AppendImport(imp *models.TenantImport, offset int64, r io.Reader) error {
	if imp.Status != "uploading" {
		return ErrImportState
	}
	if offset != imp.Received {
		return fmt.Errorf("expected the piece at %d, not %d", imp.Received, offset)
	}
	f, err := os.OpenFile(s.importPath(imp), os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Truncate(offset); err != nil {
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, imp.Size-offset+1))
	if err != nil {
		return err
	}
	if offset+n > imp.Size {
		return errors.New("the upload is larger than announced")
	}
	if err := f.Close(); err != nil {
		return err
	}
	imp.Received = offset + n
	if imp.Received == imp.Size {
		imp.Status = "uploaded"
	}
	return s.DB.Save(imp).Error
}

// importData is an opened export: its manifest, and its tables written
// to a work folder (they hold credentials in the clear: removed after).
type importData struct {
	man   Manifest
	work  string
	files map[string]int
	bytes int64
	uuids map[string]string // old → new, once applied
}

func (d *importData) close() { os.RemoveAll(d.work) }

// openImport decrypts the file, checks every entry against the manifest
// and writes the tables to a work folder.
func (s *Service) openImport(imp *models.TenantImport, passphrase string) (*importData, error) {
	path := s.importPath(imp)
	if path == "" || imp.Received != imp.Size {
		return nil, ErrImportState
	}
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	work, err := os.MkdirTemp(s.ImportDir(), ".work-")
	if err != nil {
		return nil, err
	}
	d := &importData{work: work, files: map[string]int{}}
	sums := map[string]string{}
	var manifest []byte
	err = eachEntry(path, []age.Identity{id}, func(h *tar.Header, r io.Reader) error {
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected entry %q", h.Name)
		}
		if h.Name == "manifest.json" {
			b, err := io.ReadAll(io.LimitReader(r, 64<<20))
			manifest = b
			return err
		}
		if !safeName(h.Name) {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		hash := sha256.New()
		var dst io.Writer = hash
		switch {
		case strings.HasPrefix(h.Name, "db/") && strings.HasSuffix(h.Name, ".json") && !strings.Contains(h.Name[3:], "/"):
			f, err := os.OpenFile(filepath.Join(work, h.Name[3:]), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			defer f.Close()
			dst = io.MultiWriter(hash, f)
		case strings.HasPrefix(h.Name, "files/"):
			parts := strings.SplitN(h.Name, "/", 3)
			if len(parts) < 3 {
				return fmt.Errorf("unexpected entry %q", h.Name)
			}
			d.files[parts[1]]++
			d.bytes += h.Size
		default:
			return fmt.Errorf("unexpected entry %q", h.Name)
		}
		if _, err := io.Copy(dst, r); err != nil {
			return err
		}
		sums[h.Name] = hex.EncodeToString(hash.Sum(nil))
		return nil
	})
	if err != nil {
		d.close()
		var nomatch *age.NoIdentityMatchError
		if errors.As(err, &nomatch) {
			return nil, ErrWrongPassphrase
		}
		return nil, err
	}
	if err := json.Unmarshal(manifest, &d.man); err != nil || d.man.Tenant == nil || !strings.HasPrefix(d.man.Scope, "tenant:") {
		d.close()
		return nil, errors.New("this isn't a tenant export (no tenant manifest)")
	}
	if d.man.Format > ExportFormat {
		d.close()
		return nil, fmt.Errorf("this export is format %d; this server reads up to %d: update CallSign first", d.man.Format, ExportFormat)
	}
	listed := map[string]bool{}
	for _, f := range d.man.Files {
		listed[f.Path] = true
		if sums[f.Path] != f.SHA256 {
			d.close()
			return nil, fmt.Errorf("%s is missing or damaged", f.Path)
		}
	}
	for name := range sums {
		if !listed[name] {
			d.close()
			return nil, fmt.Errorf("%s isn't in the manifest", name)
		}
	}
	return d, nil
}

// PreviewImport says what importing the file would create, or why it
// can't, changing nothing.
func (s *Service) PreviewImport(imp *models.TenantImport, passphrase string) (*ImportPreview, error) {
	if imp.Status != "uploaded" && imp.Status != "ready" && imp.Status != "blocked" {
		return nil, ErrImportState
	}
	d, err := s.openImport(imp, passphrase)
	if err != nil {
		return nil, err
	}
	defer d.close()
	p := d.preview()
	tx := s.DB.Begin()
	_, err = s.applyImport(tx, d, p)
	tx.Rollback()
	if err != nil && len(p.Conflicts) == 0 {
		p.Conflicts = append(p.Conflicts, "The import would fail: "+err.Error())
	}
	p.OK = len(p.Conflicts) == 0
	sort.Strings(p.Warnings)
	pj, _ := json.Marshal(p)
	imp.Preview, imp.Domain, imp.Name = string(pj), p.Domain, p.Name
	imp.Status = map[bool]string{true: "ready", false: "blocked"}[p.OK]
	return p, s.DB.Save(imp).Error
}

func (d *importData) preview() *ImportPreview {
	t := d.man.Tenant
	p := &ImportPreview{Domain: t.Domain, Name: t.Name, Profile: t.Profile, ExportedAt: d.man.CreatedAt, Host: d.man.Host,
		History: t.History, Recordings: t.Recordings, Tables: map[string]int{}, Files: d.files, FileBytes: d.bytes,
		Conflicts: []string{}, Warnings: []string{}}
	// What the export holds; a table this server lacks is taken out when
	// the import runs.
	for table, n := range t.Tables {
		p.Tables[table] = n
		p.Rows += n
	}
	return p
}

// StartImport imports a previewed file in the background.
func (s *Service) StartImport(imp *models.TenantImport, passphrase string) error {
	if imp.Status != "ready" {
		return ErrImportState
	}
	if err := s.checkPassphrase(imp, passphrase); err != nil {
		return err
	}
	s.mu.Lock()
	if s.importing {
		s.mu.Unlock()
		return ErrBusy
	}
	s.importing = true
	s.mu.Unlock()
	imp.Status, imp.Error = "running", ""
	s.DB.Save(imp)
	go s.runImport(imp, passphrase)
	return nil
}

// checkPassphrase reads only the file's header: it says whether the
// passphrase opens it without decrypting the rest.
func (s *Service) checkPassphrase(imp *models.TenantImport, passphrase string) error {
	f, err := os.Open(s.importPath(imp))
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return ErrWrongPassphrase
	}
	if _, err := age.Decrypt(f, id); err != nil {
		return ErrWrongPassphrase
	}
	return nil
}

func (s *Service) runImport(imp *models.TenantImport, passphrase string) {
	defer func() {
		s.mu.Lock()
		s.importing = false
		s.mu.Unlock()
	}()
	d, err := s.openImport(imp, passphrase)
	if err == nil {
		err = s.importNow(imp, d, passphrase)
		d.close()
	}
	now := s.now()
	imp.FinishedAt = &now
	if err != nil {
		imp.Status, imp.Error = "failed", err.Error()
		log.WithError(err).WithField("domain", imp.Domain).Warn("tenant import failed")
	} else {
		imp.Status = "done"
		os.Remove(s.importPath(imp))
	}
	s.DB.Save(imp)
}

func (s *Service) importNow(imp *models.TenantImport, d *importData, passphrase string) error {
	p := d.preview()
	var tenantID uint
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		id, err := s.applyImport(tx, d, p)
		if err == nil && len(p.Conflicts) > 0 {
			err = errors.New(strings.Join(p.Conflicts, "; "))
		}
		tenantID = id
		return err
	})
	if err != nil {
		return err
	}
	imp.TenantID = &tenantID
	s.DB.Save(imp)
	// The files, read from the file again; the tenant exists now, so a
	// failure here says which files didn't arrive.
	if err := s.writeImportFiles(imp, d, tenantID, passphrase); err != nil {
		return fmt.Errorf("the tenant was created, but its files weren't all written: %w", err)
	}
	return nil
}

func (s *Service) writeImportFiles(imp *models.TenantImport, d *importData, tenantID uint, passphrase string) error {
	if len(d.files) == 0 {
		return nil
	}
	sums := map[string]string{}
	for _, f := range d.man.Files {
		sums[f.Path] = f.SHA256
	}
	bases := map[string]string{}
	for _, r := range tenantRoots(s.Roots, models.Tenant{ID: tenantID, Domain: d.man.Tenant.Domain}, true, true) {
		bases[r.Name] = r.Path
	}
	id, _ := age.NewScryptIdentity(passphrase)
	return eachEntry(s.importPath(imp), []age.Identity{id}, func(h *tar.Header, r io.Reader) error {
		if !strings.HasPrefix(h.Name, "files/") {
			return nil
		}
		parts := strings.SplitN(h.Name, "/", 3)
		base := bases[parts[1]]
		if base == "" || !safeName(parts[2]) {
			return nil // a folder this server doesn't have
		}
		// Folders named by a row's UUID (a fax box's) follow its new one.
		rel := importValue(parts[2], d.uuids, strings.NewReplacer()).(string)
		dst := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		tmp := dst + ".importing"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, hash), r)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && hex.EncodeToString(hash.Sum(nil)) != sums[h.Name] {
			err = fmt.Errorf("%s changed since the preview", h.Name)
		}
		if err != nil {
			os.Remove(tmp)
			return err
		}
		return os.Rename(tmp, dst)
	})
}

// column is what import needs to know about a column here.
type column struct{ nullable bool }

var uuidPattern = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// applyImport creates the tenant's rows in tx and returns the new
// tenant's id. What blocks it goes in p.Conflicts (and nothing is
// written); what doesn't, in p.Warnings.
func (s *Service) applyImport(tx *gorm.DB, d *importData, p *ImportPreview) (uint, error) {
	info := d.man.Tenant
	warn := map[string]bool{}
	addWarn := func(format string, a ...interface{}) {
		if m := fmt.Sprintf(format, a...); !warn[m] {
			warn[m] = true
			p.Warnings = append(p.Warnings, m)
		}
	}

	// The tables, as they are here.
	rows := map[string][]map[string]interface{}{}
	cols := map[string]map[string]column{}
	var tables []string
	for t := range info.Tables {
		if !tx.Migrator().HasTable(t) {
			addWarn("This server has no %s table: %d rows left out", t, info.Tables[t])
			p.Rows -= p.Tables[t]
			delete(p.Tables, t)
			continue
		}
		ct, err := tx.Migrator().ColumnTypes(t)
		if err != nil {
			return 0, err
		}
		cols[t] = map[string]column{}
		for _, c := range ct {
			n, _ := c.Nullable()
			cols[t][c.Name()] = column{nullable: n}
		}
		list, err := readRows(filepath.Join(d.work, t+".json"))
		if err != nil {
			return 0, fmt.Errorf("%s: %w", t, err)
		}
		var dropped []string
		if len(list) > 0 {
			for c := range list[0] {
				if _, ok := cols[t][c]; !ok {
					dropped = append(dropped, c)
				}
			}
		}
		if len(dropped) > 0 {
			sort.Strings(dropped)
			addWarn("This server's %s table has no %s: left out", t, strings.Join(dropped, ", "))
			for _, r := range list {
				for _, c := range dropped {
					delete(r, c)
				}
			}
		}
		rows[t] = list
		tables = append(tables, t)
	}
	if len(rows["tenants"]) != 1 {
		return 0, errors.New("the export has no tenant row")
	}
	declared := declaredFKs(tx)

	// What's already in use here.
	s.importConflicts(tx, rows, declared, p)
	if len(p.Conflicts) > 0 {
		return 0, nil
	}

	// New ids. None may be one a destination already has as a number.
	dests := newDestinationIDs(rows)
	kept := dests.kept(rows)
	ids := map[string]map[uint64]uint64{}
	for _, t := range tables {
		if _, ok := cols[t]["id"]; !ok || len(rows[t]) == 0 {
			continue
		}
		next, err := allocateIDs(tx, t, len(rows[t]), kept[t])
		if err != nil {
			return 0, fmt.Errorf("%s: %w", t, err)
		}
		ids[t] = map[uint64]uint64{}
		for i, r := range rows[t] {
			if old, ok := toID(r["id"]); ok {
				ids[t][old] = next[i]
			}
		}
	}
	newTenant := ids["tenants"][uint64(info.ID)]
	if newTenant == 0 {
		return 0, errors.New("the tenant row has no id")
	}

	// New UUIDs, and paths with the tenant's id in them.
	uuids := map[string]string{}
	for _, t := range tables {
		for _, r := range rows[t] {
			if u, ok := r["uuid"].(string); ok && uuidPattern.MatchString(u) {
				uuids[strings.ToLower(u)] = uuid.New().String()
			}
		}
	}
	// The source server's folders (from the manifest) and this server's,
	// then the usual layout's, in case a folder had no files.
	oldID, newID := strconv.FormatUint(uint64(info.ID), 10), strconv.FormatUint(newTenant, 10)
	idRoot := map[string]bool{"fax": true, "tenant-audio": true, "tenant-music": true}
	d.uuids = uuids
	var paths []string // old, new, …
	for _, r := range d.man.Roots {
		if idRoot[r.Name] && filepath.Base(r.Path) == oldID {
			paths = append(paths, r.Path+"/", filepath.Join(filepath.Dir(r.Path), newID)+"/")
		}
	}
	for _, r := range s.Roots {
		if idRoot[r.Name] {
			paths = append(paths, filepath.Join(r.Path, oldID)+"/", filepath.Join(r.Path, newID)+"/")
		}
	}
	for _, p := range []string{"/sounds/tenants/", "/sounds/music/tenants/", "/storage/fax/"} {
		paths = append(paths, p+oldID+"/", p+newID+"/")
	}
	pathFix := strings.NewReplacer(paths...)

	// Rows outside the tenant, matched by name.
	system := map[string]map[uint64]uint64{}
	for table, named := range info.SystemRefs {
		key := ""
		if tx.Migrator().HasTable(table) {
			key = systemKey(tx, table)
		}
		system[table] = map[uint64]uint64{}
		for old, name := range named {
			oldID, _ := strconv.ParseUint(old, 10, 64)
			var found []uint64
			if key != "" {
				q := tx.Table(table).Where(key+" = ?", name)
				if tx.Migrator().HasColumn(table, "tenant_id") {
					q = q.Where("tenant_id IS NULL OR tenant_id = 0")
				}
				if tx.Migrator().HasColumn(table, "deleted_at") {
					q = q.Where("deleted_at IS NULL")
				}
				q.Limit(1).Pluck("id", &found)
			}
			if len(found) == 1 {
				system[table][oldID] = found[0]
			} else {
				addWarn("No %s named %q on this server: what pointed at it is cleared", strings.ReplaceAll(table, "_", " "), name)
			}
		}
	}

	// Parents before children, by the foreign keys the database enforces.
	order, deferred := insertOrder(tables, declared)
	type later struct {
		table, col string
		id, value  uint64
	}
	var updates []later
	cleared, silenced := map[string]int{}, map[string]int{}

	for _, t := range order {
		refs := refsFor(t, declared)
		poly := polyColumns[t]
		secrets := map[string]bool{}
		for _, c := range info.Secrets[t] {
			secrets[c] = true
		}
		mapRef := func(r map[string]interface{}, c, target string) {
			v, present := r[c]
			if !present || v == nil {
				return
			}
			old, ok := toID(v)
			if !ok || old == 0 {
				return
			}
			if n, ok := ids[target][old]; ok {
				r[c] = n
			} else if n, ok := system[target][old]; ok {
				r[c] = n
			} else {
				// A rule without its number list would take every number:
				// 0 is a list that's gone, and calls pass the rule over.
				if cols[t][c].nullable && c != "number_list_id" {
					r[c] = nil
				} else {
					r[c] = 0
				}
				cleared[t+"."+c]++
			}
		}
		for _, r := range rows[t] {
			newID := uint64(0)
			if old, ok := toID(r["id"]); ok {
				newID = ids[t][old]
				r["id"] = newID
			}
			for c, target := range refs {
				mapRef(r, c, target)
			}
			for c, pc := range poly {
				kind, _ := r[pc.by].(string)
				if target := pc.tables[kind]; target != "" {
					mapRef(r, c, target)
				}
			}
			dests.renumber(t, r, ids)
			if t == "call_handling_rules" {
				renumberConditions(r, ids)
				renumberGreetings(r, ids)
			}
			renumberSkills(t, r, ids)
			renumberSounds(t, r, ids, func(col string) { silenced[t+"."+col]++ })
			for c := range deferred[t] {
				if v, ok := toID(r[c]); ok && v > 0 {
					updates = append(updates, later{t, c, newID, v})
					r[c] = nil
				}
			}
			// The switch knows trunks by name alone.
			if name, _ := r["gateway_name"].(string); t == "gateways" && name != "" {
				free := name
				for n := 2; ; n++ {
					var taken int64
					if err := tx.Table(t).Where("LOWER(gateway_name) = ?", strings.ToLower(free)).Count(&taken).Error; err != nil {
						return 0, fmt.Errorf("%s: %w", t, err)
					}
					if taken == 0 {
						break
					}
					free = fmt.Sprintf("%s-%d", name, n)
				}
				if free != name {
					addWarn("This server already has a trunk named %q: the tenant's is now %q. Number lists that name it need the new name", name, free)
					r["gateway_name"] = free
				}
			}
			if t == "tenants" || t == "gateways" {
				r["server"] = models.ThisServer() // it lives here now
			}
			// A broadcast under way or waiting to start would call the same
			// people from both servers.
			if st, _ := r["status"].(string); t == "broadcast_campaigns" && (st == "running" || st == "scheduled") {
				r["status"], r["note"] = "paused", "Paused by the import. Start it here once it's stopped on the old server."
			}
			for c, v := range r {
				r[c] = importValue(v, uuids, pathFix)
				if str, ok := r[c].(string); ok && t == "media_files" && c == "path" {
					// Relative to the sound folder, so the fix for paths misses it.
					if rest, ok := strings.CutPrefix(str, "tenants/"+oldID+"/"); ok {
						r[c] = fmt.Sprintf("tenants/%d/%s", newTenant, rest)
					}
				}
				if str, ok := r[c].(string); ok && t == "tenants" && c == "settings" {
					r[c] = models.SealTenantSettings(str)
				}
				if secrets[c] {
					if str, ok := r[c].(string); ok && str != "" {
						r[c] = models.SealSecret(str)
					}
				}
			}
		}
		if len(rows[t]) == 0 {
			continue
		}
		if err := tx.Table(t).CreateInBatches(rows[t], 200).Error; err != nil {
			return 0, fmt.Errorf("%s: %w", t, err)
		}
	}
	for _, u := range updates {
		if err := tx.Table(u.table).Where("id = ?", u.id).Update(u.col, u.value).Error; err != nil {
			return 0, fmt.Errorf("%s: %w", u.table, err)
		}
	}
	// An older server's profiles have switches in place of a class of service.
	if len(rows["extension_profiles"]) > 0 {
		if err := models.AddStandardClasses(tx, uint(newTenant)); err != nil {
			return 0, fmt.Errorf("classes of service: %w", err)
		}
		if err := models.ConvertProfileCalls(tx, uint(newTenant)); err != nil {
			return 0, fmt.Errorf("extension profiles: %w", err)
		}
	}
	// A tenant exported before countries were written down worked as in the
	// US, whatever this server's country is.
	var made models.Tenant
	if err := tx.Select("id", "settings").First(&made, newTenant).Error; err != nil {
		return 0, fmt.Errorf("tenant settings: %w", err)
	}
	if with, err := models.CountrySettings(made.Settings, "US"); err == nil && with != made.Settings {
		if err := tx.Model(&models.Tenant{}).Where("id = ?", newTenant).UpdateColumn("settings", with).Error; err != nil {
			return 0, fmt.Errorf("tenant country: %w", err)
		}
	}
	var keys []string
	for k := range cleared {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		addWarn("%d values of %s pointed at rows that aren't in the export or on this server: cleared", cleared[k], k)
	}
	keys = nil
	for k := range silenced {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sounds := "sounds"
		if silenced[k] == 1 {
			sounds = "sound"
		}
		addWarn("%d %s in %s used a recording, phrase or voice that isn't in the export: cleared", silenced[k], sounds, k)
	}

	if n := len(rows["default_outbound_routes"]); n > 0 {
		addWarn("%d routing rules came with it. Allow the trunks and carrier routes they use under the tenant's Call routing; calls pass those rules over until then", n)
	}

	// Folders named by domain that already have files.
	for _, r := range tenantRoots(s.Roots, models.Tenant{ID: uint(newTenant), Domain: info.Domain}, true, true) {
		if r.Name != "voicemail" && r.Name != "recordings" {
			continue
		}
		if entries, err := os.ReadDir(r.Path); err == nil && len(entries) > 0 && p.Files[r.Name] > 0 {
			addWarn("%s already has files (from an earlier tenant with this domain?): they're kept, and imported files with the same name replace them", r.Path)
		}
	}
	return uint(newTenant), nil
}

// readRows reads a table file, keeping numbers exact.
func readRows(path string) ([]map[string]interface{}, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.UseNumber()
	var rows []map[string]interface{}
	return rows, dec.Decode(&rows)
}

// importValue is a value as it's written here: numbers as numbers, JSON
// as text, UUIDs renewed and tenant paths moved.
func importValue(v interface{}, uuids map[string]string, pathFix *strings.Replacer) interface{} {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case map[string]interface{}, []interface{}:
		b, _ := json.Marshal(x)
		return importValue(string(b), uuids, pathFix)
	case string:
		if len(x) >= 36 && strings.Count(x, "-") >= 4 {
			x = uuidPattern.ReplaceAllStringFunc(x, func(u string) string {
				if n, ok := uuids[strings.ToLower(u)]; ok {
					return n
				}
				return u
			})
		}
		if strings.Contains(x, "/") {
			x = pathFix.Replace(x)
		}
		return x
	}
	return v
}

// allocateIDs takes n new ids for a table, none of them in avoid.
func allocateIDs(tx *gorm.DB, table string, n int, avoid map[uint64]bool) ([]uint64, error) {
	out := make([]uint64, 0, n)
	if tx.Dialector.Name() == "postgres" {
		var seq *string
		tx.Raw("SELECT pg_get_serial_sequence(?, 'id')", table).Scan(&seq)
		if seq != nil && *seq != "" {
			for len(out) < n {
				var next []uint64
				if err := tx.Raw("SELECT nextval(?::regclass) FROM generate_series(1, ?)", *seq, n-len(out)).Scan(&next).Error; err != nil {
					return nil, err
				}
				if len(next) == 0 {
					return nil, errors.New("the sequence gave no ids")
				}
				for _, id := range next {
					if !avoid[id] {
						out = append(out, id)
					}
				}
			}
			return out, nil
		}
	}
	var max *uint64
	tx.Table(table).Select("MAX(id)").Scan(&max)
	id := uint64(0)
	if max != nil {
		id = *max
	}
	for len(out) < n {
		if id++; !avoid[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// insertOrder sorts tables so each comes after the tables its enforced
// foreign keys point at. A key that can't be met that way (a table
// pointing at itself, or a cycle) is written afterwards: deferred.
func insertOrder(tables []string, declared map[string]map[string]string) ([]string, map[string]map[string]bool) {
	in := map[string]bool{}
	for _, t := range tables {
		in[t] = true
	}
	sort.Strings(tables)
	deferred := map[string]map[string]bool{}
	done := map[string]bool{}
	var order []string
	for len(order) < len(tables) {
		progress := false
		for _, t := range tables {
			if done[t] {
				continue
			}
			ready := true
			for c, target := range declared[t] {
				if target == t || !in[target] || done[target] || deferred[t][c] {
					continue
				}
				ready = false
			}
			if ready {
				done[t] = true
				order = append(order, t)
				progress = true
			}
		}
		if !progress { // a cycle: defer one waiting table's keys
			for _, t := range tables {
				if done[t] {
					continue
				}
				for c, target := range declared[t] {
					if in[target] && !done[target] && target != t {
						if deferred[t] == nil {
							deferred[t] = map[string]bool{}
						}
						deferred[t][c] = true
					}
				}
				break
			}
		}
	}
	for t, fks := range declared {
		for c, target := range fks {
			if target == t && in[t] {
				if deferred[t] == nil {
					deferred[t] = map[string]bool{}
				}
				deferred[t][c] = true
			}
		}
	}
	return order, deferred
}

// conflictLabels phrase the common clashes.
var conflictLabels = map[string]string{
	"tenants.domain":                 "The domain %s is already used on this server",
	"system_numbers.phone_number":    "The number %s is already on this server",
	"messaging_numbers.phone_number": "The texting number %s is already on this server",
	"users.username":                 "The user name %s is taken on this server",
	"users.email":                    "The email address %s is taken by a user on this server",
	"devices.mac":                    "A phone with MAC address %s is already on this server",
	"api_keys.prefix":                "The API key %s… is already on this server",
}

// importConflicts finds values the rows would repeat in a unique index
// that isn't per tenant: the domain, numbers, user names, MAC addresses.
// Rows deleted here still count where the index includes them.
func (s *Service) importConflicts(tx *gorm.DB, rows map[string][]map[string]interface{}, declared map[string]map[string]string, p *ImportPreview) {
	tables := make([]string, 0, len(rows))
	for t := range rows {
		tables = append(tables, t)
	}
	sort.Strings(tables)
	for _, t := range tables {
		refs := refsFor(t, declared)
	index:
		for _, ix := range uniqueIndexes(tx, t) {
			for _, c := range ix.columns {
				if c == "id" || c == "tenant_id" || isUUIDColumn(c) || refs[c] != "" || polyColumns[t][c].by != "" {
					continue index
				}
			}
		row:
			for _, r := range rows[t] {
				q := tx.Table(t)
				var vals []string
				for _, c := range ix.columns {
					v := r[c]
					if v == nil || v == "" {
						continue row
					}
					q = q.Where(c+" = ?", importValue(v, nil, strings.NewReplacer()))
					vals = append(vals, fmt.Sprint(v))
				}
				if ix.where != "" {
					q = q.Where(ix.where)
				}
				var n int64
				if q.Count(&n).Error != nil || n == 0 {
					continue
				}
				key := t + "." + strings.Join(ix.columns, ",")
				if label, ok := conflictLabels[key]; ok {
					p.Conflicts = append(p.Conflicts, fmt.Sprintf(label, strings.Join(vals, ", ")))
				} else {
					p.Conflicts = append(p.Conflicts, fmt.Sprintf("%s %s %s is already used on this server", strings.ReplaceAll(t, "_", " "), strings.Join(ix.columns, ", "), strings.Join(vals, ", ")))
				}
			}
		}
	}
}

type uniqueIndex struct {
	columns []string
	where   string
}

var indexColumns = regexp.MustCompile(`\(([^()]*)\)(?:\s+WHERE\s+(.*))?$`)

// uniqueIndexes lists a table's unique indexes (not its primary key).
func uniqueIndexes(tx *gorm.DB, table string) []uniqueIndex {
	var out []uniqueIndex
	switch tx.Dialector.Name() {
	case "postgres":
		var defs []string
		tx.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND tablename = ? AND indexdef LIKE 'CREATE UNIQUE%' AND indexname NOT LIKE '%_pkey'`, table).Scan(&defs)
		for _, d := range defs {
			m := indexColumns.FindStringSubmatch(d)
			if m == nil {
				continue
			}
			var cs []string
			for _, c := range strings.Split(m[1], ",") {
				cs = append(cs, strings.Trim(strings.TrimSpace(c), `"`))
			}
			out = append(out, uniqueIndex{columns: cs, where: m[2]})
		}
	case "sqlite":
		var names []string
		tx.Raw(`SELECT name FROM pragma_index_list(?) WHERE "unique" = 1 AND origin <> 'pk'`, table).Scan(&names)
		for _, n := range names {
			var cs []string
			tx.Raw(`SELECT name FROM pragma_index_info(?) ORDER BY seqno`, n).Scan(&cs)
			if len(cs) > 0 {
				out = append(out, uniqueIndex{columns: cs})
			}
		}
	}
	return out
}

// DeleteImport removes an upload and its row.
func (s *Service) DeleteImport(imp *models.TenantImport) error {
	if p := s.importPath(imp); p != "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return s.DB.Delete(imp).Error
}

// PruneImports removes uploads older than ImportTTL.
func (s *Service) PruneImports() {
	var old []models.TenantImport
	models.OnThisServer(s.DB).Where("status <> ? AND created_at < ?", "running", s.now().Add(-ImportTTL)).Find(&old)
	for i := range old {
		if err := s.DeleteImport(&old[i]); err != nil {
			log.WithError(err).Warn("tenant import: couldn't remove an old upload")
		}
	}
}

func (s *Service) recoverImports() {
	models.OnThisServer(s.DB).Model(&models.TenantImport{}).Where("status = ?", "running").
		Updates(map[string]interface{}{"status": "failed", "error": "didn't finish: the API restarted while it ran. If the tenant was created, its files may be missing", "finished_at": s.now()})
	matches, _ := filepath.Glob(filepath.Join(s.ImportDir(), ".work-*"))
	for _, m := range matches {
		os.RemoveAll(m)
	}
}
