package peer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keeping is a server that keeps copies of tenant 5's files.
func keeping(t *testing.T) (c *Copies, w Keeping, from, to *one) {
	t.Helper()
	taking, from, to := takingPair(t)
	c = &Copies{Dir: filepath.Join(t.TempDir(), "copies"), Tenants: to, Roots: []Root{{Name: "recordings", Path: to.path}, {Name: "fax", Path: to.path + "-fax"}}}
	c.Keeps = func(uint) (string, bool) { return "a", !to.home }
	disks := map[string]string{}
	w = Keeping{Link: taking.Link, Tenant: 5, Home: "a", Disks: disks, Still: func() bool { return from.home },
		Note: func(folder, mark string) error { disks[folder] = mark; return nil }}
	return c, w, from, to
}

func keep(t *testing.T, c *Copies, w Keeping, copied int) KeptSize {
	t.Helper()
	n, err := c.Keep(context.Background(), w)
	if err != nil || n.Copied != copied {
		t.Fatalf("copied %d, want %d: %v", n.Copied, copied, err)
	}
	return n
}

func TestCopiesFollowTheTenantsFiles(t *testing.T) {
	c, w, from, to := keeping(t)
	keep(t, c, w, 0)
	write(t, from.path, "a.test/one.wav", "one")
	write(t, from.path, "a.test/sub/two.wav", "two")
	write(t, from.path, "b.test/theirs.wav", "another's")
	write(t, to.path, "a.test/found.wav", "not a copy")
	if n := keep(t, c, w, 2); n.Files != 2 || n.Bytes != 6 {
		t.Fatal(n)
	}
	keep(t, c, w, 0)

	// Deleted there: the copy goes, and what isn't one stays.
	os.Remove(filepath.Join(from.path, "a.test/sub/two.wav"))
	keep(t, c, w, 0)
	if got := have(t, to.path); got != "a.test/found.wav=not a copy a.test/one.wav=one" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(to.path, "a.test/sub")); err == nil {
		t.Fatal("the empty folder is still there")
	}
	if p := c.Paths()["recordings"]; len(p) != 1 || !p["a.test/one.wav"] {
		t.Fatal(p)
	}

	// No room for more, which leaves the server some to work with.
	write(t, from.path, "a.test/three.wav", "three")
	c.Free = func(string) int64 { return spare }
	if _, err := c.Keep(context.Background(), w); err == nil || !strings.Contains(err.Error(), "room") {
		t.Fatal(err)
	}
	c.Free = nil
	keep(t, c, w, 1)

	// While it's being moved, nothing is touched.
	os.Remove(filepath.Join(from.path, "a.test/one.wav"))
	from.home = false
	if _, err := c.Keep(context.Background(), w); err == nil || !strings.Contains(have(t, to.path), "one.wav") {
		t.Fatal(err)
	}

	// Its tenant is gone: only copies go, and not one that was changed.
	write(t, to.path, "a.test/three.wav", "changed here")
	if err := c.Drop(5); err != nil {
		t.Fatal(err)
	}
	if got := have(t, to.path); strings.Contains(got, "one.wav") || !strings.Contains(got, "changed") || !strings.Contains(got, "found") {
		t.Fatal(got)
	}
	if len(c.Kept()) != 0 {
		t.Fatal("still listed")
	}
}

func TestALostDiskDoesntEmptyTheCopies(t *testing.T) {
	c, w, from, to := keeping(t)
	ctx := context.Background()
	write(t, from.path, "a.test/one.wav", "one")
	write(t, from.path, "a.test/two.wav", "two")
	keep(t, c, w, 2)

	// The folder isn't there, then it is a new one with a new file in it.
	os.RemoveAll(from.path)
	keep(t, c, w, 0)
	write(t, from.path, "a.test/new.wav", "new")
	keep(t, c, w, 1)
	keep(t, c, w, 0)
	if got := have(t, to.path); got != "a.test/new.wav=new a.test/one.wav=one a.test/two.wav=two" {
		t.Fatal(got)
	}

	// It gets them back, and from then on deleting counts again.
	link := serve(t, to, c)
	again := &Taking{Link: link, Tenant: 5, Tenants: from, From: "b", Only: map[string]bool{"recordings": true}}
	if n, err := again.Copy(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	mark := (&Root{Path: from.path}).Disk()
	if mark == "" || mark == w.Disks["recordings"] {
		t.Fatal("the new disk has the old mark")
	}
	w.Disks["recordings"] = mark
	os.Remove(filepath.Join(from.path, "a.test/one.wav"))
	keep(t, c, w, 0)
	if got := have(t, to.path); got != "a.test/new.wav=new a.test/two.wav=two" {
		t.Fatal(got)
	}
}

// The tenant's server is lost, and the one with the copies takes it.
func TestTakingOverWithCopies(t *testing.T) {
	c, w, from, to := keeping(t)
	ctx := context.Background()
	for _, n := range []string{"one", "two", "three"} {
		write(t, from.path, "a.test/"+n+".wav", n)
	}
	keep(t, c, w, 3)
	write(t, from.path, "a.test/late.wav", "late") // not copied any more

	from.home, to.home = false, true
	os.Remove(filepath.Join(to.path, "a.test/one.wav")) // a message deleted meanwhile
	taking := &Taking{Link: w.Link, Tenant: 5, Tenants: to, Copies: c, From: "a"}
	if n, err := taking.Copy(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if left, err := taking.Erase(ctx); err != nil || left != 0 {
		t.Fatal(left, err)
	}
	if got := have(t, to.path); got != "a.test/late.wav=late a.test/three.wav=three a.test/two.wav=two" {
		t.Fatal(got)
	}
	if got := have(t, from.path); got != "" {
		t.Fatal(got)
	}
}

func TestADiskLostWithTheCopiesIsntDeleting(t *testing.T) {
	c, w, from, to := keeping(t)
	write(t, from.path, "a.test/one.wav", "one")
	keep(t, c, w, 1)
	from.home, to.home = false, true
	os.RemoveAll(to.path)
	taking := &Taking{Link: w.Link, Tenant: 5, Tenants: to, Copies: c, From: "a"}
	if n, err := taking.Copy(context.Background()); err != nil || n != 1 {
		t.Fatal("the files count as deleted here", n, err)
	}
}

// After a move the old server keeps what it had as the copies.
func TestTheOldServersFilesBecomeCopies(t *testing.T) {
	taking, from, to := takingPair(t)
	ctx := context.Background()
	old := &Copies{Dir: filepath.Join(t.TempDir(), "copies"), Tenants: from, Roots: []Root{{Name: "recordings", Path: from.path}}}
	old.Keeps = func(uint) (string, bool) { return "b", !from.home }
	taking.Link = serve(t, from, old)
	write(t, from.path, "a.test/one.wav", "one")
	if _, err := taking.Copy(ctx); err != nil {
		t.Fatal(err)
	}
	from.home, to.home = false, true
	write(t, from.path, "a.test/late.wav", "late")
	if left, err := taking.Erase(ctx); err != nil || left != 1 {
		t.Fatal(left, err)
	}
	if _, err := taking.Copy(ctx); err != nil {
		t.Fatal(err)
	}
	if left, err := taking.Erase(ctx); err != nil || left != 0 {
		t.Fatal(left, err)
	}
	if got := have(t, from.path); got != "a.test/late.wav=late a.test/one.wav=one" {
		t.Fatal(got)
	}
	if home, ok := old.Has(5); !ok || home != "b" || len(old.Paths()["recordings"]) != 2 {
		t.Fatal(home, ok, old.Paths())
	}
}
