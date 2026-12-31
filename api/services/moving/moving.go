// Package moving takes a tenant from one server to another, when several
// share the load. The new server does it: it copies the files while the tenant
// still works on the old one, makes itself its home, has the old one let go,
// and then fetches what came in meanwhile. See docs/MULTI_SERVER_DESIGN.md.
package moving

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"callsign/models"
	"callsign/services/peer"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Why a move can't start.
var (
	ErrNoTenant   = errors.New("there is no such tenant")
	ErrAlready    = errors.New("the tenant is on that server already")
	ErrMoving     = errors.New("the tenant is being moved already")
	ErrBusy       = errors.New("an export of the tenant is running. Try again when it's done")
	ErrNotRunning = errors.New("the tenant's server isn't running")
	ErrNoServer   = errors.New("there is no such server")
)

// errOver means the move was cancelled, or the tenant went another way.
var errOver = errors.New("the move is over")

// Old is the tenant on its old server.
type Old interface {
	Copy(ctx context.Context) (int, error)
	Undo(ctx context.Context) error
	Calls(ctx context.Context) (int, error)
	Release(ctx context.Context) error
	Erase(ctx context.Context) (left int, err error)
}

// Copied is what another server has of a lost one's tenant.
type Copied interface {
	Copy(ctx context.Context) (int, error)
	// Keep notes what came as copies of the lost server's.
	Keep() error
}

// Mover does the moves to this server.
type Mover struct {
	DB *gorm.DB
	Me string
	// Reach is the tenant on another server, false when that doesn't run.
	Reach func(server string, tenant uint) (Old, bool)
	// Arrived has this server's switch take the tenant on. files follows
	// once more of its files came.
	Arrived func(tenant uint)
	Files   func(tenant uint, copy func())
	// Copies are those of tenants' files that servers keep for each other, nil
	// when they don't.
	Copies *Copying

	// Pauses; tests shorten them.
	Poll, Retry, Settle, Again time.Duration

	ctx    context.Context
	copies chan struct{} // one tenant's files at a time
	// wanting is how many moves wait for that.
	wanting atomic.Int32
	wg      sync.WaitGroup
}

// Reaching makes Reach from a link to the others.
func Reaching(link func(server string) (*peer.Link, bool), here peer.Tenants, free func(string) int64, copies *peer.Copies) func(string, uint) (Old, bool) {
	return func(server string, tenant uint) (Old, bool) {
		l, ok := link(server)
		if !ok {
			return nil, false
		}
		return &peer.Taking{Link: l, Tenant: tenant, Tenants: here, Free: free, Copies: copies, From: server}, true
	}
}

// Run carries on with moves that this server was doing when it stopped, and
// lets new ones start. They end with ctx, to be carried on next time.
func (m *Mover) Run(ctx context.Context) {
	m.ctx, m.copies = ctx, make(chan struct{}, 1)
	for _, p := range []struct {
		d  *time.Duration
		to time.Duration
	}{{&m.Poll, 3 * time.Second}, {&m.Retry, 15 * time.Second}, {&m.Settle, 15 * time.Second}, {&m.Again, 5 * time.Minute}} {
		if *p.d == 0 {
			*p.d = p.to
		}
	}
	var open []models.TenantMove
	if err := m.DB.Where("to_server = ? AND (status IN ? OR (status = ? AND finished_at IS NULL))", m.Me, models.MoveOpen, models.MoveCancelled).
		Order("id").Find(&open).Error; err != nil {
		log.Errorf("Moves that were going on couldn't be read: %v", err)
	}
	for i := range open {
		m.carry(open[i])
	}
}

func (m *Mover) carry(mv models.TenantMove) {
	m.wg.Go(func() { m.do(&mv) })
}

