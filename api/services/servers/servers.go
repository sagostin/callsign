// Package servers makes sure one server at a time works against a database, or
// that several share the work. See docs/MULTI_SERVER_DESIGN.md.
package servers

import (
	"callsign/models"
	"callsign/services/peer"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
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

// ErrReplaced means the standby has: with a database and a FreeSWITCH of its
// own, so this one's has to let go of the trunks.
var ErrReplaced = errors.New("the standby has taken over")

// Member is this server among those that use the database.
type Member struct {
	db      *gorm.DB
	name    string
	run     string
	started time.Time
	// The other server of a standby pair, if there is one.
	link *peer.Link
	mu   sync.Mutex
	told peer.Status // what this one tells it
	took bool        // this server was a copy and took over
	// before held the lease in the database this one is a copy of. It can't
	// renew it here, so there is no need to wait for it.
	before string

	shared *sharing // set when it is one of several that work

	stop chan struct{}
	done chan struct{}
	now  func(*gorm.DB) (time.Time, error)

	// Databases are the addresses this server knows databases at.
	Databases string
	// Tell emails the system admins, for a standby; nil when it shouldn't.
	Tell       func(subject, body string) error
	alertAfter time.Duration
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
	return &Member{db: quiet, name: name, run: uuid.NewString(), stop: make(chan struct{}), done: make(chan struct{}), now: databaseTime, alertAfter: AlertAfter}
}

// Pair links this server with the other of a standby pair, at address, and
// answers it on listen.
func (m *Member) Pair(address, listen, key, salt string, roots []peer.Root) error {
	m.told = peer.Status{Name: m.name, StartedAt: time.Now()}
	link, err := peer.New(address, key, salt, roots, m.status, m.heard)
	if err != nil {
		return err
	}
	if err := link.Listen(listen); err != nil {
		return err
	}
	m.link = link
	return nil
}

// TookOver is whether this server was the standby until Wait returned.
func (m *Member) TookOver() bool { return m.took }

func (m *Member) status() peer.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.told
}

func (m *Member) tell(change func(*peer.Status)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.told)
}

// heard keeps the line of the other server, which can't write one itself:
// its database is a copy of this one.
func (m *Member) heard(s peer.Status) {
	if me := m.status(); !me.Working || s.Working || s.Name == "" {
		return
	}
	if s.Name == m.name {
		log.Warnf("The other server is called %q too: give each its own SERVER_NAME", s.Name)
		return
	}
	now, err := m.now(m.db)
	if err == nil {
		err = m.db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&models.Server{Name: s.Name, StartedAt: s.StartedAt, LastSeen: now,
			Standby: true, Note: s.Note, FilesAt: s.Files, FilesProblem: s.FilesProblem}).Error
	}
	if err != nil {
		log.Warnf("Couldn't note how the standby is: %v", err)
	}
}

// look reads which database this is: a copy keeps its id, and its timeline
// goes up when it is made a database of its own.
func (m *Member) look(following bool) error {
	q := `SELECT (pg_control_system()).system_identifier::text AS system, `
	if following {
		q += `(pg_control_checkpoint()).timeline_id::bigint AS timeline`
	} else {
		q += `('x' || substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8))::bit(32)::bigint AS timeline`
	}
	var is struct {
		System   string
		Timeline int64
	}
	if m.db.Dialector.Name() == "postgres" {
		if err := m.db.Raw(q).Scan(&is).Error; err != nil {
			return err
		}
	}
	m.tell(func(s *peer.Status) { s.Following, s.System, s.Timeline = following, is.System, is.Timeline })
	return nil
}

// replaced says why this server's database is out of date: the other server
// has a copy of it that took over. Whether that one works at this moment makes
// no difference: both may be starting.
func replaced(mine, theirs peer.Status) string {
	if theirs.Following || theirs.System != mine.System || theirs.Timeline <= mine.Timeline {
		return ""
	}
	return fmt.Sprintf("%s took over, so this server's database is out of date. Make it a copy again: ./standby.sh join", theirs.Name)
}

// patience is how often a starting server asks one that doesn't answer,
// before it works without knowing.
const patience = 5

// askFirst returns why this server must wait for the other one.
func (m *Member) askFirst(tries *int) string {
	theirs, err := m.link.Ask(context.Background())
	if err == nil && theirs.System == "" {
		err = errors.New("it is starting")
	}
	if err != nil {
		if *tries++; m.took || *tries >= patience {
			return ""
		}
		return "The other server can't say how it is: " + err.Error() + ". Asking a few more times."
	}
	*tries = 0
	mine := m.status()
	why := replaced(mine, theirs)
	if why == "" && theirs.Working && theirs.System != mine.System {
		log.Warnf("%s works with a database of its own, not a copy of this one", theirs.Name)
	}
	m.tell(func(s *peer.Status) { s.Note = why })
	return why
}

