package moving

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// oldServer is the tenant on its old server, writing down what is asked.
type oldServer struct {
	mu    sync.Mutex
	did   []string
	calls int
	left  int
	fails error // Copy
	block bool  // Copy lasts until it is stopped
}

func (o *oldServer) say(what string) {
	o.did = append(o.did, what)
}
func (o *oldServer) said() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.Join(o.did, " ")
}
func (o *oldServer) set(f func()) { o.mu.Lock(); defer o.mu.Unlock(); f() }

func (o *oldServer) Copy(ctx context.Context) (int, error) {
	o.mu.Lock()
	o.say("copy")
	block, err := o.block, o.fails
	o.mu.Unlock()
	if block {
		<-ctx.Done()
		return 1, ctx.Err()
	}
	return 1, err
}
func (o *oldServer) Undo(context.Context) error { o.set(func() { o.say("undo") }); return nil }
func (o *oldServer) Calls(context.Context) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls, nil
}
func (o *oldServer) Release(context.Context) error { o.set(func() { o.say("release") }); return nil }
func (o *oldServer) Erase(context.Context) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.say("erase")
	n := o.left
	o.left = 0
	return n, nil
}

func setup(t *testing.T) (*Mover, *oldServer, *bool) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")+"?_busy_timeout=5000"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sq, _ := db.DB()
	sq.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantMove{}, &models.TenantExport{}, &models.Server{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 5, Name: "Five", Domain: "five.test"})
	db.Model(&models.Tenant{}).Where("id = 5").Update("server", "a") // a new one gets this server's name
	db.Create(&models.Server{Name: "a", Address: "a:1"})
	old, runs := &oldServer{}, true
	m := &Mover{DB: db, Me: "b", Poll: 5 * time.Millisecond, Retry: 5 * time.Millisecond, Settle: time.Millisecond, Again: time.Hour}
	m.Reach = func(string, uint) (Old, bool) {
		old.mu.Lock()
		defer old.mu.Unlock()
		if !runs {
			return nil, false
		}
		return old, true
	}
	m.Arrived = func(uint) { old.set(func() { old.say("arrive") }) }
	m.Files = func(_ uint, copy func()) { copy() }
	return m, old, &runs
}

func start(t *testing.T, m *Mover) context.CancelFunc {
	ctx, stop := context.WithCancel(context.Background())
	m.Run(ctx)
	t.Cleanup(func() { stop(); m.wg.Wait() })
	return stop
}

func until(t *testing.T, m *Mover, status string) *models.TenantMove {
	t.Helper()
	var mv *models.TenantMove
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if mv, _ = Last(m.DB, 5); mv != nil && mv.Status == status && (mv.FinishedAt != nil || Moving(m.DB, 5)) {
			return mv
		}
	}
	t.Fatalf("not %s: %+v", status, mv)
	return nil
}

func home(m *Mover) string {
	var h []string
	m.DB.Model(&models.Tenant{}).Where("id = 5").Pluck("server", &h)
	return fmt.Sprint(h)
}

func TestMove(t *testing.T) {
	m, old, _ := setup(t)
	if _, err := m.Start(5, 1, false, false); err == nil {
		t.Fatal("started before the server had")
	}
	start(t, m)
	old.left = 2
	if _, err := m.Start(5, 1, false, false); err != nil {
		t.Fatal(err)
	}
	mv := until(t, m, models.MoveDone)
	if got := old.said(); got != "copy release arrive copy erase copy erase" {
		t.Fatal(got)
	}
	if home(m) != "[b]" || mv.Files != 3 || mv.SwitchedAt == nil || mv.Problem != "" {
		t.Fatalf("%s %+v", home(m), mv)
	}
	if _, err := m.Start(5, 1, false, false); !errors.Is(err, ErrAlready) {
		t.Fatal(err)
	}
	if _, err := m.Start(6, 1, false, false); !errors.Is(err, ErrNoTenant) {
		t.Fatal(err)
	}
}

func TestMoveWhenNobodyCalls(t *testing.T) {
	m, old, _ := setup(t)
	start(t, m)
	old.calls = 1
	if _, err := m.Start(5, 1, true, false); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveWaiting)
	if _, err := m.Start(5, 1, true, false); !errors.Is(err, ErrMoving) {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if home(m) != "[a]" || old.said() != "copy" {
		t.Fatal(home(m), old.said())
	}
	old.set(func() { old.calls = 0 })
	until(t, m, models.MoveDone)
	if home(m) != "[b]" {
		t.Fatal(home(m))
	}
}