// Start begins a move to this server.
func (m *Mover) Start(tenant, by uint, whenIdle bool, evenLost bool) (*models.TenantMove, error) {
	if m.ctx == nil {
		return nil, errors.New("the server is starting. Try again in a moment")
	}
	mv := models.TenantMove{CreatedBy: by, TenantID: tenant, To: m.Me, WhenIdle: whenIdle, Status: models.MoveCopying}
	err := m.DB.Transaction(func(tx *gorm.DB) error {
		// Two at once wait for each other here.
		if tx.Model(&models.Tenant{}).Where("id = ?", tenant).UpdateColumn("server", gorm.Expr("server")).RowsAffected == 0 {
			return ErrNoTenant
		}
		var t models.Tenant
		if err := tx.Select("id", "server").First(&t, tenant).Error; err != nil {
			return err
		}
		if t.Server == m.Me {
			return ErrAlready
		}
		mv.From = t.Server
		var n int64
		// One that was just cancelled may still be clearing up here.
		if err := tx.Model(&models.TenantMove{}).Where("tenant_id = ? AND (status IN ? OR (status = ? AND to_server = ? AND finished_at IS NULL))",
			tenant, models.MoveOpen, models.MoveCancelled, m.Me).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrMoving
		}
		if _, runs := m.Reach(t.Server, tenant); !runs {
			if !evenLost {
				return ErrNotRunning
			}
			mv.WhenIdle = false
		} else if err := tx.Model(&models.TenantExport{}).Where("tenant_id = ? AND status = ?", tenant, models.BackupRunning).Count(&n).Error; err != nil {
			return err
		} else if n > 0 {
			return ErrBusy
		}
		return tx.Create(&mv).Error
	})
	if err != nil {
		return nil, err
	}
	m.carry(mv)
	return &mv, nil
}

// Cancel calls off a move that hasn't switched yet. Any server can.
func Cancel(db *gorm.DB, tenant uint) (bool, error) {
	r := db.Model(&models.TenantMove{}).Where("tenant_id = ? AND status IN ?", tenant, []string{models.MoveCopying, models.MoveWaiting}).
		Updates(map[string]any{"status": models.MoveCancelled, "problem": ""})
	return r.RowsAffected > 0, r.Error
}

// Last is a tenant's latest move, nil when it never moved.
func Last(db *gorm.DB, tenant uint) (*models.TenantMove, error) {
	var mv []models.TenantMove
	if err := db.Where("tenant_id = ?", tenant).Order("id DESC").Limit(1).Find(&mv).Error; err != nil || len(mv) == 0 {
		return nil, err
	}
	return &mv[0], nil
}

// Moving is whether a tenant is on the way to another server, or files of it
// still are.
func Moving(db *gorm.DB, tenant uint) bool {
	var n int64
	db.Model(&models.TenantMove{}).Where("tenant_id = ? AND status IN ?", tenant, models.MoveOpen).Count(&n)
	return n > 0
}

func (m *Mover) sleep(d time.Duration) error {
	select {
	case <-m.ctx.Done():
		return m.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// note writes how the move is, unless it was cancelled or its tenant deleted.
func (m *Mover) note(mv *models.TenantMove, set map[string]any) error {
	r := m.DB.Model(&models.TenantMove{}).Where("id = ? AND status = ?", mv.ID, mv.Status).Updates(set)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		return errOver
	}
	if s, ok := set["status"].(string); ok {
		mv.Status = s
	}
	if p, ok := set["problem"].(string); ok {
		mv.Problem = p
	}
	return nil
}

func (m *Mover) do(mv *models.TenantMove) {
	old, _ := m.Reach(mv.From, mv.TenantID) // nil when it doesn't run
	if mv.Status != models.MoveFinishing {
		err := m.before(mv, &old)
		if m.ctx.Err() != nil {
			return // carried on when this server starts again
		}
		if err != nil {
			m.giveUp(mv, old, err)
			return
		}
	}
	m.after(mv, old)
}

// before copies the files, and makes this server the tenant's home once it
// may.
func (m *Mover) before(mv *models.TenantMove, old *Old) error {
	if mv.Status == models.MoveCancelled {
		return errOver
	}
	if *old != nil {
		if err := m.copyFirst(mv, *old); err != nil {
			return err
		}
	}
	return m.DB.Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&models.Tenant{}).Where("id = ? AND server = ?", mv.TenantID, mv.From).UpdateColumn("server", m.Me)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			return errOver
		}
		now := time.Now()
		r = tx.Model(&models.TenantMove{}).Where("id = ? AND status = ?", mv.ID, mv.Status).
			Updates(map[string]any{"status": models.MoveFinishing, "problem": "", "switched_at": now})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			return errOver
		}
		mv.Status, mv.SwitchedAt = models.MoveFinishing, &now
		return nil
	})
}

