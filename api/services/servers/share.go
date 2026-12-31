package servers

import (
	"callsign/models"
	"callsign/services/peer"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Several servers can share one database, each working for its own tenants
// (models.Here). Then the lease is only for who leads: does what must happen
// once for all, and keeps the files that every server has.

// sharing is what a member has when it shares the load.
type sharing struct {
	address string // where the others reach this one
	link    *peer.Link
	copies  bool // it keeps copies of another's tenant files

	mu      sync.Mutex
	led     time.Time // when the lease was last renewed
	ready   bool      // has the shared files, so it may lead
	changes int64     // the last change this server knows of
	changed chan struct{}
}

// Share makes this member one of several that work at once. The others reach
// it at address; link answers them. With copies it keeps those of another's
// tenant files.
func (m *Member) Share(address string, link *peer.Link, copies bool) error {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return fmt.Errorf("SERVER_ADDRESS: %w", err)
	}
	m.shared = &sharing{address: address, link: link, copies: copies, changed: make(chan struct{}, 1)}
	return nil
}

// Name is what this server is called.
func (m *Member) Name() string { return m.name }

// Leading is whether this server does what must happen once for all servers.
// One that works alone always does.
func (m *Member) Leading() bool {
	if m.shared == nil {
		return true
	}
	m.shared.mu.Lock()
	defer m.shared.mu.Unlock()
	// By its own clock: cut off from the database, it stops in time.
	return time.Since(m.shared.led) < Lease-renew
}

func live(s *models.Server, now time.Time) bool {
	return s.StoppedAt == nil && now.Sub(s.LastSeen) < Lease
}

// locked runs f with the lease's row locked, so servers join one by one.
func (m *Member) locked(f func(tx *gorm.DB, l *models.ServerLease, now time.Time) error) error {
	if err := m.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ServerLease{ID: row}).Error; err != nil {
		return err
	}
	return m.db.Transaction(func(tx *gorm.DB) error {
		var l models.ServerLease
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&l, row).Error; err != nil {
			return err
		}
		now, err := m.now(tx)
		if err != nil {
			return err
		}
		return f(tx, &l, now)
	})
}

// join makes this server one of those that share the load, or says why it
// can't yet.
func (m *Member) join() (why string, err error) {
	err = m.locked(func(tx *gorm.DB, l *models.ServerLease, now time.Time) error {
		var all []models.Server
		if err := tx.Find(&all).Error; err != nil {
			return err
		}
		byName := map[string]*models.Server{}
		for i := range all {
			byName[all[i].Name] = &all[i]
		}
		if was := byName[l.Server]; l.Holder != "" && l.Holder != m.run && now.Sub(l.RenewedAt) < Lease && (was == nil || was.Address == "") {
			why = fmt.Sprintf("%s works alone. Set SERVER_ADDRESS there too, and start it again", l.Server)
			return nil
		}
		if me := byName[m.name]; me != nil && me.Run != "" && me.Run != m.run && live(me, now) {
			why = fmt.Sprintf("A server called %q works already, or stopped without saying so. If it's another one, give each its own SERVER_NAME", m.name)
			return nil
		}
		homeless, err := homeless(tx)
		if err != nil {
			return err
		}
		if homeless > 0 && l.Server != "" && l.Server != m.name {
			why = fmt.Sprintf("The tenants are on %s, which has to join first: set SERVER_ADDRESS there and start it. If this is that server, set SERVER_NAME=%s", l.Server, l.Server)
			return nil
		}
		m.started = now
		if err := m.write(tx, now); err != nil {
			return err
		}
		// Whoever led last has the shared files. If it's gone for good, it is
		// taken off the list, and then anyone may lead.
		m.shared.mu.Lock()
		m.shared.ready = l.Server == "" || l.Server == m.name || byName[l.Server] == nil
		m.shared.changes = l.Changes
		m.shared.mu.Unlock()
		return m.lead(tx, l, now)
	})
	return why, err
}

// homeless counts tenants that have no server yet.
func homeless(tx *gorm.DB) (int64, error) {
	mig := tx.Migrator()
	if !mig.HasTable("tenants") {
		return 0, nil
	}
	var n int64
	q := tx.Table("tenants")
	if mig.HasColumn(&models.Tenant{}, "server") {
		q = q.Where("server = ''")
	}
	return n, q.Count(&n).Error
}

