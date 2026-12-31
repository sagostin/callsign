package moving

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/peer"

	"gorm.io/gorm"
)

// disk is one server of several, with tenants' recordings in a folder.
type disk struct {
	c    *Copying
	db   *gorm.DB
	name string
	path string
	link *peer.Link
	runs atomic.Bool
}

func (d *disk) Folders(uint) ([]peer.Root, error) {
	return []peer.Root{{Name: "recordings", Path: d.path, Under: []string{"five.test"}}}, nil
}
func (d *disk) Calls(uint) (int, error) { return 0, nil }
func (d *disk) LetGo(uint) error        { return nil }
func (d *disk) Elsewhere(id uint) bool {
	var t models.Tenant
	d.db.First(&t, id)
	return t.Server != d.name
}
func (d *disk) has() string {
	var out []string
	files, _ := filepath.Glob(filepath.Join(d.path, "five.test", "*"))
	for _, f := range files {
		out = append(out, filepath.Base(f))
	}
	return strings.Join(out, " ")
}
func (d *disk) write(t *testing.T, name string) {
	t.Helper()
	os.MkdirAll(filepath.Join(d.path, "five.test"), 0o755)
	if err := os.WriteFile(filepath.Join(d.path, "five.test", name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
}

// three servers, a, b and c. Tenant 5 lives on a.
func three(t *testing.T) map[string]*disk {
	t.Helper()
	m, _, _ := setup(t)
	db := m.DB
	if err := db.AutoMigrate(&models.TenantCopy{}); err != nil {
		t.Fatal(err)
	}
	db.Where("1 = 1").Delete(&models.Server{})
	all := map[string]*disk{}
	links := func(name string) (*peer.Link, bool) {
		d := all[name]
		if d == nil || !d.runs.Load() {
			return nil, false
		}
		return d.link, true
	}
	for _, name := range []string{"a", "b", "c"} {
		db.Create(&models.Server{Name: name, Address: name + ":1", Copies: true})
		d := &disk{db: db, name: name, path: filepath.Join(t.TempDir(), "recordings")}
		d.runs.Store(true)
		os.MkdirAll(d.path, 0o755)
		kept := &peer.Copies{Dir: filepath.Join(t.TempDir(), "copies"), Tenants: d, Roots: []peer.Root{{Name: "recordings", Path: d.path}}}
		mover := &Mover{DB: db, Me: name, Poll: 5 * time.Millisecond, Retry: 5 * time.Millisecond, Settle: time.Millisecond, Again: time.Hour,
			Arrived: func(uint) {}, Files: func(_ uint, copy func()) { copy() }, Reach: Reaching(links, d, nil, kept)}
		d.c = &Copying{DB: db, Me: name, Link: links, Here: d, Copies: kept, Mover: mover}
		kept.Keeps, mover.Copies = d.c.Keeps, d.c
		start(t, mover)

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		at := ln.Addr().String()
		ln.Close()
		l, err := peer.New("", "key", "salt", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		l.SetTenants(d, kept)
		if err := l.Listen(at); err != nil {
			t.Fatal(err)
		}
		d.link = l.At(at)
		all[name] = d
	}
	return all
}

func round(t *testing.T, all map[string]*disk, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := all[n].c.round(context.Background()); err != nil {
			t.Fatal(err)
		}
		if p := all[n].c.troubled; len(p) > 0 {
			t.Fatal(n, p)
		}
	}
}

func expect(t *testing.T, all map[string]*disk, a, b, c string) {
	t.Helper()
	if all["a"].has() != a || all["b"].has() != b || all["c"].has() != c {
		t.Fatalf("a: %s | b: %s | c: %s", all["a"].has(), all["b"].has(), all["c"].has())
	}
}

func TestTheNextServerKeepsCopies(t *testing.T) {
	all := three(t)
	db := all["a"].db
	all["a"].write(t, "one")
	all["a"].write(t, "two")
	round(t, all, "a", "b", "c")
	expect(t, all, "one two", "one two", "")
	os.Remove(filepath.Join(all["a"].path, "five.test", "one"))
	round(t, all, "a", "b", "c")
	expect(t, all, "two", "two", "")
	var row models.TenantCopy
	db.First(&row)
	if row.Server != "b" || row.From != "a" || row.CopiedAt == nil || row.Files != 1 || row.Bytes != 3 || row.Disks["recordings"] == "" {
		t.Fatalf("%+v", row)
	}

	// b stops keeping them: c does, and b's go once c has them.
	db.Model(&models.Server{}).Where("name = 'b'").Update("copies", false)
	round(t, all, "b")
	expect(t, all, "two", "two", "")
	round(t, all, "c", "b")
	expect(t, all, "two", "", "two")

	// The tenant is deleted, and its lines with it.
	db.Where("id = 5").Delete(&models.Tenant{})
	db.Exec("DELETE FROM tenants")
	db.Where("tenant_id = 5").Delete(&models.TenantCopy{})
	round(t, all, "a", "b", "c")
	expect(t, all, "two", "", "")
}

func TestARebuiltServerGetsItsFilesBack(t *testing.T) {
	all := three(t)
	all["a"].write(t, "one")
	all["a"].write(t, "two")
	round(t, all, "b", "a")
	os.RemoveAll(all["a"].path)
	os.MkdirAll(all["a"].path, 0o755)
	all["a"].write(t, "new")
	round(t, all, "b")
	expect(t, all, "new", "new one two", "")
	round(t, all, "a")
	expect(t, all, "new one two", "new one two", "")
	os.Remove(filepath.Join(all["a"].path, "five.test", "new"))
	round(t, all, "b", "a")
	expect(t, all, "one two", "one two", "")
}

// lost moves the tenant off a, which is down, to another server.
func lost(t *testing.T, all map[string]*disk, to string) *Mover {
	t.Helper()
	all["a"].runs.Store(false)
	m := all[to].c.Mover
	if _, err := m.Start(5, 1, false, true); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveFinishing)
	return m
}

func TestALostServersTenantHasItsFiles(t *testing.T) {
	for _, to := range []string{"b", "c"} {
		all := three(t)
		all["a"].write(t, "one")
		all["a"].write(t, "two")
		round(t, all, "a", "b", "c")
		all["a"].write(t, "late")
		m := lost(t, all, to)
		for end := time.Now().Add(2 * time.Second); (all[to].has() != "one two" || !all[to].c.Has(5, "a")) && time.Now().Before(end); time.Sleep(time.Millisecond) {
		}
		if all[to].has() != "one two" {
			t.Fatal(to, all[to].has())
		}
		round(t, all, "b", "c") // nothing is dropped meanwhile

		// One is deleted before a is back, whose file must not come again.
		os.Remove(filepath.Join(all[to].path, "five.test", "one"))
		all["a"].runs.Store(true)
		round(t, all, "a")
		until(t, m, models.MoveDone)
		if all[to].has() != "late two" {
			t.Fatal(to, all[to].has())
		}
		round(t, all, "a", "b", "c", "a", "b", "c")
		if to == "b" {
			expect(t, all, "", "late two", "late two")
		} else {
			expect(t, all, "late two", "", "late two")
		}
		if _, still := all[to].c.Copies.Has(5); still {
			t.Fatal("its own files still count as copies")
		}
	}
}

// Moved with both running, to the server that has the copies, and back.
func TestMoveToTheCopiesAndCancel(t *testing.T) {
	all := three(t)
	all["a"].write(t, "one")
	round(t, all, "a", "b", "c")
	m := all["b"].c.Mover
	m.DB.Create(&models.TenantMove{TenantID: 5, From: "a", To: "b", Status: models.MoveCancelled})
	mv, _ := Last(m.DB, 5)
	m.do(mv)
	expect(t, all, "one", "one", "")
	if _, err := m.Start(5, 1, false, false); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveDone)
	round(t, all, "a", "b", "c")
	expect(t, all, "", "one", "one")
}

// The new server's disk is lost right after the move, before a round.
func TestADiskLostRightAfterAMove(t *testing.T) {
	for _, made := range []bool{false, true} {
		all := three(t)
		all["b"].db.Model(&models.Server{}).Where("name = 'c'").Update("copies", false) // a keeps b's
		all["a"].write(t, "one")
		m := all["b"].c.Mover
		if _, err := m.Start(5, 1, false, false); err != nil {
			t.Fatal(err)
		}
		until(t, m, models.MoveDone)
		os.RemoveAll(all["b"].path)
		if made { // empty again
			os.MkdirAll(all["b"].path, 0o755)
		}
		round(t, all, "a", "b", "a", "b")
		expect(t, all, "one", "one", "")
	}
}
