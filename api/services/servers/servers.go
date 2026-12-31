// Package servers makes sure one server at a time works against a database.
// The others wait. See docs/MULTI_SERVER_DESIGN.md.
package servers

import (
	"callsign/models"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	// Lease is how long a working server may be silent before another one
	// takes its place.
	Lease = 20 * time.Second
	renew = 5 * time.Second
	retry = 2 * time.Second
	row   = 1 // the lease's id
)

// ErrLost means another server has taken over.
var ErrLost = errors.New("another server has taken over")

// Member is this server among those that use the database.
type Member struct {
	db      *gorm.DB
	name    string
	run     string
	started time.Time
	stop    chan struct{}
	done    chan struct{}
	now     func(*gorm.DB) (time.Time, error)
}

// Name is what this server is called: SERVER_NAME, or the machine's name.
func Name(set string) string {
	if set = strings.TrimSpace(set); set != "" {
		return set
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		return host
	}
	return "server"
}

// New is a member that doesn't work yet; see Wait.
func New(db *gorm.DB, name string) *Member {
	// Asked every few seconds: only its errors are worth a line.
	quiet := db.Session(&gorm.Session{NewDB: true, Logger: logger.Default.LogMode(logger.Error)})
	return &Member{db: quiet, name: name, run: uuid.NewString(), stop: make(chan struct{}), done: make(chan struct{}), now: databaseTime}
}

// databaseTime is the database's clock, the one every server shares.
func databaseTime(db *gorm.DB) (time.Time, error) {
	if db.Dialector.Name() != "postgres" {
		return time.Now(), nil
	}
	var t time.Time
	return t, db.Raw("SELECT clock_timestamp()").Scan(&t).Error
}

// readOnly is whether the database is a copy that follows another one.
func (m *Member) readOnly() (bool, error) {
	if m.db.Dialector.Name() != "postgres" {
		return false, nil
	}
	var following bool
	return following, m.db.Raw("SELECT pg_is_in_recovery()").Scan(&following).Error
}

// Wait returns once this server is the one that works. Until then it changes
// nothing but its own line in the list of servers, and answers on addr that it
// is waiting.
func (m *Member) Wait(ctx context.Context, addr string) error {
	var web *http.Server
	defer func() {
		if web != nil {
			web.Close()
		}
	}()
	migrated, said := false, ""
	for {
		why, err := m.try(&migrated)
		if err == nil && why == "" {
			log.Infof("This server (%s) is the one that works", m.name)
			return nil
		}
		if err != nil {
			why = "The database can't be asked: " + err.Error()
		}
		if why != said {
			log.Warnf("Waiting. %s", why)
			said = why
		}
		if web == nil {
			web = answerWaiting(addr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
	}
}

// try takes the lease, or says why it can't.
func (m *Member) try(migrated *bool) (why string, err error) {
	following, err := m.readOnly()
	if err != nil {
		return "", err
	}
	if following {
		return "The database here is a copy of another server's.", nil
	}
	if !*migrated {
		// Only these: the rest is for the server that works.
		if err := m.db.AutoMigrate(&models.Server{}, &models.ServerLease{}); err != nil {
			return "", err
		}
		*migrated = true
	}
	holder, err := m.take()
	if err != nil {
		return "", err
	}
	if holder == "" {
		return "", nil
	}
	if holder == m.name {
		return fmt.Sprintf("A server called %q works already, or stopped without saying so. If it's another one, give each its own SERVER_NAME.", holder), nil
	}
	if err := m.seen(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is the server that works.", holder), nil
}

// take gives this run the lease, or returns the server that has it.
func (m *Member) take() (holder string, err error) {
	if err := m.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.ServerLease{ID: row}).Error; err != nil {
		return "", err
	}
	err = m.db.Transaction(func(tx *gorm.DB) error {
		var l models.ServerLease
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&l, row).Error; err != nil {
			return err
		}
		now, err := m.now(tx)
		if err != nil {
			return err
		}
		if l.Holder != "" && l.Holder != m.run && now.Sub(l.RenewedAt) < Lease {
			holder = l.Server
			return nil
		}
		if l.Holder != "" && l.Holder != m.run {
			log.Warnf("%s hasn't been heard from since %s: this server takes its place", l.Server, l.RenewedAt.Format(time.RFC3339))
		}
		return tx.Model(&l).Select("Holder", "Server", "Epoch", "RenewedAt").
			Updates(models.ServerLease{Holder: m.run, Server: m.name, Epoch: l.Epoch + 1, RenewedAt: now}).Error
	})
	if err == nil && holder == "" {
		err = m.seen()
	}
	return holder, err
}

// seen keeps this server's line in the list up to date.
func (m *Member) seen() error {
	now, err := m.now(m.db)
	if err != nil {
		return err
	}
	if m.started.IsZero() {
		m.started = now
	}
	return m.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&models.Server{Name: m.name, StartedAt: m.started, LastSeen: now}).Error
}

