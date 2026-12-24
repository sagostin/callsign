package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"filippo.io/age"
)

// fakeS3 keeps objects in memory and answers the calls the client makes
// (path style). It checks a request is signed, not the signature: a real
// S3-compatible server does that in the live test.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	uploads map[string]map[int][]byte
	parts   int
	failPut bool
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	f := &fakeS3{objects: map[string][]byte{}, uploads: map[string]map[int][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") || r.Header.Get("x-amz-content-sha256") == "" {
		w.WriteHeader(403)
		fmt.Fprint(w, "<Error><Code>AccessDenied</Code><Message>unsigned</Message></Error>")
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	q := r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == "GET" && q.Get("list-type") == "2":
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, q.Get("prefix")) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		fmt.Fprint(w, "<ListBucketResult>")
		for _, k := range keys {
			fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-12-24T00:00:00.000Z</LastModified></Contents>", k, len(f.objects[k]))
		}
		fmt.Fprint(w, "<IsTruncated>false</IsTruncated></ListBucketResult>")
	case r.Method == "POST" && q.Has("uploads"):
		id := fmt.Sprintf("up%d", len(f.uploads)+1)
		f.uploads[id] = map[int][]byte{}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == "PUT" && q.Get("uploadId") != "":
		var n int
		fmt.Sscan(q.Get("partNumber"), &n)
		f.uploads[q.Get("uploadId")][n] = body
		f.parts++
		w.Header().Set("ETag", fmt.Sprintf(`"etag%d"`, n))
	case r.Method == "POST" && q.Get("uploadId") != "":
		var done struct {
			Part []struct{ PartNumber int }
		}
		xml.Unmarshal(body, &done)
		var all []byte
		for _, p := range done.Part {
			all = append(all, f.uploads[q.Get("uploadId")][p.PartNumber]...)
		}
		f.objects[key] = all
		delete(f.uploads, q.Get("uploadId"))
		fmt.Fprint(w, "<CompleteMultipartUploadResult/>")
	case r.Method == "DELETE" && q.Get("uploadId") != "":
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(204)
	case r.Method == "PUT":
		if f.failPut {
			w.WriteHeader(500)
			fmt.Fprint(w, "<Error><Code>InternalError</Code><Message>try again</Message></Error>")
			return
		}
		f.objects[key] = body
	case r.Method == "DELETE":
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(400)
	}
}

func offsiteSettings(db interface{ Save(interface{}) error }, endpoint, recipient string, keep int) models.BackupSettings {
	return models.BackupSettings{ID: 1, Enabled: true, Hour: 2, Keep: 7, OffsiteEnabled: true, S3Endpoint: endpoint, S3Region: "us-east-1",
		S3Bucket: "bucket", S3Prefix: "pbx/", S3PathStyle: true, S3AccessKey: "AK", S3SecretKey: models.SealSecret("SK"), OffsiteKeep: keep, AgeRecipient: recipient}
}

func TestOffsiteUpload(t *testing.T) {
	fake, srv := newFakeS3(t)
	db := testDB(t)
	id, _ := age.GenerateX25519Identity()
	db.Save(ptr(offsiteSettings(nil, srv.URL, "# the backup key\n"+id.Recipient().String(), 2)))
	db.Save(&models.Backup{}) // nothing; ids start after it
	src := t.TempDir()
	noise := make([]byte, 6<<20) // doesn't compress, so it needs two parts
	rand.Read(noise)
	write(t, filepath.Join(src, "vm/msg.wav"), string(noise))
	clock := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	s := &Service{DB: db, Dir: filepath.Join(src, "backups"), Roots: []Root{{Name: "voicemail", Path: filepath.Join(src, "vm")}},
		Dump: func(ctx context.Context, w io.Writer) error { _, err := io.WriteString(w, "PGDMP"); return err },
		Now:  func() time.Time { clock = clock.Add(time.Minute); return clock }}

	// Small parts, so even this backup goes up in several.
	old := PartSize
	PartSize = MinPart
	defer func() { PartSize = old }()

	b, _ := s.Run("manual")
	db.First(b, b.ID)
	if b.OffsiteStatus != "uploaded" || !b.Encrypted || b.OffsiteKey != "pbx/"+b.FileName+".age" || b.OffsiteSize == 0 {
		t.Fatalf("upload: %+v", b)
	}
	got := fake.objects[b.OffsiteKey]
	if !bytes.HasPrefix(got, []byte("age-encryption.org/v1\n")) {
		t.Fatal("the copy isn't age-encrypted")
	}

	// The copy restores with the private key, and not without it.
	copyPath := filepath.Join(t.TempDir(), "copy.tar.zst.age")
	os.WriteFile(copyPath, got, 0o600)
	rs, _, _ := restorer(t, nil)
	if _, err := rs.Check(context.Background(), copyPath); err != ErrNeedIdentity {
		t.Fatalf("without a key: %v", err)
	}
	rs.Identities = []age.Identity{id}
	rep, err := rs.Check(context.Background(), copyPath)
	if err != nil || !rep.OK() || rep.Files["voicemail"] != 1 {
		t.Fatalf("with the key: %+v %v", rep, err)
	}
	rep.Close()
	other, _ := age.GenerateX25519Identity()
	rs.Identities = []age.Identity{other}
	if _, err := rs.Check(context.Background(), copyPath); err == nil || !strings.Contains(err.Error(), "can't decrypt") {
		t.Fatalf("another key: %v", err)
	}

	// Keep 2 there; something else in the folder is never touched.
	fake.objects["pbx/notes.txt"] = []byte("mine")
	fake.objects["pbx/sub/callsign-20200101-000000.tar.zst"] = []byte("elsewhere")
	s.Run("manual")
	s.Run("manual")
	var ours []string
	for k := range fake.objects {
		if strings.HasPrefix(k, "pbx/callsign-") {
			ours = append(ours, k)
		}
	}
	if len(ours) != 2 || fake.objects["pbx/notes.txt"] == nil || fake.objects["pbx/sub/callsign-20200101-000000.tar.zst"] == nil {
		t.Fatalf("pruned: %v", ours)
	}
	db.First(b, b.ID)
	if b.OffsiteStatus != "pruned" {
		t.Fatalf("first backup: %+v", b)
	}
	if fake.parts < 2 {
		t.Fatalf("parts: %d", fake.parts)
	}
}

