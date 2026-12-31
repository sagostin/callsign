package peer

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// one is a server's side of tenant 5, whose folder is a.test.
type one struct {
	path  string
	home  bool // the tenant lives here
	calls int
	let   int
}

func (o *one) Folders(id uint) ([]Root, error) {
	return []Root{{Name: "recordings", Path: o.path, Under: []string{"a.test", "old.test/kept.wav"}}, {Name: "fax", Path: o.path + "-fax"}}, nil
}
func (o *one) Calls(uint) (int, error) { return o.calls, nil }
func (o *one) LetGo(uint) error        { o.let++; return nil }
func (o *one) Elsewhere(uint) bool     { return !o.home }

// serve answers for a server's tenants, and links to it.
func serve(t *testing.T, o *one, c *Copies) *Link {
	t.Helper()
	l, err := New("", "secret", "salt", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	l.SetTenants(o, c)
	go l.serve(ln)
	return l.At(ln.Addr().String())
}

func takingPair(t *testing.T) (*Taking, *one, *one) {
	t.Helper()
	from, to := &one{path: filepath.Join(t.TempDir(), "r"), home: true}, &one{path: filepath.Join(t.TempDir(), "r")}
	source, err := New("", "secret", "salt", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go source.serve(ln)
	link, err := New(ln.Addr().String(), "secret", "salt", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	taking := &Taking{Link: link, Tenant: 5, Tenants: to}
	if _, err := taking.Calls(context.Background()); err == nil {
		t.Fatal("it answered before it had started")
	}
	source.SetTenants(from, nil)
	return taking, from, to
}

func TestATenantsFilesMove(t *testing.T) {
	taking, from, to := takingPair(t)
	ctx := context.Background()
	copyAll := func(want int) {
		t.Helper()
		if n, err := taking.Copy(ctx); err != nil || n != want {
			t.Fatalf("copied %d, want %d: %v", n, want, err)
		}
	}
	copyAll(0) // nothing there yet

	write(t, from.path, "a.test/2026/one.wav", "one")
	write(t, from.path, "a.test/two.wav", "two")
	write(t, from.path, "a.test/going.wav", "going")
	write(t, from.path, "old.test/kept.wav", "kept")
	write(t, from.path, "old.test/theirs.wav", "another's")
	write(t, from.path, "b.test/theirs.wav", "another's")
	write(t, to.path, "c.test/mine.wav", "its own")
	copyAll(4)
	copyAll(0)

	// While it still works there: one deleted, one changed.
	os.Remove(filepath.Join(from.path, "a.test/going.wav"))
	write(t, from.path, "a.test/two.wav", "TWO")
	os.Chtimes(filepath.Join(from.path, "a.test/two.wav"), time.Time{}, time.Now().Add(time.Second))
	copyAll(1)
	if got := have(t, to.path); got != "a.test/2026/one.wav=one a.test/two.wav=TWO c.test/mine.wav=its own old.test/kept.wav=kept" {
		t.Fatal(got)
	}

	// Nothing there may be ended or erased while it is still at home.
	if err := taking.Release(ctx); err == nil || from.let != 0 {
		t.Fatal("let go of a tenant that lives there", err)
	}
	if _, err := taking.Erase(ctx); err == nil || !strings.Contains(have(t, from.path), "one.wav") {
		t.Fatal("erased a tenant that lives there", err)
	}

	// Its home is the new server now, which gets files of its own. The last
	// calls leave some at the old one.
	from.home, to.home = false, true
	if err := taking.Release(ctx); err != nil || from.let != 1 {
		t.Fatal(err)
	}
	write(t, to.path, "a.test/new.wav", "new")
	write(t, to.path, "a.test/two.wav", "newer here")
	os.Chtimes(filepath.Join(to.path, "a.test/two.wav"), time.Time{}, time.Now().Add(time.Minute))
	copyAll(0)
	write(t, from.path, "a.test/late.wav", "late")
	os.Remove(filepath.Join(to.path, "old.test/kept.wav")) // or never came over
	if left, err := taking.Erase(ctx); err != nil || left != 2 {
		t.Fatal(left, err)
	}
	if got := have(t, from.path); got != "a.test/late.wav=late b.test/theirs.wav=another's old.test/kept.wav=kept old.test/theirs.wav=another's" {
		t.Fatal(got)
	}
	copyAll(2)
	if left, err := taking.Erase(ctx); err != nil || left != 0 {
		t.Fatal(left, err)
	}
	if got := have(t, from.path); got != "b.test/theirs.wav=another's old.test/theirs.wav=another's" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(from.path, "a.test")); err == nil {
		t.Fatal("its empty folder is still there")
	}
	if got := have(t, to.path); got != "a.test/2026/one.wav=one a.test/late.wav=late a.test/new.wav=new a.test/two.wav=newer here c.test/mine.wav=its own old.test/kept.wav=kept" {
		t.Fatal(got)
	}
}

func TestATenantsFilesDontMove(t *testing.T) {
	taking, from, to := takingPair(t)
	ctx := context.Background()
	write(t, from.path, "a.test/one.wav", "one")
	write(t, from.path, "b.test/theirs.wav", "another's")
	write(t, to.path, "a.test/mine.wav", "here before")

	// One that can't be read isn't one that is gone.
	if os.Getuid() != 0 {
		os.Chmod(filepath.Join(from.path, "a.test/one.wav"), 0)
		if _, err := taking.Copy(ctx); err == nil {
			t.Fatal("a file that can't be read was left out without a word")
		}
		os.Chmod(filepath.Join(from.path, "a.test/one.wav"), 0o644)
	}
	taking.Free = func(string) int64 { return 1 }
	if _, err := taking.Copy(ctx); err == nil || !strings.Contains(err.Error(), "room") {
		t.Fatal(err)
	}
	taking.Free = nil
	if _, err := taking.Copy(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"b.test/theirs.wav", "a.test/../b.test/theirs.wav", "a.test"} {
		if err := taking.Link.fetchFrom(ctx, "/tenant/file", taking.q(), &Root{Name: "recordings", Path: to.path}, mustRoot(t, to.path), entry{Path: p}); err == nil {
			t.Fatalf("%s was sent", p)
		}
	}
	taking.seen = nil // this server started again meanwhile
	if err := taking.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	if got := have(t, to.path); got != "a.test/mine.wav=here before" {
		t.Fatal(got)
	}
	if got := have(t, from.path); !strings.Contains(got, "a.test/one.wav=one") {
		t.Fatal(got)
	}
}
