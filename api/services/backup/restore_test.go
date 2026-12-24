package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/services/encryption"

	"github.com/klauspost/compress/zstd"
)

// makeBackup is a real archive from the backup service, with a fake
// dump holding the given text.
func makeBackup(t *testing.T, dumpText string) (archive, src string) {
	t.Helper()
	db := testDB(t)
	src = t.TempDir()
	write(t, filepath.Join(src, "vm/t.test/1001/msg_1.wav"), "voicemail")
	write(t, filepath.Join(src, "fax/in/1.pdf"), "fax")
	s := &Service{DB: db, Dir: filepath.Join(src, "backups"),
		Roots: []Root{{Name: "voicemail", Path: filepath.Join(src, "vm")}, {Name: "fax", Path: filepath.Join(src, "fax")}},
		Dump:  func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, dumpText); return err }}
	b, err := s.Run("manual")
	if err != nil || b.Status != "done" {
		t.Fatalf("backup: %+v %v", b, err)
	}
	return s.Path(b), src
}

// restorer has fake database steps: the dump's text is its "data".
func restorer(t *testing.T, cipher *encryption.Manager) (*Restorer, string, *[]string) {
	dst := t.TempDir()
	var loaded []string
	rs := &Restorer{Tmp: t.TempDir(), Cipher: cipher,
		Roots:    []Root{{Name: "voicemail", Path: filepath.Join(dst, "vm")}, {Name: "fax", Path: filepath.Join(dst, "fax")}},
		ListDump: func(ctx context.Context, dump string) error { return nil },
		ScanSecrets: func(ctx context.Context, dump string, seen func(string) bool) error {
			f, err := os.Open(dump)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := scanSealed(f, seen); err != nil && !errors.Is(err, errStopScan) {
				return err
			}
			return nil
		},
		LoadDump: func(ctx context.Context, dump string) error {
			b, _ := os.ReadFile(dump)
			loaded = append(loaded, string(b))
			return nil
		},
		OtherUsers: func(ctx context.Context) (int, error) { return 0, nil }}
	return rs, dst, &loaded
}

func TestRestore(t *testing.T) {
	key := encryption.NewManager("the-key", "the-salt")
	sealed, _ := key.Encrypt("connector api key")
	archive, _ := makeBackup(t, "COPY chat_messages (body_encrypted) FROM stdin;\nenc:"+sealed+"\n\\.\n")
	ctx := context.Background()

	// The right key: checks out, and restores the database and files.
	rs, dst, loaded := restorer(t, key)
	rep, err := rs.Check(ctx, archive)
	if err != nil || !rep.OK() || rep.Files["voicemail"] != 1 || rep.Files["fax"] != 1 || !strings.Contains(rep.Key, "open the backup's secrets") {
		t.Fatalf("check: %+v %v", rep, err)
	}
	n, err := rs.Restore(ctx, rep, false, func(string) {})
	rep.Close()
	if err != nil || n != 2 || len(*loaded) != 1 || !strings.Contains((*loaded)[0], "COPY chat_messages") {
		t.Fatalf("restore: %d %v %v", n, err, *loaded)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "vm/t.test/1001/msg_1.wav")); string(b) != "voicemail" {
		t.Fatalf("voicemail file: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(rs.Tmp, "*")); len(left) != 0 {
		t.Fatalf("dump left behind: %v", left)
	}

	// Another key, or none: refused.
	rs, _, loaded = restorer(t, encryption.NewManager("other", "the-salt"))
	rep, _ = rs.Check(ctx, archive)
	if rep.OK() || rep.Key != "wrong key" {
		t.Fatalf("wrong key: %+v", rep)
	}
	if _, err := rs.Restore(ctx, rep, false, func(string) {}); err == nil || len(*loaded) != 0 {
		t.Fatal("restored with the wrong key")
	}
	rep.Close()
	rs, _, _ = restorer(t, nil)
	if rep, _ = rs.Check(ctx, archive); rep.OK() || rep.Key != "no key" {
		t.Fatalf("no key: %+v", rep)
	}
	rep.Close()

	// The database in use: refused unless forced.
	rs, _, loaded = restorer(t, key)
	rs.OtherUsers = func(ctx context.Context) (int, error) { return 3, nil }
	rep, _ = rs.Check(ctx, archive)
	if _, err := rs.Restore(ctx, rep, false, func(string) {}); !errors.Is(err, ErrInUse) || len(*loaded) != 0 {
		t.Fatalf("in use: %v", err)
	}
	if _, err := rs.Restore(ctx, rep, true, func(string) {}); err != nil {
		t.Fatalf("forced: %v", err)
	}
	rep.Close()

	// A failed database restore writes no files.
	rs, dst, _ = restorer(t, key)
	rs.LoadDump = func(ctx context.Context, dump string) error { return errors.New("pg_restore: boom") }
	rep, _ = rs.Check(ctx, archive)
	if _, err := rs.Restore(ctx, rep, false, func(string) {}); err == nil || !strings.Contains(err.Error(), "wasn't restored") {
		t.Fatalf("failed load: %v", err)
	}
	rep.Close()
	if _, err := os.Stat(filepath.Join(dst, "vm")); !os.IsNotExist(err) {
		t.Fatal("files written after the database failed")
	}

	// Nothing encrypted: fine without a key.
	plain, _ := makeBackup(t, "COPY tenants FROM stdin;\n\\.\n")
	rs, _, _ = restorer(t, nil)
	if rep, _ = rs.Check(ctx, plain); !rep.OK() || rep.Key != "nothing encrypted to check" {
		t.Fatalf("plain: %+v", rep)
	}
	rep.Close()
}

