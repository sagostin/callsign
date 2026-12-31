package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/backup"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRestoreCommand(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open("file:restorecmd?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	db.AutoMigrate(&models.BackupSettings{}, &models.Backup{})
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "vm"), 0o755)
	os.WriteFile(filepath.Join(src, "vm/msg.wav"), []byte("voicemail"), 0o644)
	s := &backup.Service{DB: db, Dir: filepath.Join(src, "backups"), Roots: []backup.Root{{Name: "voicemail", Path: filepath.Join(src, "vm")}},
		Dump: func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, "PGDMP"); return err }}
	b, _ := s.Run("manual")

	loads := 0
	dst := t.TempDir()
	rs := &backup.Restorer{Tmp: t.TempDir(), Roots: []backup.Root{{Name: "voicemail", Path: filepath.Join(dst, "vm")}},
		ListDump:    func(ctx context.Context, dump string) error { return nil },
		ScanSecrets: func(ctx context.Context, dump string, seen func(string) bool) error { return nil },
		LoadDump:    func(ctx context.Context, dump string) error { loads++; return nil },
		OtherUsers:  func(ctx context.Context) (int, error) { return 0, nil }}
	run := func(dry, yes bool, typed string) (int, string) {
		var out strings.Builder
		code := runRestore(rs, s.Path(b), dry, yes, false, strings.NewReader(typed), &out)
		return code, out.String()
	}

	if code, out := run(true, false, ""); code != 0 || !strings.Contains(out, "1 voicemail") || !strings.Contains(out, "Dry run: nothing was changed") || loads != 0 {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if code, out := run(false, false, "yes\n"); code != 1 || !strings.Contains(out, "Stopped: nothing was changed") || loads != 0 {
		t.Fatalf("not confirmed: %d %s", code, out)
	}
	if code, out := run(false, false, "RESTORE\n"); code != 0 || !strings.Contains(out, "Restored the database and 1 files") || loads != 1 {
		t.Fatalf("confirmed: %d %s", code, out)
	}
	if code, out := run(false, false, ""); code != 1 || loads != 1 {
		t.Fatalf("no answer: %d %s", code, out)
	}
	os.Remove(filepath.Join(dst, "vm/msg.wav"))
	rs.FilesOnly = true
	rs.OtherUsers = func(ctx context.Context) (int, error) { return 3, nil } // the other servers
	if code, out := run(false, false, "RESTORE\n"); code != 0 || !strings.Contains(out, "The database stays") || !strings.Contains(out, "Restored 1 files") || loads != 1 {
		t.Fatalf("files only: %d %s", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "vm/msg.wav")); string(b) != "voicemail" {
		t.Fatalf("files only: %q", b)
	}
	var out strings.Builder
	if code := runRestore(rs, filepath.Join(src, "nope.tar.zst"), true, false, false, nil, &out); code != 1 || !strings.Contains(out.String(), "Can't restore") {
		t.Fatalf("missing archive: %d %s", code, out.String())
	}
}
