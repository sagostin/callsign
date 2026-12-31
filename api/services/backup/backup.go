// Package backup makes system backups: the database (pg_dump) and the
// files CallSign keeps (voicemail, recordings, faxes, tenant audio) in
// one archive in the backup folder, the newest few kept.
package backup

import (
	"archive/tar"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/peer"

	"github.com/klauspost/compress/zstd"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// FormatVersion is the archive layout's version, in the manifest.
const FormatVersion = 1

// Root is a folder of files a backup takes, kept under files/<Name>/.
type Root struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Recordings bool   `json:"-"` // left out when recordings are switched off
	// Skip leaves out files, by their path in the folder.
	Skip func(rel string) bool `json:"-"`
}

// DefaultRoots are the folders CallSign writes to. Stock sound packs and
// the TTS cache aren't taken: they come with FreeSWITCH or are rebuilt.
func DefaultRoots() []Root {
	return []Root{
		{Name: "voicemail", Path: "/var/lib/freeswitch/storage/voicemail"},
		{Name: "fax", Path: "/var/lib/freeswitch/storage/fax"},
		{Name: "recordings", Path: models.CallRecordingsRoot, Recordings: true},
		{Name: "tenant-audio", Path: models.MediaStorageRoot + "/tenants"},
		{Name: "greetings", Path: models.MediaStorageRoot + "/greetings"},
		{Name: "tenant-music", Path: models.MediaStorageRoot + "/music/tenants"},
		{Name: "shared-audio", Path: models.MediaStorageRoot + "/" + models.SharedMediaDir},
		{Name: "server-music", Path: models.MusicRoot, Skip: stockMusic},
		{Name: "replaced-prompts", Path: models.ReplacedPromptsRoot()},
	}
}

// stockMusicNames start the names of the music that comes with FreeSWITCH.
var stockMusicNames = []string{"danza-espanola-op-37", "partita-no-3-in-e-major", "ponce-preludio-in-e-major", "suite-espanola-op-47"}

// stockMusic says which of the server's music isn't taken: what comes with
// FreeSWITCH, and tenants' (that's tenant-music).
func stockMusic(rel string) bool {
	if strings.HasPrefix(rel, "tenants/") {
		return true
	}
	for _, n := range stockMusicNames {
		if strings.HasPrefix(filepath.Base(rel), n) {
			return true
		}
	}
	return false
}

// Manifest describes an archive; it's the last entry, manifest.json.
type Manifest struct {
	Format             int         `json:"format"`
	Scope              string      `json:"scope"` // system
	CreatedAt          time.Time   `json:"created_at"`
	Host               string      `json:"host"`
	IncludesRecordings bool        `json:"includes_recordings"`
	Database           string      `json:"database"` // the dump's path in the archive
	Roots              []Root      `json:"roots"`
	Files              []FileEntry `json:"files"`
	Tenant             *TenantInfo `json:"tenant,omitempty"` // a tenant export
}

// FileEntry is one file in the archive, with its checksum.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ErrBusy: a backup is already running.
var ErrBusy = errors.New("a backup is already running")

// Service makes backups. Dump writes the database dump; by default it
// runs pg_dump with the API's database settings.
type Service struct {
	DB    *gorm.DB
	Dir   string
	Roots []Root
	Dump  func(ctx context.Context, w io.Writer) error
	Now   func() time.Time
	// Copies are files, by folder, that belong to tenants on another server.
	Copies func() map[string]map[string]bool

	mu        sync.Mutex
	running   bool
	exporting bool
	importing bool
}

// New is the service with the API's settings: BACKUP_PATH, the default
// roots and pg_dump.
func New(db *gorm.DB, cfg *config.Config) *Service {
	return &Service{DB: db, Dir: cfg.BackupPath, Roots: DefaultRoots(), Dump: PGDump(cfg)}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// PGDump runs pg_dump (custom format, so pg_restore can restore it) with
// the password in the environment, not on the command line.
func PGDump(cfg *config.Config) func(ctx context.Context, w io.Writer) error {
	return func(ctx context.Context, w io.Writer) error {
		cmd := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-owner", "--no-privileges",
			"-h", cfg.DatabaseHost(), "-p", cfg.DBPort, "-U", cfg.DBUser, cfg.DBName)
		cmd.Env = append(os.Environ(), "PGPASSWORD="+cfg.DBPassword, "PGSSLMODE="+cfg.DBSSLMode)
		cmd.Stdout = w
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return errors.New("pg_dump isn't installed in the API container")
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("pg_dump: %s", msg)
		}
		return nil
	}
}