// rewrite copies an archive, letting edit change or add entries.
func rewrite(t *testing.T, src string, edit func(name string, body []byte) []byte, extra map[string]string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "edited.tar.zst")
	f, _ := os.Create(out)
	zw, _ := zstd.NewWriter(f)
	tw := tar.NewWriter(zw)
	put := func(name string, body []byte) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), ModTime: time.Now()})
		tw.Write(body)
	}
	eachEntry(src, nil, func(h *tar.Header, r io.Reader) error {
		b, _ := io.ReadAll(r)
		if b = edit(h.Name, b); b != nil {
			put(h.Name, b)
		}
		return nil
	})
	for name, body := range extra {
		put(name, []byte(body))
	}
	tw.Close()
	zw.Close()
	f.Close()
	return out
}

func TestRestoreRefusesBadArchives(t *testing.T) {
	archive, _ := makeBackup(t, "COPY tenants FROM stdin;\n\\.\n")
	ctx := context.Background()
	keep := func(name string, b []byte) []byte { return b }
	cases := map[string]string{
		"changed": rewrite(t, archive, func(name string, b []byte) []byte {
			if strings.HasSuffix(name, "msg_1.wav") {
				return []byte("tampered")
			}
			return b
		}, nil),
		"missing": rewrite(t, archive, func(name string, b []byte) []byte {
			if strings.HasSuffix(name, "1.pdf") {
				return nil
			}
			return b
		}, nil),
		"escapes":    rewrite(t, archive, keep, map[string]string{"files/voicemail/../../../etc/passwd": "x"}),
		"not listed": rewrite(t, archive, keep, map[string]string{"files/voicemail/extra.wav": "x"}),
		"no manifest": rewrite(t, archive, func(name string, b []byte) []byte {
			return map[bool][]byte{true: nil, false: b}[name == "manifest.json"]
		}, nil),
		"newer format": rewrite(t, archive, func(name string, b []byte) []byte {
			if name != "manifest.json" {
				return b
			}
			var m Manifest
			json.Unmarshal(b, &m)
			m.Format = 99
			out, _ := json.Marshal(m)
			return out
		}, nil),
	}
	for name, path := range cases {
		rs, dst, loaded := restorer(t, nil)
		rep, err := rs.Check(ctx, path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if rep.OK() {
			t.Fatalf("%s: passed its check", name)
		}
		if _, err := rs.Restore(ctx, rep, false, func(string) {}); err == nil || len(*loaded) != 0 {
			t.Fatalf("%s: restored", name)
		}
		rep.Close()
		if _, err := os.Stat(filepath.Join(dst, "vm")); !os.IsNotExist(err) {
			t.Fatalf("%s: wrote files", name)
		}
	}

	// Cut short: an error, not a pass.
	b, _ := os.ReadFile(archive)
	short := filepath.Join(t.TempDir(), "short.tar.zst")
	os.WriteFile(short, b[:len(b)/2], 0o600)
	rs, _, _ := restorer(t, nil)
	if rep, err := rs.Check(ctx, short); err == nil && rep.OK() {
		t.Fatal("a cut-short archive passed")
	}
}

func TestFilterSQL(t *testing.T) {
	var out strings.Builder
	in := "SET statement_timeout = 0;\nSET transaction_timeout = 0;\nCOPY t FROM stdin;\nSET transaction_timeout = 0 inside data\n\\.\n"
	if err := filterSQL(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	want := "SET statement_timeout = 0;\nCOPY t FROM stdin;\nSET transaction_timeout = 0 inside data\n\\.\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}