func TestCancelledMove(t *testing.T) {
	m, old, _ := setup(t)
	start(t, m)
	old.block = true // while it copies
	if _, err := m.Start(5, 1, false, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := Cancel(m.DB, 5); !ok || err != nil {
		t.Fatal(ok, err)
	}
	until(t, m, models.MoveCancelled)
	if home(m) != "[a]" || !strings.HasSuffix(old.said(), "undo") {
		t.Fatal(home(m), old.said())
	}
	// Once it works on the new server there is nothing to call off.
	old.set(func() { old.block = false })
	if _, err := m.Start(5, 1, false, false); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveDone)
	if ok, _ := Cancel(m.DB, 5); ok {
		t.Fatal("cancelled a move that was over")
	}
}

func TestMoveThatFails(t *testing.T) {
	m, old, _ := setup(t)
	start(t, m)
	old.fails = errors.New("disk on fire")
	if _, err := m.Start(5, 1, false, false); err != nil {
		t.Fatal(err)
	}
	mv := until(t, m, models.MoveFailed)
	if home(m) != "[a]" || mv.Problem != "disk on fire" || old.said() != "copy copy copy undo" {
		t.Fatal(home(m), mv.Problem, old.said())
	}
	m.DB.Create(&models.TenantExport{TenantID: 5, Status: models.BackupRunning})
	if _, err := m.Start(5, 1, false, false); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

// The tenants of a lost server work elsewhere at once, and their files follow.
func TestMoveFromALostServer(t *testing.T) {
	m, old, runs := setup(t)
	*runs = false
	start(t, m)
	if _, err := m.Start(5, 1, true, false); !errors.Is(err, ErrNotRunning) {
		t.Fatal(err)
	}
	if _, err := m.Start(5, 1, true, true); err != nil {
		t.Fatal(err)
	}
	mv := until(t, m, models.MoveFinishing)
	for end := time.Now().Add(2 * time.Second); mv.Problem == "" && time.Now().Before(end); mv = until(t, m, models.MoveFinishing) {
	}
	if home(m) != "[b]" || old.said() != "arrive" || !strings.Contains(mv.Problem, "a isn't running") {
		t.Fatal(home(m), old.said(), mv.Problem)
	}
	old.set(func() { *runs = true })
	mv = until(t, m, models.MoveDone)
	if old.said() != "arrive release copy erase" || mv.Problem != "" {
		t.Fatal(old.said(), mv.Problem)
	}
}

func TestMoveFromAServerThatNeverComesBack(t *testing.T) {
	m, _, runs := setup(t)
	*runs = false
	start(t, m)
	if _, err := m.Start(5, 1, false, true); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveFinishing)
	m.DB.Where("name = 'a'").Delete(&models.Server{})
	if mv := until(t, m, models.MoveDone); !strings.Contains(mv.Problem, "didn't come") {
		t.Fatal(mv.Problem)
	}
}

// A server that is stopped during a move carries on with it.
func TestMoveGoesOnAfterARestart(t *testing.T) {
	m, old, _ := setup(t)
	stop := start(t, m)
	old.calls = 1
	if _, err := m.Start(5, 1, true, false); err != nil {
		t.Fatal(err)
	}
	until(t, m, models.MoveWaiting)
	stop()
	m.wg.Wait()
	if mv, _ := Last(m.DB, 5); mv.Status != models.MoveWaiting {
		t.Fatal(mv.Status)
	}
	old.set(func() { old.calls = 0 })
	start(t, m)
	until(t, m, models.MoveDone)

	// Cancelled while the new server was down: it clears up.
	m.DB.Model(&models.Tenant{}).Where("id = 5").Update("server", "a")
	m.DB.Create(&models.TenantMove{TenantID: 5, From: "a", To: "b", Status: models.MoveCancelled})
	old.set(func() { old.did = nil })
	start(t, m)
	until(t, m, models.MoveCancelled)
	if old.said() != "undo" {
		t.Fatal(old.said())
	}
}