// Settings are the stored schedule, or the defaults.
func Settings(db *gorm.DB) models.BackupSettings {
	s := models.DefaultBackupSettings()
	db.Where("id = ?", 1).Limit(1).Find(&s)
	s.ID = 1
	return s
}

// Running says whether a backup is being made.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Start begins a backup in the background and returns its row.
func (s *Service) Start(trigger string) (*models.Backup, error) {
	b, err := s.begin(trigger)
	if err != nil {
		return nil, err
	}
	go s.finish(b)
	return b, nil
}

// Run makes a backup and waits for it.
func (s *Service) Run(trigger string) (*models.Backup, error) {
	b, err := s.begin(trigger)
	if err != nil {
		return nil, err
	}
	s.finish(b)
	return b, nil
}

func (s *Service) begin(trigger string) (*models.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil, ErrBusy
	}
	set := Settings(s.DB)
	b := &models.Backup{CreatedAt: s.now(), Status: models.BackupRunning, StartedBy: trigger, IncludesRecordings: set.IncludeRecordings}
	if err := s.DB.Create(b).Error; err != nil {
		return nil, err
	}
	s.running = true
	return b, nil
}

func (s *Service) finish(b *models.Backup) {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()
	err := s.write(b)
	done := s.now()
	b.FinishedAt = &done
	if err != nil {
		b.Status, b.Error = models.BackupFailed, err.Error()
		log.WithError(err).Error("backup failed")
	} else {
		b.Status = models.BackupDone
	}
	s.DB.Save(b)
	if err == nil {
		s.Prune()
		s.Offsite(b) // still one at a time: the next backup waits for the upload
	}
}

// Reupload sends a finished backup's off-site copy again (after a failed
// upload, or once off-site copies are set up). It runs in the background
// and counts as the running backup.
func (s *Service) Reupload(b *models.Backup) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return ErrBusy
	}
	s.running = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		s.Offsite(b)
	}()
	return nil
}

// write makes the archive: written under a temporary name, renamed when
// complete, so a half-written archive is never listed.
func (s *Service) write(b *models.Backup) (err error) {
	if s.Dir == "" {
		return errors.New("no backup folder (BACKUP_PATH)")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("backup folder: %w", err)
	}
	name := "callsign-" + b.CreatedAt.Format("20060102-150405") + ".tar.zst"
	tmp := filepath.Join(s.Dir, "."+name+".part")
	dump := filepath.Join(s.Dir, "."+name+".db")
	defer os.Remove(dump)
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()

	// The dump first, to a file: tar needs each entry's size up front.
	df, err := os.OpenFile(dump, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	if err := s.Dump(ctx, df); err != nil {
		df.Close()
		return err
	}
	if err := df.Close(); err != nil {
		return err
	}

	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	zw, err := zstd.NewWriter(out)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	host, _ := os.Hostname()
	man := Manifest{Format: FormatVersion, Scope: "system", CreatedAt: b.CreatedAt.UTC(), Host: host,
		IncludesRecordings: b.IncludesRecordings, Database: "db/callsign.dump"}

	if err := addFile(tw, &man, man.Database, dump); err != nil {
		return err
	}
	var copies map[string]map[string]bool
	if s.Copies != nil {
		copies = s.Copies() // another server's, which backs them up
	}
	for _, r := range s.Roots {
		if r.Recordings && !b.IncludesRecordings {
			continue
		}
		info, err := os.Stat(r.Path)
		if err != nil || !info.IsDir() {
			continue // nothing there yet
		}
		man.Roots = append(man.Roots, r)
		err = filepath.WalkDir(r.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable: skipped, the rest still taken
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, _ := filepath.Rel(r.Path, p)
			if d.Name() == peer.DiskMark || copies[r.Name][filepath.ToSlash(rel)] || r.Skip != nil && r.Skip(filepath.ToSlash(rel)) {
				return nil
			}
			if err := addFile(tw, &man, "files/"+r.Name+"/"+filepath.ToSlash(rel), p); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil // removed while we walked
				}
				return err
			}
			b.Files++
			return nil
		})
		if err != nil {
			return err
		}
	}

	mj, _ := json.MarshalIndent(man, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mj)), ModTime: b.CreatedAt}); err != nil {
		return err
	}
	if _, err := tw.Write(mj); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	st, err := out.Stat()
	if err != nil {
		return err
	}
	out.Close()
	if err := os.Rename(tmp, filepath.Join(s.Dir, name)); err != nil {
		return err
	}
	b.FileName, b.Size = name, st.Size()
	return nil
}