// tries is how often in a row the old server may fail before the switch. A
// move that waits for calls to end outlasts a restart there.
const (
	tries     = 3
	idleTries = 40
)

func (m *Mover) copyFirst(mv *models.TenantMove, old Old) error {
	failed, most := 0, tries
	if mv.WhenIdle {
		most = idleTries
	}
	// again counts a failure, and says whether that was one too many.
	again := func(err error) error {
		if failed++; failed >= most || errors.Is(err, peer.ErrNoRoom) {
			return err
		}
		if err := m.note(mv, map[string]any{"problem": err.Error()}); err != nil {
			return err
		}
		return m.sleep(m.Retry)
	}
	copied := time.Time{}
	for {
		if time.Since(copied) > m.Again || copied.IsZero() {
			if err := m.copy(mv, old); err != nil {
				if errors.Is(err, errOver) || m.ctx.Err() != nil {
					return err
				}
				if err := again(err); err != nil {
					return err
				}
				continue
			}
			copied = time.Now()
		}
		if !mv.WhenIdle {
			return nil
		}
		calls, err := old.Calls(m.ctx)
		if err != nil {
			if err := again(err); err != nil {
				return err
			}
			continue
		}
		failed = 0
		if calls == 0 {
			// What came since the last copy follows after the switch.
			return nil
		}
		if mv.Status != models.MoveWaiting {
			err = m.note(mv, map[string]any{"status": models.MoveWaiting})
		} else {
			err = m.note(mv, map[string]any{"problem": ""}) // or it was cancelled
		}
		if err != nil {
			return err
		}
		if err := m.sleep(m.Poll); err != nil {
			return err
		}
	}
}

// copy fetches files, one tenant's at a time. Cancelling the move ends it.
func (m *Mover) copy(mv *models.TenantMove, old interface {
	Copy(ctx context.Context) (int, error)
}) error {
	m.wanting.Add(1)
	select {
	case m.copies <- struct{}{}:
		m.wanting.Add(-1)
	case <-m.ctx.Done():
		m.wanting.Add(-1)
		return m.ctx.Err()
	}
	defer func() { <-m.copies }()
	ctx, stop := context.WithCancel(m.ctx)
	defer stop()
	var over bool
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.Poll):
			}
			var n int64
			if m.DB.Model(&models.TenantMove{}).Where("id = ? AND status = ?", mv.ID, mv.Status).Count(&n).Error == nil && n == 0 {
				over = true
				stop()
				return
			}
		}
	}()
	n, err := old.Copy(ctx)
	stop()
	<-watched
	if over {
		return errOver
	}
	mv.Files += n
	if err == nil && (n > 0 || mv.Problem != "") {
		return m.note(mv, map[string]any{"files": mv.Files, "problem": ""})
	}
	return err
}

