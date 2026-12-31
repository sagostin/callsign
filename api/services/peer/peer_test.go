package peer

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pair(t *testing.T, key string) (standby *Link, from, to string, heard chan Status) {
	t.Helper()
	from, to = filepath.Join(t.TempDir(), "voicemail"), filepath.Join(t.TempDir(), "voicemail")
	heard = make(chan Status, 10)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	main, err := New("127.0.0.1:1", "secret", "salt", []Root{{Name: "voicemail", Path: from, Skip: func(p string) bool { return p == "stock.wav" }}},
		func() Status { return Status{Name: "main", Working: true} }, func(s Status) { heard <- s })
	if err != nil {
		t.Fatal(err)
	}
	go main.serve(ln)
	standby, err = New(ln.Addr().String(), key, "salt", []Root{{Name: "voicemail", Path: to}},
		func() Status { return Status{Name: "standby"} }, func(Status) {})
	if err != nil {
		t.Fatal(err)
	}
	return standby, from, to, heard
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}

func have(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != DiskMark {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel+"="+string(b))
		}
		return nil
	})
	return strings.Join(out, " ")
}

func TestStatusBothWays(t *testing.T) {
	standby, _, _, heard := pair(t, "secret")
	got, err := standby.Ask(context.Background())
	if err != nil || got.Name != "main" || !got.Working {
		t.Fatalf("%+v %v", got, err)
	}
	if s := <-heard; s.Name != "standby" {
		t.Fatal(s)
	}
}

func TestOtherSecretsAreRefused(t *testing.T) {
	other, _, to, heard := pair(t, "something else")
	if _, err := other.Ask(context.Background()); err == nil || !strings.Contains(err.Error(), "ENCRYPTION_KEY") {
		t.Fatal(err)
	}
	if _, err := other.Copy(context.Background()); err == nil {
		t.Fatal("files were copied")
	}
	if len(heard) != 0 || have(t, to) != "" {
		t.Fatal("the server listened to a stranger")
	}
	// Nor may one that shows no key at all.
	other.http.Transport.(interface{ CloseIdleConnections() }).CloseIdleConnections()
	other.tls.Certificates, other.tls.VerifyConnection = nil, nil
	if _, err := other.Ask(context.Background()); err == nil || len(heard) != 0 {
		t.Fatal("a caller without a key was answered")
	}
}

func TestCopy(t *testing.T) {
	standby, from, to, _ := pair(t, "secret")
	ctx := context.Background()
	copyAll := func(want int) {
		t.Helper()
		if n, err := standby.Copy(ctx); err != nil || n != want {
			t.Fatalf("copied %d, want %d: %v", n, want, err)
		}
	}
	copyAll(0) // the folder isn't there yet

	write(t, from, "a.test/1001/msg 1&é.wav", "one")
	write(t, from, "b.wav", "two")
	write(t, from, "stock.wav", "comes with FreeSWITCH")
	os.Symlink("/etc/passwd", filepath.Join(from, "link"))
	copyAll(2)
	if got := have(t, to); got != "a.test/1001/msg 1&é.wav=one b.wav=two" {
		t.Fatal(got)
	}
	info, _ := os.Stat(filepath.Join(to, "b.wav"))
	if was, _ := os.Stat(filepath.Join(from, "b.wav")); !info.ModTime().Equal(was.ModTime()) || info.Mode() != was.Mode() {
		t.Fatal(info.Mode(), info.ModTime())
	}
	copyAll(0)

	write(t, from, "b.wav", "TWO")
	os.Chtimes(filepath.Join(from, "b.wav"), time.Time{}, time.Now().Add(time.Second))
	os.RemoveAll(filepath.Join(from, "a.test"))
	copyAll(1)
	if got := have(t, to); got != "b.wav=TWO" {
		t.Fatal(got)
	}

	// Outside the folder there's nothing, by a path or a link.
	for _, p := range []string{"../voicemail/b.wav", "/etc/passwd", "link"} {
		if err := standby.fetch(ctx, &standby.roots[0], mustRoot(t, to), entry{Path: p}); err == nil {
			t.Fatalf("%s was sent", p)
		}
	}
}

func mustRoot(t *testing.T, dir string) *os.Root {
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestAnEmptiedServerDoesntEmptyTheStandby(t *testing.T) {
	standby, from, to, _ := pair(t, "secret")
	for i := range many + 1 {
		write(t, from, fmt.Sprintf("%d.wav", i), "x")
	}
	if _, err := standby.Copy(context.Background()); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(from)
	if _, err := standby.Copy(context.Background()); err != nil { // no folder: nothing to go by
		t.Fatal(err)
	}
	os.Mkdir(from, 0o755)
	if _, err := standby.Copy(context.Background()); err == nil || !strings.Contains(err.Error(), "were kept") {
		t.Fatal(err)
	}
	if n := len(strings.Fields(have(t, to))); n != many+1 {
		t.Fatalf("%d left", n)
	}
	// Losing them bit by bit is ordinary.
	write(t, from, "0.wav", "x")
	if _, err := standby.Copy(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(have(t, to))); n != 1 {
		t.Fatalf("%d left", n)
	}
}