// addFile copies one file into the archive and records its checksum.
func addFile(tw *tar.Writer, man *Manifest, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(tw, io.TeeReader(io.LimitReader(f, info.Size()), h))
	if err != nil {
		return err
	}
	if n != info.Size() {
		return fmt.Errorf("%s changed size while being backed up", name)
	}
	man.Files = append(man.Files, FileEntry{Path: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	return nil
}

// Path is a finished backup's archive on disk.
func (s *Service) Path(b *models.Backup) string {
	if b.FileName == "" || strings.ContainsAny(b.FileName, `/\`) {
		return ""
	}
	return filepath.Join(s.Dir, b.FileName)
}

// Delete removes a backup's archive and row.
func (s *Service) Delete(b *models.Backup) error {
	if p := s.Path(b); p != "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return s.DB.Delete(b).Error
}

// Prune keeps the newest Keep finished backups and the failures since
// the oldest of them; older ones go.
func (s *Service) Prune() {
	keep := Settings(s.DB).Keep
	if keep < 1 {
		keep = 1
	}
	var done []models.Backup
	models.OnThisServer(s.DB).Where("status = ?", models.BackupDone).Order("created_at DESC, id DESC").Find(&done)
	if len(done) <= keep {
		return
	}
	for i := keep; i < len(done); i++ {
		b := &done[i]
		if b.OffsiteStatus == "uploaded" {
			// The archive goes; the row stays while the off-site copy does.
			if p := s.Path(b); p != "" {
				if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
					log.WithError(err).Warn("backup: couldn't remove an old backup")
					continue
				}
			}
			s.DB.Model(b).Update("status", models.BackupOffsiteOnly)
			continue
		}
		if err := s.Delete(b); err != nil {
			log.WithError(err).Warn("backup: couldn't remove an old backup")
		}
	}
	var failed []models.Backup
	models.OnThisServer(s.DB).Where("status = ? AND created_at < ?", models.BackupFailed, done[keep-1].CreatedAt).Find(&failed)
	for i := range failed {
		s.DB.Delete(&failed[i])
	}
}

// Recover marks backups left running by a restart as failed and removes
// their partial files.
func (s *Service) Recover() {
	now := s.now()
	models.OnThisServer(s.DB).Model(&models.Backup{}).Where("status = ?", models.BackupRunning).
		Updates(map[string]interface{}{"status": models.BackupFailed, "error": "didn't finish: the API restarted while it ran (or this database was restored from a backup taken while it ran)", "finished_at": now})
	models.OnThisServer(s.DB).Model(&models.Backup{}).Where("offsite_status = ?", "uploading").
		Updates(map[string]interface{}{"offsite_status": "failed", "offsite_error": "the upload stopped: the API restarted while it ran"})
	matches, _ := filepath.Glob(filepath.Join(s.Dir, ".callsign-*"))
	for _, m := range matches {
		os.Remove(m)
	}
	s.recoverExports()
	s.recoverImports()
}

// Every is how often the schedule is checked.
var Every = time.Minute

// Schedule makes the nightly backup: once a day, in the set hour, if
// none has been made by the schedule since that hour began.
func (s *Service) Schedule(stop <-chan struct{}) {
	s.Recover()
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.Due()
			s.PruneExports()
			s.PruneImports()
		}
	}
}

// Due starts the scheduled backup if it's due.
func (s *Service) Due() bool {
	set := Settings(s.DB)
	now := s.now()
	if !set.Enabled || now.Hour() != set.Hour {
		return false
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), set.Hour, 0, 0, 0, now.Location())
	var n int64
	models.OnThisServer(s.DB).Model(&models.Backup{}).Where("started_by = ? AND created_at >= ?", "schedule", start).Count(&n)
	if n > 0 {
		return false
	}
	_, err := s.Start("schedule")
	return err == nil
}

// LinkTTL is how long a download link works.
var LinkTTL = 5 * time.Minute

// Token signs a download link for a backup: its id and expiry, under a
// key of its own derived from the API's signing secret.
func Token(secret string, id uint, expires time.Time) string {
	payload := fmt.Sprintf("%d.%d", id, expires.Unix())
	return payload + "." + signFor("callsign-backup-download:", secret, payload)
}

// ParseToken returns the backup a link names, if its signature holds and
// it hasn't expired.
func ParseToken(secret, token string, now time.Time) (uint, bool) {
	return parseSigned("callsign-backup-download:", secret, token, now)
}

func parseSigned(purpose, secret, token string, now time.Time) (uint, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || secret == "" {
		return 0, false
	}
	payload := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(signFor(purpose, secret, payload))) {
		return 0, false
	}
	id, err1 := strconv.ParseUint(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || id == 0 || now.Unix() > exp {
		return 0, false
	}
	return uint(id), true
}

func signFor(purpose, secret, payload string) string {
	m := hmac.New(sha256.New, []byte(purpose+secret))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}
