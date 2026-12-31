// Package database connects to the one of several PostgreSQL servers that is
// the main one: the others are copies of it that can take its place.
//
// Two can each say they are the main one, when a lost one comes back after
// its copy took over. PostgreSQL counts up a number, the timeline, each time a
// copy is made a database of its own, so the higher one is right. The highest
// seen is kept on disk, so that a server doesn't go back to an old database
// when that is the only one it reaches.
package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	log "github.com/sirupsen/logrus"
)

// Every is the pause between two looks at the databases, and patience how
// long one may take to answer.
const (
	Every    = 3 * time.Second
	patience = 3 * time.Second
)

// Settings are what all of them are reached with.
type Settings struct {
	Hosts                           []string
	Port, User, Password, Name, SSL string
	Seen                            string // the file that keeps the highest timeline
}

// Split reads a list of addresses, separated by commas.
func Split(list string) (hosts []string) {
	for _, h := range strings.Split(list, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// State is how one of the databases is.
type State struct {
	Host      string
	Err       error // it doesn't answer
	Following bool  // it is a copy
	System    string
	Timeline  int64
	Changed   *time.Time // when a copy's last change was made
}

// seen is what is kept on disk.
type seen struct {
	System   string `json:"system"`
	Timeline int64  `json:"timeline"`
}

// Set is the databases, and which of them is in use.
type Set struct {
	s   Settings
	ask func(ctx context.Context, host string) State

	mu      sync.Mutex
	seen    seen
	current string
	said    string
	conns   map[net.Conn]string // open ones, with their host
}

// New reads what was seen before; Find has to follow.
func New(s Settings) (*Set, error) {
	d := &Set{s: s, conns: map[net.Conn]string{}}
	d.ask = d.state
	b, err := os.ReadFile(s.Seen)
	if err == nil {
		err = json.Unmarshal(b, &d.seen)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s, which says which database is the latest, can't be read: %w", s.Seen, err)
	}
	return d, nil
}

func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (d *Set) config(host string) (*pgx.ConnConfig, error) {
	return pgx.ParseConfig(fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		quote(host), quote(d.s.Port), quote(d.s.User), quote(d.s.Password), quote(d.s.Name), quote(d.s.SSL)))
}

// connect opens a connection to one of them, whatever it is.
func (d *Set) connect(ctx context.Context, host string) (*pgx.Conn, error) {
	c, err := d.config(host)
	if err != nil {
		return nil, err
	}
	return pgx.ConnectConfig(ctx, c)
}

func (d *Set) state(ctx context.Context, host string) State {
	s := State{Host: host}
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	conn, err := d.connect(ctx, host)
	if err != nil {
		s.Err = err
		return s
	}
	defer conn.Close(context.Background())
	// A main database's control file has the new timeline only after a while,
	// its log at once.
	s.Err = conn.QueryRow(ctx, `SELECT pg_is_in_recovery(), (SELECT system_identifier::text FROM pg_control_system()),
		CASE WHEN pg_is_in_recovery() THEN (SELECT timeline_id::bigint FROM pg_control_checkpoint())
		ELSE ('x' || substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8))::bit(32)::bigint END,
		pg_last_xact_replay_timestamp()`).Scan(&s.Following, &s.System, &s.Timeline, &s.Changed)
	return s
}

// States asks all of them at once.
func (d *Set) States(ctx context.Context) []State {
	out := make([]State, len(d.s.Hosts))
	var wg sync.WaitGroup
	for i, h := range d.s.Hosts {
		wg.Go(func() { out[i] = d.ask(ctx, h) })
	}
	wg.Wait()
	return out
}

// Outdated is whether s is a main database that another took the place of, or
// isn't one of these at all.
func (d *Set) Outdated(s State) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return s.Err == nil && !s.Following && d.seen.System != "" && (s.System != d.seen.System || s.Timeline < d.seen.Timeline)
}

// Current is the one in use, "" before Find.
func (d *Set) Current() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.current
}

// pick is which of them is the main one.
func pick(states []State, known seen, current string) (State, error) {
	var best *State
	var why []string
	for i := range states {
		s := &states[i]
		switch {
		case s.Err != nil:
			why = append(why, s.Host+" doesn't answer")
		case s.Following:
			why = append(why, s.Host+" is a copy that hasn't taken over")
		case known.System != "" && s.System != known.System:
			why = append(why, s.Host+" is another database than the one used so far")
		case s.Timeline < known.Timeline:
			why = append(why, s.Host+" is out of date, as another took its place")
		// Nothing is known yet: the first is the main one, unless another was
		// a copy that took over. A new, empty database must not be taken for it.
		case known.System == "" && i > 0 && s.Timeline < 2:
			why = append(why, s.Host+" never was a copy")
		case best == nil || s.Timeline > best.Timeline || s.Timeline == best.Timeline && s.Host == current:
			if best != nil && best.System != s.System {
				return State{}, fmt.Errorf("%s and %s are different databases, not copies of each other", best.Host, s.Host)
			}
			best = s
		}
	}
	if best == nil {
		return State{}, errors.New("no main database: " + strings.Join(why, "; "))
	}
	return *best, nil
}