// copyEvery is the pause between two copies of the files.
const copyEvery = time.Minute

// copyFiles keeps this standby's files up to date until ctx ends.
func (m *Member) copyFiles(ctx context.Context) {
	for {
		pause := renew
		if theirs, err := m.link.Ask(ctx); err == nil && theirs.Working && theirs.System == m.status().System {
			pause = copyEvery
			began := time.Now()
			n, err := m.link.Copy(ctx)
			if ctx.Err() != nil {
				return
			}
			m.tell(func(s *peer.Status) {
				if s.FilesProblem = ""; err != nil {
					s.FilesProblem = err.Error()
				} else {
					s.Files = &began
				}
			})
			if err != nil {
				log.Warnf("Copying files: %v", err)
			} else if n > 0 {
				log.Infof("Copied %d files from %s", n, theirs.Name)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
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
	copying, stopCopying := context.WithCancel(ctx)
	var copies sync.WaitGroup
	defer func() { stopCopying(); copies.Wait() }()
	migrated, said, tries, started := false, "", 0, false
	for {
		why, err := m.try(&migrated, &tries)
		if m.link != nil && m.status().Following && !started {
			started = true
			copies.Go(func() { m.copyFiles(copying) })
			copies.Go(func() { m.greet(copying) })
			if m.Tell != nil {
				copies.Go(func() {
					m.watchWorking(copying, 30*time.Second, func(ctx context.Context) (string, bool) {
						s, err := m.link.Ask(ctx)
						return s.Name, err == nil && s.Working
					})
				})
			}
		}
		if err == nil && why == "" {
			m.tell(func(s *peer.Status) {
				s.Working, s.Following, s.Note, s.Files, s.FilesProblem = true, false, "", nil, ""
			})
			if m.shared != nil {
				log.Infof("This server (%s) shares the load", m.name)
			} else {
				log.Infof("This server (%s) is the one that works", m.name)
			}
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
func (m *Member) try(migrated *bool, tries *int) (why string, err error) {
	following, err := m.readOnly()
	if err != nil {
		return "", err
	}
	if m.link != nil {
		if err := m.look(following); err != nil {
			return "", err
		}
	}
	if following {
		m.took = true // when this ends
		var l models.ServerLease
		if m.db.Limit(1).Find(&l, row).Error == nil {
			m.before = l.Holder
		}
		return "The database here is a copy of another server's.", nil
	}
	if m.link != nil {
		if why := m.askFirst(tries); why != "" {
			return why, nil
		}
	}
	if !*migrated {
		// Only these: the rest is for the server that works.
		if err := m.db.AutoMigrate(&models.Server{}, &models.ServerLease{}); err != nil {
			return "", err
		}
		*migrated = true
	}
	if m.shared != nil {
		return m.join()
	}
	holder, err := m.take()
	if errors.Is(err, errAlone) {
		return err.Error(), nil
	}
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
		if others, err := m.sharedByOthers(tx, now); err != nil {
			return err
		} else if others {
			return errAlone
		}
		left := l.Holder == "" || l.Holder == m.before
		if !left && l.Holder != m.run && now.Sub(l.RenewedAt) < Lease {
			holder = l.Server
			return nil
		}
		if !left && l.Holder != m.run {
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
	if m.link != nil {
		go m.watch(lost)
	}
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

// watch stops this server when the other one has taken over: this one was cut
// off, not gone, and there would be two.
func (m *Member) watch(lost func(error)) {
	t := time.NewTicker(renew)
	defer t.Stop()
	for {
		if theirs, err := m.link.Ask(context.Background()); err == nil {
			if why := replaced(m.status(), theirs); why != "" {
				lost(fmt.Errorf("%w: %s", ErrReplaced, why))
				return
			}
		}
		select {
		case <-m.stop:
			return
		case <-t.C:
		}
	}
}

// greet tells the working server that this standby is there.
func (m *Member) greet(ctx context.Context) {
	for said := false; ; {
		if _, err := m.link.Ask(ctx); err != nil && !said && ctx.Err() == nil {
			log.Warnf("The other server doesn't answer: %v", err)
			said = true
		} else if err == nil {
			said = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(renew):
		}
	}
}

func (m *Member) renew() error {
	if m.shared != nil {
		return m.tick()
	}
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
	if now, err := m.now(m.db); err == nil && (res.RowsAffected > 0 || m.shared != nil) {
		m.db.Model(&models.Server{}).Where("name = ?", m.name).Updates(map[string]any{"last_seen": now, "stopped_at": now})
	}
}

// answerWaiting tells whoever asks that this server doesn't work, for
// proxies and load balancers to pass it by.
func answerWaiting(addr string) *http.Server {
	s := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Waiting is no fault: whoever only asks whether this runs is told so.
		if !(r.URL.Path == "/api/health" && r.URL.Query().Get("waiting") == "ok") {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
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
	Leads bool   `json:"leads"` // of several that work
	// Tenants live on it, when several share the load.
	Tenants int64 `json:"tenants"`
	// Safe is how the copies of its tenants' files on another server are.
	Safe *Safe `json:"files_copied,omitempty"`
	// NoCalls are the servers it can't pass calls on to.
	NoCalls []string `json:"no_calls_to,omitempty"`
	// Database is how a standby's copy of the database is.
	Database *Copy `json:"database,omitempty"`
}

// Safe is how far the copies of a server's tenant files are.
type Safe struct {
	On      string     `json:"on"`      // the server that keeps them, "" when none does
	Tenants int64      `json:"tenants"` // those copied completely at least once
	At      *time.Time `json:"at"`      // since when all of them are, at least
	Files   int64      `json:"files"`
	Bytes   int64      `json:"bytes"`
	Problem string     `json:"problem"`
}

func safe(db *gorm.DB, home, keeper string) (*Safe, error) {
	out := &Safe{On: keeper}
	if keeper == "" {
		return out, nil
	}
	var rows []models.TenantCopy
	if err := db.Where("server = ? AND from_server = ? AND tenant_id IN (?)", keeper, home,
		db.Model(&models.Tenant{}).Select("id").Where("server = ?", home)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out.Files += int64(r.Files)
		out.Bytes += r.Bytes
		if out.Problem == "" {
			out.Problem = r.Problem
		}
		if r.CopiedAt == nil {
			continue
		}
		out.Tenants++
		if out.At == nil || r.CopiedAt.Before(*out.At) {
			out.At = r.CopiedAt
		}
	}
	return out, nil
}

// Copy is a copy of the database that follows this one.
type Copy struct {
	Connected bool  `json:"connected"`
	Behind    int64 `json:"behind"` // bytes of changes it hasn't got yet
	// Broken is a copy so far behind that what it misses is gone: it has to
	// be made again.
	Broken bool `json:"broken"`
}

// Slot is the place in the database's log that standby.sh keeps for the standby.
const Slot = "callsign_standby"

func databaseCopy(db *gorm.DB, name string) *Copy {
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	var c Copy
	if err := db.Raw(`SELECT
		EXISTS (SELECT 1 FROM pg_stat_replication WHERE application_name = @name AND state = 'streaming') AS connected,
		COALESCE((SELECT max(pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn)) FROM pg_stat_replication WHERE application_name = @name), 0)::bigint AS behind,
		EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name = @slot AND wal_status = 'lost') AS broken`,
		map[string]any{"name": name, "slot": Slot}).Scan(&c).Error; err != nil {
		log.Warnf("Couldn't read how the standby's database is: %v", err)
		return nil
	}
	return &c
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
	keepers, err := models.CopyKeepers(db)
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(all))
	var rest []Listed
	for _, s := range all {
		l := Listed{Server: s}
		if s.Standby {
			l.Database = databaseCopy(db, s.Name)
		}
		if s.Address != "" {
			if err := db.Model(&models.Tenant{}).Where("server = ?", s.Name).Count(&l.Tenants).Error; err != nil {
				return nil, err
			}
			if l.Tenants > 0 && len(all) > 1 {
				if l.Safe, err = safe(db, s.Name, keepers[s.Name]); err != nil {
					return nil, err
				}
			}
			l.Leads = lease.Holder != "" && lease.Server == s.Name && now.Sub(lease.RenewedAt) < Lease
			if live(&s, now) {
				l.State = "working"
				l.NoCalls = strings.FieldsFunc(s.SIPProblems, func(r rune) bool { return r == '\n' })
				out = append(out, l)
				continue
			}
		}
		switch {
		case s.Address == "" && lease.Holder != "" && lease.Server == s.Name && now.Sub(lease.RenewedAt) < Lease:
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

// ErrHasTenants means tenants still live on the server.
var ErrHasTenants = errors.New("tenants live on this server")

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
		if s.Tenants > 0 {
			return ErrHasTenants
		}
		if err := db.Where("server = ?", name).Delete(&models.TenantCopy{}).Error; err != nil {
			return err
		}
		return db.Where("name = ?", name).Delete(&models.Server{}).Error
	}
	return gorm.ErrRecordNotFound
}