// Adopt gives this server the tenants, trunks and files that have none: those
// from when it worked alone. The tables have to be up to date.
func (m *Member) Adopt() error {
	if m.shared == nil {
		return nil
	}
	for _, t := range []any{&models.Tenant{}, &models.Gateway{}, &models.Backup{}, &models.TenantExport{}, &models.TenantImport{}} {
		if err := m.db.Unscoped().Model(t).Where("server = ''").UpdateColumn("server", m.name).Error; err != nil {
			return err
		}
	}
	return nil
}

func (m *Member) write(tx *gorm.DB, now time.Time) error {
	return tx.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&models.Server{Name: m.name, StartedAt: m.started, LastSeen: now, Address: m.shared.address, Copies: m.shared.copies, Databases: m.Databases, Run: m.run}).Error
}

// lead renews the lease, or takes it when nobody has it.
func (m *Member) lead(tx *gorm.DB, l *models.ServerLease, now time.Time) error {
	s := m.shared
	s.mu.Lock()
	defer s.mu.Unlock()
	began := time.Now()
	switch {
	case l.Holder == m.run:
	case l.Holder != "" && now.Sub(l.RenewedAt) < Lease:
		return nil
	case !s.ready:
		// Taking over without the shared files would empty them everywhere.
		var n int64
		if err := tx.Model(&models.Server{}).Where("name = ?", l.Server).Count(&n).Error; err != nil || n > 0 {
			return err
		}
		s.ready = true
		fallthrough
	default:
		log.Infof("This server (%s) leads: it does what is done once for all", m.name)
		l.Epoch++
	}
	err := tx.Model(l).Select("Holder", "Server", "Epoch", "RenewedAt").
		Updates(models.ServerLease{Holder: m.run, Server: m.name, Epoch: l.Epoch, RenewedAt: now}).Error
	if err == nil {
		s.led = began
	}
	return err
}

// tick keeps this server's line and the lease up to date.
func (m *Member) tick() error {
	return m.locked(func(tx *gorm.DB, l *models.ServerLease, now time.Time) error {
		res := tx.Model(&models.Server{}).Where("name = ? AND run = ?", m.name, m.run).Updates(map[string]any{"last_seen": now, "stopped_at": nil})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrLost
		}
		m.shared.mu.Lock()
		if l.Changes != m.shared.changes {
			m.shared.changes = l.Changes
			select {
			case m.shared.changed <- struct{}{}:
			default:
			}
		}
		m.shared.mu.Unlock()
		return m.lead(tx, l, now)
	})
}

// Changed tells the other servers that something all of them use has changed.
func (m *Member) Changed() {
	if m.shared == nil {
		return
	}
	err := m.locked(func(tx *gorm.DB, l *models.ServerLease, _ time.Time) error {
		if err := tx.Model(l).Update("changes", l.Changes+1).Error; err != nil {
			return err
		}
		m.shared.mu.Lock()
		defer m.shared.mu.Unlock()
		if m.shared.changes == l.Changes-1 || m.shared.changes == l.Changes {
			m.shared.changes = l.Changes // its own: nothing to look up
		}
		return nil
	})
	if err != nil {
		log.Warnf("The other servers weren't told of a change: %v", err)
	}
}

// Follow calls refresh when another server changed something all use, and
// copies the files every server has from the one that leads: every minute, and
// after a change. around runs each copy.
func (m *Member) Follow(ctx context.Context, refresh func(), around func(copy func())) {
	for changed := false; ; {
		if !m.Leading() {
			around(func() { m.copyShared(ctx) })
		}
		if changed {
			refresh()
		}
		pause := copyEvery
		if m.shared.mu.Lock(); !m.shared.ready {
			pause = renew
		}
		m.shared.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
			changed = false
		case <-m.shared.changed:
			changed = true
		}
	}
}

func (m *Member) copyShared(ctx context.Context) {
	leader, address := m.Leader()
	if leader == "" || leader == m.name || address == "" {
		return
	}
	n, err := m.shared.link.At(address).Copy(ctx)
	if err != nil {
		log.Warnf("Shared files couldn't be copied from %s: %v", leader, err)
		return
	}
	if n > 0 {
		log.Infof("Copied %d shared files from %s", n, leader)
	}
	m.shared.mu.Lock()
	m.shared.ready = true
	m.shared.mu.Unlock()
}