func ptr[T any](v T) *T { return &v }

func TestOffsiteFailureAndLocalPrune(t *testing.T) {
	fake, srv := newFakeS3(t)
	db := testDB(t)
	set := offsiteSettings(nil, srv.URL, "", 30)
	set.Keep = 1
	db.Save(&set)
	src := t.TempDir()
	write(t, filepath.Join(src, "vm/msg.wav"), "v")
	clock := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	s := &Service{DB: db, Dir: filepath.Join(src, "backups"), Roots: []Root{{Name: "voicemail", Path: filepath.Join(src, "vm")}},
		Dump: func(ctx context.Context, w io.Writer) error { return nil },
		Now:  func() time.Time { clock = clock.Add(time.Minute); return clock }}

	// A failed upload says why; the backup itself is still done.
	fake.failPut = true
	b, _ := s.Run("manual")
	db.First(b, b.ID)
	if b.Status != "done" || b.OffsiteStatus != "failed" || !strings.Contains(b.OffsiteError, "InternalError") {
		t.Fatalf("failed upload: %+v", b)
	}
	// Upload again works once the storage does.
	fake.failPut = false
	if err := s.Reupload(b); err != nil {
		t.Fatal(err)
	}
	for s.Running() {
		time.Sleep(5 * time.Millisecond)
	}
	db.First(b, b.ID)
	if b.OffsiteStatus != "uploaded" || b.Encrypted || fake.objects[b.OffsiteKey] == nil {
		t.Fatalf("again: %+v", b)
	}

	// Keep 1 here: the older backup's archive goes, but its row stays
	// while its off-site copy does.
	s.Run("manual")
	db.First(b, b.ID)
	if b.Status != models.BackupOffsiteOnly {
		t.Fatalf("older backup: %+v", b)
	}
	if _, err := os.Stat(s.Path(b)); !os.IsNotExist(err) {
		t.Fatal("its archive is still here")
	}
	var done int64
	db.Model(&models.Backup{}).Where("status = ?", "done").Count(&done)
	if done != 1 {
		t.Fatalf("done: %d", done)
	}

	// Its copy pruned there: the row goes too.
	set.OffsiteKeep = 1
	db.Save(&set)
	s.PruneOffsite(set)
	var n int64
	db.Model(&models.Backup{}).Where("id = ?", b.ID).Count(&n)
	if n != 0 {
		t.Fatal("the row of a backup gone everywhere is still listed")
	}
}

func TestOffsiteSettingsChecks(t *testing.T) {
	_, srv := newFakeS3(t)
	ok := offsiteSettings(nil, srv.URL, "", 5)
	if err := TestOffsite(context.Background(), ok); err != nil {
		t.Fatalf("test: %v", err)
	}
	id, _ := age.GenerateX25519Identity()
	for name, edit := range map[string]func(*models.BackupSettings){
		"no endpoint":  func(s *models.BackupSettings) { s.S3Endpoint = "" },
		"ftp":          func(s *models.BackupSettings) { s.S3Endpoint = "ftp://x" },
		"no bucket":    func(s *models.BackupSettings) { s.S3Bucket = "" },
		"no secret":    func(s *models.BackupSettings) { s.S3SecretKey = "" },
		"dots":         func(s *models.BackupSettings) { s.S3Prefix = "../x" },
		"private key":  func(s *models.BackupSettings) { s.AgeRecipient = id.String() },
		"not a key":    func(s *models.BackupSettings) { s.AgeRecipient = "ssh-ed25519 AAAA" },
		"wrong secret": func(s *models.BackupSettings) { s.S3AccessKey = "BAD" },
	} {
		s := ok
		edit(&s)
		if err := TestOffsite(context.Background(), s); err == nil {
			t.Fatalf("%s: passed", name)
		}
	}
}
