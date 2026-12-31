package servers

import (
	"callsign/models"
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
	return db
}

func member(db *gorm.DB, name string, at *time.Time) *Member {
	m := New(db, name)
	m.now = func(*gorm.DB) (time.Time, error) { return *at, nil }
	return m
}

func try(t *testing.T, m *Member) string {
	t.Helper()
	migrated := false
	why, err := m.try(&migrated)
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