// use goes over to the main one of them.
func (d *Set) use(states []State) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	best, err := pick(states, d.seen, d.current)
	if err != nil {
		return err
	}
	if now := (seen{best.System, best.Timeline}); now != d.seen {
		if err := keep(d.s.Seen, now); err != nil {
			log.Errorf("Which database is the latest couldn't be written down, so after a restart this server may use an old one: %v", err)
		}
		d.seen = now
	}
	if best.Host != d.current {
		if d.current != "" {
			log.Warnf("The database is on %s now, no longer on %s", best.Host, d.current)
		}
		d.current = best.Host
		// Whatever waits for a machine that is gone would wait for minutes.
		for c, host := range d.conns {
			if host != d.current {
				c.Close()
			}
		}
	}
	return nil
}

func keep(path string, s seen) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// tries is how often one that doesn't answer is asked at the start: it may be
// the one that took over.
const tries = 4

// Find looks which is the main one. It takes some seconds when one of them
// doesn't answer.
func (d *Set) Find(ctx context.Context) error {
	for n := 1; ; n++ {
		states := d.States(ctx)
		if n == tries || !slices.ContainsFunc(states, func(s State) bool { return s.Err != nil }) {
			return d.use(states)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(Every / 3):
		}
	}
}

// Look asks once, without waiting for one that doesn't answer.
func (d *Set) Look(ctx context.Context) error { return d.use(d.States(ctx)) }

// Watch keeps looking until ctx ends.
func (d *Set) Watch(ctx context.Context) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		said := ""
		if err := d.Look(ctx); err != nil {
			said = err.Error()
		}
		if said != d.said && ctx.Err() == nil {
			if d.said = said; said != "" {
				log.Errorf("Nothing can be saved or looked up: %s", said)
			} else {
				log.Info("The database answers again")
			}
		}
	}
}

// tracked is a connection that is closed when its database isn't the main one
// any more.
type tracked struct {
	net.Conn
	d *Set
}

func (c *tracked) Close() error {
	c.d.mu.Lock()
	delete(c.d.conns, c.Conn)
	c.d.mu.Unlock()
	return c.Conn.Close()
}

// Open is a pool of connections to the one in use.
func (d *Set) Open() (*sql.DB, error) {
	configs := map[string]*pgx.ConnConfig{}
	for _, host := range d.s.Hosts {
		c, err := d.config(host)
		if err != nil {
			return nil, err
		}
		configs[host] = c
	}
	dialer := &net.Dialer{Timeout: patience, KeepAlive: 10 * time.Second}
	return stdlib.OpenDB(*configs[d.s.Hosts[0]],
		stdlib.OptionBeforeConnect(func(_ context.Context, c *pgx.ConnConfig) error {
			host := d.Current()
			if host == "" {
				return errors.New("it isn't known which database is the main one")
			}
			*c = *configs[host].Copy()
			c.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				d.mu.Lock()
				defer d.mu.Unlock()
				if d.current != host {
					conn.Close()
					return nil, fmt.Errorf("%s isn't the main database any more", host)
				}
				d.conns[conn] = host
				return &tracked{conn, d}, nil
			}
			return nil
		}),
		stdlib.OptionResetSession(func(_ context.Context, c *pgx.Conn) error {
			if c.Config().Host != d.Current() {
				return driver.ErrBadConn
			}
			return nil
		}),
	), nil
}

// Promote makes the copy at host a database of its own, the main one.
func (d *Set) Promote(ctx context.Context, host string) error {
	conn, err := d.connect(ctx, host)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	var done bool
	if err := conn.QueryRow(ctx, "SELECT pg_promote(true, 60)").Scan(&done); err != nil {
		return err
	}
	if !done {
		return errors.New("it didn't finish within a minute; run this again to see whether it has")
	}
	// The times in it are by the old machine's clock. By this one's, a server
	// that is gone could seem to run, or one that runs seem gone. And servers
	// look up again what they all use, as the last changes may be missing.
	for _, q := range []string{
		"UPDATE servers SET last_seen = LEAST(last_seen, clock_timestamp())",
		"UPDATE server_leases SET renewed_at = clock_timestamp(), changes = changes + 1",
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			log.Warnf("The list of servers wasn't brought up to date: %v", err)
		}
	}
	return nil
}
