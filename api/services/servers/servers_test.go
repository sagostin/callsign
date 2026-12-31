package servers

import (
	"callsign/models"
	"callsign/services/peer"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func open(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TenantCopy{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func member(db *gorm.DB, name string, at *time.Time) *Member {
	m := New(db, name)
	m.now = func(*gorm.DB) (time.Time, error) { return *at, nil }
	return m
}

func try(t *testing.T, m *Member) string {
	t.Helper()
	migrated, tries := false, 0
	why, err := m.try(&migrated, &tries)
	if err != nil {
		t.Fatal(err)
	}
	return why
}

func states(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	all, err := List(db)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range all {
		out[s.Name] = s.State
	}
	return out
}

func TestOneServerWorks(t *testing.T) {
	db, now := open(t), time.Now()
	a, b := member(db, "a", &now), member(db, "b", &now)
	if why := try(t, a); why != "" {
		t.Fatalf("the first server waits: %s", why)
	}
	if try(t, b) == "" {
		t.Fatal("two servers work")
	}
	// Another run with the working server's name waits as well.
	if try(t, member(db, "a", &now)) == "" {
		t.Fatal("the same server works twice")
	}
	if got := states(t, db); got["a"] != "working" || got["b"] != "waiting" {
		t.Fatal(got)
	}
	if err := Forget(db, "b"); !errors.Is(err, ErrInUse) {
		t.Fatalf("a running server was removed: %v", err)
	}

	// Renewed, it stays.
	now = now.Add(Lease - time.Second)
	if err := a.renew(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(Lease - time.Second)
	if try(t, b) == "" {
		t.Fatal("a renewed lease was taken")
	}

	// Silent, it is replaced, and learns that when it comes back.
	now = now.Add(2 * time.Second)
	if why := try(t, b); why != "" {
		t.Fatalf("a lost server isn't replaced: %s", why)
	}
	if err := a.renew(); !errors.Is(err, ErrLost) {
		t.Fatalf("the replaced server carries on: %v", err)
	}
	var l models.ServerLease
	if db.First(&l, row); l.Epoch != 2 || l.Server != "b" {
		t.Fatalf("%+v", l)
	}
}

func TestSilenceAloneChangesNothing(t *testing.T) {
	db, now := open(t), time.Now()
	a := member(db, "a", &now)
	try(t, a)
	now = now.Add(time.Hour) // a paused machine, and nobody else
	if err := a.renew(); err != nil {
		t.Fatal(err)
	}
}

func TestRelease(t *testing.T) {
	db, now := open(t), time.Now()
	a, b := member(db, "a", &now), member(db, "b", &now)
	try(t, a)
	go a.Keep(func(err error) { t.Error(err) })
	a.Release()
	a.Release() // twice is harmless
	if got := states(t, db); got["a"] != "stopped" {
		t.Fatal(got)
	}
	if why := try(t, b); why != "" {
		t.Fatalf("a stopped server is waited for: %s", why)
	}
	if err := Forget(db, "a"); err != nil {
		t.Fatal(err)
	}
	if err := Forget(db, "a"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
}

func TestWaitingAnswers(t *testing.T) {
	db, now := open(t), time.Now()
	try(t, member(db, "a", &now))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- member(db, "b", &now).Wait(ctx, addr) }()
	var resp *http.Response
	for i := 0; i < 100; i++ {
		if resp, err = http.Get("http://" + addr + "/api/health"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Status string }
	if json.NewDecoder(resp.Body).Decode(&body); resp.StatusCode != 503 || body.Status != "standby" {
		t.Fatalf("%d %+v", resp.StatusCode, body)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// The address is free again for the real one.
	l, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestReplaced(t *testing.T) {
	mine := peer.Status{System: "1", Timeline: 1}
	for name, c := range map[string]struct {
		theirs peer.Status
		want   bool
	}{
		"took over":            {peer.Status{Working: true, System: "1", Timeline: 2}, true},
		"starting again":       {peer.Status{System: "1", Timeline: 2}, true},
		"a copy":               {peer.Status{Following: true, System: "1", Timeline: 2}, false},
		"can't say yet":        {peer.Status{}, false},
		"the one from before":  {peer.Status{Working: true, System: "1", Timeline: 1}, false},
		"another installation": {peer.Status{Working: true, System: "2", Timeline: 9}, false},
	} {
		if got := replaced(mine, c.theirs) != ""; got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A standby can't write its own line; the working server keeps it.
func TestStandbyIsListed(t *testing.T) {
	db, now := open(t), time.Now()
	a := member(db, "a", &now)
	try(t, a)
	a.heard(peer.Status{Name: "b"}) // not working yet, as far as it knows
	a.tell(func(s *peer.Status) { s.Working = true })
	at := now.Add(-time.Minute)
	a.heard(peer.Status{Name: "b", StartedAt: now, Files: &at, FilesProblem: "disk full"})
	a.heard(peer.Status{Name: "a"})
	all, err := List(db)
	if err != nil || len(all) != 2 || all[0].Name != "a" || all[0].State != "working" {
		t.Fatalf("%+v %v", all, err)
	}
	if b := all[1]; b.State != "waiting" || !b.Standby || b.FilesProblem != "disk full" || !b.FilesAt.Equal(at) {
		t.Fatalf("%+v", b)
	}
	// Working, it is an ordinary line again.
	now = now.Add(time.Hour)
	b := member(db, "b", &now)
	if why := try(t, b); why != "" {
		t.Fatal(why)
	}
	if all, _ = List(db); all[0].Name != "b" || all[0].Standby || all[0].FilesAt != nil {
		t.Fatalf("%+v", all)
	}
}

// A promoted copy still has the lost server's lease, which nobody renews.
func TestTakingOverDoesntWaitForTheOldLease(t *testing.T) {
	db, now := open(t), time.Now()
	a, b := member(db, "a", &now), member(db, "b", &now)
	try(t, a)
	b.took, b.before = true, a.run
	if why := try(t, b); why != "" {
		t.Fatal(why)
	}
	// Another one on the same copy waits for the one that was first.
	c := member(db, "c", &now)
	c.took, c.before = true, a.run
	if try(t, c) == "" {
		t.Fatal("two servers work")
	}
}