// Leader is the server that leads now, and where to reach it.
func (m *Member) Leader() (name, address string) {
	var l models.ServerLease
	now, err := m.now(m.db)
	if err != nil || m.db.Limit(1).Find(&l, row).Error != nil || l.Holder == "" || now.Sub(l.RenewedAt) >= Lease {
		return "", ""
	}
	address, _ = m.Address(l.Server)
	return l.Server, address
}

// Address is where to reach a server that shares the load. It's false for one
// that doesn't run.
func (m *Member) Address(name string) (string, bool) {
	var s models.Server
	now, err := m.now(m.db)
	if err != nil || m.db.Where("name = ?", name).Limit(1).Find(&s).Error != nil || s.Address == "" || !live(&s, now) {
		return "", false
	}
	return s.Address, true
}

// Others are the other servers that share the load and run, with where to
// reach them.
func (m *Member) Others() map[string]string {
	var all []models.Server
	now, err := m.now(m.db)
	if err != nil || m.db.Where("address <> '' AND name <> ?", m.name).Find(&all).Error != nil {
		return nil
	}
	out := map[string]string{}
	for i := range all {
		if live(&all[i], now) {
			out[all[i].Name] = all[i].Address
		}
	}
	return out
}

// Roomiest is the running server with the fewest extensions, for a new tenant.
func (m *Member) Roomiest() string {
	now, err := m.now(m.db)
	if err != nil {
		return m.name
	}
	var rows []struct {
		models.Server
		Extensions int64
	}
	if err := m.db.Model(&models.Server{}).Select(`servers.*, (SELECT count(*) FROM extensions e JOIN tenants t ON t.id = e.tenant_id
		WHERE t.server = servers.name AND e.deleted_at IS NULL AND t.deleted_at IS NULL) AS extensions`).
		Where("address <> ''").Order("extensions, name").Find(&rows).Error; err != nil {
		log.Warnf("Couldn't tell which server has the most room: %v", err)
		return m.name
	}
	for i := range rows {
		if live(&rows[i].Server, now) {
			return rows[i].Name
		}
	}
	return m.name
}

// Do sends a request on to another server's API.
func (m *Member) Do(address string, req *http.Request) (*http.Response, error) {
	return m.shared.link.At(address).Do(req)
}

// LinkTo is the link to another server that runs, for its tenants' files.
func (m *Member) LinkTo(name string) (*peer.Link, bool) {
	address, ok := m.Address(name)
	if !ok {
		return nil, false
	}
	return m.shared.link.At(address), true
}

// SetTenants gives the other servers what answers for this one's tenants, and
// the copies it keeps, nil when it keeps none.
func (m *Member) SetTenants(t peer.Tenants, c *peer.Copies) { m.shared.link.SetTenants(t, c) }

// Dial opens a connection to another server's API, for a socket.
func (m *Member) Dial(ctx context.Context, address string) (net.Conn, error) {
	return m.shared.link.At(address).Dial(ctx)
}

// Alone keeps other servers from bringing the tables up to date until the
// function it returns is called.
func (m *Member) Alone(ctx context.Context) (func(), error) {
	if m.shared == nil || m.db.Dialector.Name() != "postgres" {
		return func() {}, nil
	}
	db, err := m.db.DB()
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	const key = 0x63616c6c // "call"
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		conn.Close()
		return nil, err
	}
	return func() {
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", key); err != nil {
			log.Warnf("Other servers may have to wait: %v", err)
		}
		conn.Close()
	}, nil
}

// errAlone is why a server that works alone can't.
var errAlone = errors.New("others share the load on this database. Set SERVER_ADDRESS here too")

// sharedByOthers is whether servers that share the load run on this database.
func (m *Member) sharedByOthers(tx *gorm.DB, now time.Time) (bool, error) {
	var all []models.Server
	if err := tx.Where("address <> '' AND name <> ?", m.name).Find(&all).Error; err != nil {
		return false, err
	}
	for i := range all {
		if live(&all[i], now) {
			return true, nil
		}
	}
	return false, nil
}
