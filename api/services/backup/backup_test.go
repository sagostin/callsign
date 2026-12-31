package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/klauspost/compress/zstd"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"),
		&gorm.Config{Logger: logger.Discard, NowFunc: func() time.Time { return time.Now().UTC() }})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.BackupSettings{}, &models.Backup{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func write(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readArchive returns the archive's entries by name.
func readArchive(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := zstd.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = b
	}
}

func TestBackup(t *testing.T) {
	db := testDB(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "vm/t.test/1001/msg_1.wav"), "voicemail")
	write(t, filepath.Join(root, "rec/2026/call.wav"), "recording")
	now := time.Date(2026, 12, 24, 2, 0, 30, 0, time.UTC)
	s := &Service{DB: db, Dir: filepath.Join(root, "backups"),
		Roots: []Root{{Name: "voicemail", Path: filepath.Join(root, "vm")}, {Name: "recordings", Path: filepath.Join(root, "rec"), Recordings: true},
			{Name: "fax", Path: filepath.Join(root, "missing")}},
		Dump: func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, "PGDMP"); return err },
		Now:  func() time.Time { return now }}

	b, err := s.Run("manual")
	if err != nil || b.Status != models.BackupDone || b.Files != 2 || b.Size == 0 || b.FileName != "callsign-20261224-020030.tar.zst" {
		t.Fatalf("backup: %+v %v", b, err)
	}
	entries := readArchive(t, s.Path(b))
	if string(entries["db/callsign.dump"]) != "PGDMP" || string(entries["files/voicemail/t.test/1001/msg_1.wav"]) != "voicemail" ||
		string(entries["files/recordings/2026/call.wav"]) != "recording" {
		t.Fatalf("entries: %v", entries)
	}
	var man Manifest
	if err := json.Unmarshal(entries["manifest.json"], &man); err != nil || man.Format != FormatVersion || len(man.Files) != 3 || len(man.Roots) != 2 {
		t.Fatalf("manifest: %+v %v", man, err)
	}
	sum := sha256.Sum256([]byte("voicemail"))
	for _, f := range man.Files {
		if f.Path == "files/voicemail/t.test/1001/msg_1.wav" && f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("checksum: %+v", f)
		}
	}
	if info, _ := os.Stat(s.Path(b)); info.Mode().Perm() != 0o600 {
		t.Fatalf("archive mode: %v", info.Mode())
	}

	// Recordings switched off: left out.
	db.Save(&models.BackupSettings{ID: 1, Enabled: true, Hour: 2, Keep: 2, IncludeRecordings: false})
	now = now.Add(time.Minute)
	b2, _ := s.Run("manual")
	if e := readArchive(t, s.Path(b2)); e["files/recordings/2026/call.wav"] != nil || b2.IncludesRecordings || b2.Files != 1 {
		t.Fatalf("without recordings: %+v", b2)
	}

	// A failed dump: failed with the reason, no archive left behind.
	s.Dump = func(ctx context.Context, w io.Writer) error { return errors.New("pg_dump: connection refused") }
	now = now.Add(time.Minute)
	b3, _ := s.Run("manual")
	if b3.Status != models.BackupFailed || !strings.Contains(b3.Error, "connection refused") || b3.FileName != "" {
		t.Fatalf("failed: %+v", b3)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".*")); len(left) != 0 {
		t.Fatalf("partial files left: %v", left)
	}

	// Keep 2: a third finished backup removes the oldest, archive and all;
	// the failure since the oldest kept one stays.
	s.Dump = func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, "PGDMP"); return err }
	now = now.Add(time.Minute)
	s.Run("manual")
	var rows []models.Backup
	db.Order("id").Find(&rows)
	if len(rows) != 3 || rows[0].ID != b2.ID || rows[1].ID != b3.ID {
		t.Fatalf("kept: %+v", rows)
	}
	if _, err := os.Stat(s.Path(b)); !os.IsNotExist(err) {
		t.Fatal("the oldest archive is still there")
	}

	// One at a time.
	s.running = true
	if _, err := s.Start("manual"); err != ErrBusy {
		t.Fatalf("busy: %v", err)
	}
	s.running = false
}

func TestSchedule(t *testing.T) {
	db := testDB(t)
	now := time.Date(2026, 12, 24, 1, 59, 0, 0, time.UTC)
	s := &Service{DB: db, Dir: t.TempDir(),
		Dump: func(ctx context.Context, w io.Writer) error { return nil },
		Now:  func() time.Time { return now }}
	wait := func() {
		for s.Running() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if s.Due() {
		t.Fatal("ran before its hour")
	}
	now = now.Add(time.Minute) // 02:00
	if !s.Due() {
		t.Fatal("didn't run in its hour")
	}
	wait()
	now = now.Add(10 * time.Minute)
	if s.Due() {
		t.Fatal("ran twice in one night")
	}
	db.Save(&models.BackupSettings{ID: 1, Enabled: false, Hour: 2, Keep: 7})
	now = now.Add(24 * time.Hour)
	if s.Due() {
		t.Fatal("ran while switched off")
	}

	// A backup left running by a restart is marked failed.
	db.Create(&models.Backup{Status: models.BackupRunning, StartedBy: "schedule"})
	write(t, filepath.Join(s.Dir, ".callsign-x.tar.zst.part"), "half")
	s.Recover()
	var n int64
	db.Model(&models.Backup{}).Where("status = ?", models.BackupRunning).Count(&n)
	if left, _ := filepath.Glob(filepath.Join(s.Dir, ".callsign-*")); n != 0 || len(left) != 0 {
		t.Fatalf("recover: %d running, %v", n, left)
	}
}

// Copies of another server's tenants' files are in that one's backup.
func TestBackupLeavesOutCopies(t *testing.T) {
	db, root := testDB(t), t.TempDir()
	write(t, root+"/mine/one.wav", "one")
	write(t, root+"/theirs/two.wav", "two")
	write(t, root+"/.callsign-disk", "mark")
	s := &Service{DB: db, Dir: t.TempDir(), Roots: []Root{{Name: "recordings", Path: root}},
		Dump: func(_ context.Context, w io.Writer) error { _, err := w.Write([]byte("db")); return err }}
	s.Copies = func() map[string]map[string]bool {
		return map[string]map[string]bool{"recordings": {"theirs/two.wav": true}}
	}
	b := &models.Backup{CreatedAt: time.Now()}
	if err := s.write(b); err != nil {
		t.Fatal(err)
	}
	if b.Files != 1 {
		t.Fatalf("%d files, want its own one", b.Files)
	}
}