// giveUp ends a move that didn't switch. The tenant stays where it was.
func (m *Mover) giveUp(mv *models.TenantMove, old Old, why error) {
	if errors.Is(why, errOver) {
		log.Infof("Tenant %d isn't moved here from %s: the move was called off", mv.TenantID, mv.From)
	} else {
		log.Warnf("Tenant %d couldn't be moved here from %s: %v", mv.TenantID, mv.From, why)
		if err := m.note(mv, map[string]any{"status": models.MoveFailed, "problem": why.Error()}); err != nil && !errors.Is(err, errOver) {
			log.Errorf("A failed move wasn't noted: %v", err)
		}
	}
	if old != nil {
		var home []string
		m.DB.Model(&models.Tenant{}).Where("id = ?", mv.TenantID).Pluck("server", &home)
		if len(home) == 1 && home[0] == mv.From {
			if err := old.Undo(m.ctx); err != nil {
				log.Warnf("Tenant %d: some files copied here for its move are left: %v", mv.TenantID, err)
			}
		}
	}
	m.DB.Model(&models.TenantMove{}).Where("id = ?", mv.ID).Update("finished_at", time.Now())
}

// after makes the tenant work here, and fetches what the old server still has
// of it, however long that takes to come back.
func (m *Mover) after(mv *models.TenantMove, old Old) {
	released := false
	release := func() error {
		if old == nil || released {
			return nil
		}
		if err := old.Release(m.ctx); err != nil {
			return err
		}
		released = true
		return nil
	}
	err := release() // first, so that no trunk signs in from both
	log.Infof("Tenant %d moved here from %s", mv.TenantID, mv.From)
	m.Arrived(mv.TenantID)
	copied := old != nil || m.Copies == nil || m.Copies.Has(mv.TenantID, mv.From)
	for {
		if old == nil && !copied {
			copied = m.fromCopies(mv)
		}
		if err == nil && old != nil {
			// Its last calls write their recordings and voicemail.
			if m.sleep(m.Settle) != nil {
				return
			}
			var left int
			m.Files(mv.TenantID, func() { err = m.copy(mv, old) })
			if err == nil {
				left, err = old.Erase(m.ctx)
			}
			if err == nil && left == 0 {
				m.finish(mv, "")
				return
			}
		}
		if m.ctx.Err() != nil || errors.Is(err, errOver) {
			return
		}
		problem := ""
		if old == nil {
			var n int64
			if m.DB.Model(&models.Server{}).Where("name = ?", mv.From).Count(&n).Error == nil && n == 0 {
				m.finish(mv, fmt.Sprintf("Files that were only on %s didn't come: it was removed", mv.From))
				return
			}
			problem = fmt.Sprintf("%s isn't running. Files that are only there follow when it's back", mv.From)
		} else if err != nil {
			problem = err.Error()
		}
		if problem != mv.Problem {
			if problem != "" {
				log.Warnf("Tenant %d: files from %s: %s", mv.TenantID, mv.From, problem)
			}
			if errors.Is(m.note(mv, map[string]any{"problem": problem}), errOver) {
				return // the tenant was deleted
			}
		}
		if m.sleep(m.Retry) != nil {
			return
		}
		// It may be back, at another address, and is asked to let go again:
		// it may have started without knowing.
		if now, runs := m.Reach(mv.From, mv.TenantID); !runs {
			old, released = nil, false
		} else if old == nil {
			old, released = now, false
		}
		err = release()
	}
}

// fromCopies fetches a lost server's files from the server that keeps copies.
func (m *Mover) fromCopies(mv *models.TenantMove) bool {
	src, ok := m.Copies.From(mv.TenantID, mv.From)
	if !ok {
		return false
	}
	var err error
	m.Files(mv.TenantID, func() { err = m.copy(mv, src) })
	if err == nil {
		err = src.Keep()
	}
	if err != nil {
		if m.ctx.Err() == nil {
			log.Warnf("Tenant %d: the copies of its files don't come yet: %v", mv.TenantID, err)
		}
		return false
	}
	return true
}

func (m *Mover) finish(mv *models.TenantMove, problem string) {
	if err := m.note(mv, map[string]any{"status": models.MoveDone, "problem": problem, "finished_at": time.Now()}); err != nil {
		log.Warnf("Tenant %d: its move is over, but that wasn't noted: %v", mv.TenantID, err)
		return
	}
	log.Infof("Tenant %d: the move from %s is complete, %d files", mv.TenantID, mv.From, mv.Files)
}