// Keep renews the lease until Release, and calls lost if another server has
// taken it. A database that can't be reached changes nothing: no other server
// can take the lease there either.
func (m *Member) Keep(lost func(error)) {
	defer close(m.done)
	t := time.NewTicker(renew)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
		err := m.renew()
		if errors.Is(err, ErrLost) {
			lost(err)
			return
		}
		if err != nil {
			log.Warnf("The database didn't hear from this server: %v", err)
		}
	}
}

func (m *Member) renew() error {
	now, err := m.now(m.db)
	if err != nil {
		return err
	}
	res := m.db.Model(&models.ServerLease{}).Where("id = ? AND holder = ?", row, m.run).Update("renewed_at", now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrLost
	}
	return m.seen()
}

// Release gives the lease back, so the next server needn't wait for it to run
// out. Keep has to be running.
func (m *Member) Release() {
	select {
	case <-m.stop:
		return
	default:
		close(m.stop)
	}
	select {
	case <-m.done:
	case <-time.After(renew):
	}
	res := m.db.Model(&models.ServerLease{}).Where("id = ? AND holder = ?", row, m.run).Update("holder", "")
	if res.Error != nil {
		log.Warnf("Couldn't tell the other servers that this one stops: %v", res.Error)
		return
	}
	if now, err := m.now(m.db); err == nil && res.RowsAffected > 0 {
		m.db.Model(&models.Server{}).Where("name = ?", m.name).Updates(map[string]any{"last_seen": now, "stopped_at": now})
	}
}

// answerWaiting tells whoever asks that this server doesn't work, for
// proxies and load balancers to pass it by.
func answerWaiting(addr string) *http.Server {
	s := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "standby", "error": "This server is waiting; another one works"})
	})}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		log.Warnf("Waiting without answering on %s: %v", addr, err)
		return s
	}
	go s.Serve(l)
	return s
}

// ---------- The Servers page ----------

// Listed is a server as the Servers page shows it.
type Listed struct {
	models.Server
	State string `json:"state"` // working, waiting, stopped or lost
}

// List is every server that has used the database, the working one first.
func List(db *gorm.DB) ([]Listed, error) {
	now, err := databaseTime(db)
	if err != nil {
		return nil, err
	}
	var lease models.ServerLease
	if err := db.Limit(1).Find(&lease, row).Error; err != nil {
		return nil, err
	}
	var all []models.Server
	if err := db.Order("name").Find(&all).Error; err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(all))
	var rest []Listed
	for _, s := range all {
		l := Listed{Server: s}
		switch {
		case lease.Holder != "" && lease.Server == s.Name && now.Sub(lease.RenewedAt) < Lease:
			l.State = "working"
			out = append(out, l)
			continue
		case s.StoppedAt != nil:
			l.State = "stopped"
		case now.Sub(s.LastSeen) < Lease:
			l.State = "waiting"
		default:
			l.State = "lost"
		}
		rest = append(rest, l)
	}
	return append(out, rest...), nil
}

// ErrInUse means the server still runs.
var ErrInUse = errors.New("this server is running")

// Forget takes a server that no longer runs off the list.
func Forget(db *gorm.DB, name string) error {
	all, err := List(db)
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.Name != name {
			continue
		}
		if s.State == "working" || s.State == "waiting" {
			return ErrInUse
		}
		return db.Where("name = ?", name).Delete(&models.Server{}).Error
	}
	return gorm.ErrRecordNotFound
}
