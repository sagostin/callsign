package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/services/backup"
	"callsign/services/passon"
	"callsign/services/peer"
	"callsign/services/servers"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const takeoverUsage = `Usage: callsign-api takeover [--yes] [--force]

Makes this standby the server that works. Run it on the standby, when the
other server is lost or was stopped.

  --yes    don't ask first
  --force  even though the other server still works
`

// withPort is the address of a server's link, with the usual port when it has
// none.
func withPort(address string) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	return net.JoinHostPort(strings.Trim(address, "[]"), "8090")
}

// sharedFolders are the folders a standby copies: those a backup takes.
func sharedFolders() []peer.Root {
	var out []peer.Root
	for _, r := range backup.DefaultRoots() {
		out = append(out, peer.Root{Name: r.Name, Path: r.Path, Skip: r.Skip})
	}
	return out
}

// pairUp links this server with the other one of a standby pair.
func pairUp(m *servers.Member, cfg *config.Config) error {
	return m.Pair(withPort(cfg.PeerAddress), cfg.PeerListen, cfg.EncryptionKey, cfg.EncryptionSalt, sharedFolders())
}

// shareLoad makes this one of several servers that work at once.
func shareLoad(m *servers.Member, cfg *config.Config) error {
	var shared []peer.Root
	for _, r := range sharedFolders() {
		switch r.Name { // the others are tenants', on their own server
		case "shared-audio", "server-music", "replaced-prompts":
			shared = append(shared, r)
		}
	}
	shared = append(shared, peer.Root{Name: "firmware", Path: cfg.FirmwarePath})
	link, err := peer.New("", cfg.EncryptionKey, cfg.EncryptionSalt, shared, nil, nil)
	if err != nil {
		return err
	}
	link.API = passon.Receiver(ownAPI(cfg))
	if err := link.Listen(cfg.PeerListen); err != nil {
		return err
	}
	if err := models.SignCalls(cfg.EncryptionKey, cfg.EncryptionSalt); err != nil {
		return err
	}
	models.ShareLoad(m.Name())
	return m.Share(withPort(cfg.ServerAddress), link, cfg.KeepCopies)
}

// ownAPI is where this API answers, from this machine.
func ownAPI(cfg *config.Config) string {
	host := cfg.ServerHost
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, cfg.ServerPort)
}

func switchAddress(cfg *config.Config) string {
	return net.JoinHostPort(cfg.FreeSwitchHost, strconv.Itoa(cfg.FreeSwitchPort))
}

// switchRuns is whether FreeSWITCH is up already.
func switchRuns(cfg *config.Config) bool {
	c, err := net.DialTimeout("tcp", switchAddress(cfg), 2*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// restartSwitch starts FreeSWITCH again once this API answers. It was running
// while this server waited, so it has read none of its settings; and it has no
// calls yet.
func restartSwitch(cfg *config.Config) {
	for {
		resp, err := http.Get("http://" + ownAPI(cfg) + "/api/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(time.Second)
	}
	if err := sendSwitch(cfg, "fsctl shutdown now restart"); err != nil {
		log.Errorf("FreeSWITCH was running while this server waited and couldn't be started again (%v). Restart it, or phones can't sign in", err)
		return
	}
	log.Info("FreeSWITCH was running while this server waited: started again with its settings")
}

// sendSwitch gives FreeSWITCH a command that ends it. It goes without
// answering, so an answer is only waited for briefly.
func sendSwitch(cfg *config.Config, cmd string) error {
	sent, done := make(chan struct{}), make(chan error, 1)
	go func() {
		conn, err := eventsocket.Dial(switchAddress(cfg), cfg.FreeSwitchPassword)
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		close(sent)
		if _, err = conn.Send("api " + cmd); err == io.EOF {
			err = nil
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
	}
	select {
	case <-sent:
		return nil
	default:
		return errors.New("it doesn't answer")
	}
}

// takeoverMain runs "callsign-api takeover …" and returns the exit code.
func takeoverMain(cfg *config.Config, args []string, in io.Reader, out io.Writer) int {
	log.SetLevel(log.ErrorLevel)
	fs := flag.NewFlagSet("takeover", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprint(out, takeoverUsage) }
	yes := fs.Bool("yes", false, "")
	force := fs.Bool("force", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	db, err := models.InitDB(cfg)
	if err != nil {
		fmt.Fprintf(out, "This server's database can't be reached: %v\n", err)
		return 1
	}
	var other *peer.Status
	if cfg.PeerAddress != "" {
		link, err := peer.New(withPort(cfg.PeerAddress), cfg.EncryptionKey, cfg.EncryptionSalt, nil,
			func() peer.Status { return peer.Status{} }, func(peer.Status) {})
		if err != nil {
			fmt.Fprintln(out, err)
			return 1
		}
		if s, err := link.Ask(context.Background()); err == nil {
			other = &s
		}
	}
	db = db.Session(&gorm.Session{Logger: logger.Discard}) // its lines aren't for the person who reads this
	return takeover(standbyDB{db, servers.Name(cfg.ServerName)}, other, *yes, *force, in, out)
}

// standby is what the takeover does with the database.
type standby interface {
	following() (bool, error)
	// ages are when the last change arrived, and the last copy of the files.
	ages() (change, files *time.Time)
	promote() error
}

func takeover(db standby, other *peer.Status, yes, force bool, in io.Reader, out io.Writer) int {
	is, err := db.following()
	if err != nil {
		fmt.Fprintf(out, "Can't take over: %v\n", err)
		return 1
	}
	if !is {
		fmt.Fprintln(out, "This server isn't a standby: its database is its own, not a copy.")
		return 1
	}
	if other != nil && other.Working && !force {
		fmt.Fprintf(out, "%s still works. Stop it first (docker compose stop, there), so nothing it still does is lost.\nIf it can't be stopped, --force takes over anyway; it stops itself when it hears of it.\n", other.Name)
		return 1
	}
	change, files := db.ages()
	fmt.Fprintf(out, "The last change to the database arrived %s.\nThe files were last copied %s.\nAnything newer that only the other server has is lost.\n", ago(change), ago(files))
	if !yes {
		fmt.Fprint(out, "Type TAKEOVER to make this the server that works: ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		if strings.TrimSpace(line) != "TAKEOVER" {
			fmt.Fprintln(out, "Stopped: nothing was changed.")
			return 1
		}
	}
	if err := db.promote(); err != nil {
		fmt.Fprintf(out, "The database couldn't be made this server's own: %v\n", err)
		return 1
	}
	fmt.Fprint(out, `This server takes over now; it can need up to a minute.
Next:
  1. Point the domains at this server, or move the address to it.
  2. Tell carriers that send calls to an address, unless they have this one.
  3. Don't start the other server with its old address. It waits when it can
     reach this one; make it a copy again with ./standby.sh join.
`)
	return 0
}

func ago(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "at a time that isn't known"
	}
	return time.Since(*t).Round(time.Second).String() + " ago"
}

type standbyDB struct {
	db   *gorm.DB
	name string
}

func (s standbyDB) following() (is bool, err error) {
	return is, s.db.Raw("SELECT pg_is_in_recovery()").Scan(&is).Error
}

func (s standbyDB) ages() (change, files *time.Time) {
	var at sql.NullTime
	if s.db.Raw("SELECT pg_last_xact_replay_timestamp()").Scan(&at).Error == nil && at.Valid {
		change = &at.Time
	}
	var me models.Server
	if s.db.Where("name = ?", s.name).Limit(1).Find(&me).Error == nil {
		files = me.FilesAt
	}
	return change, files
}

func (s standbyDB) promote() error {
	var done bool
	if err := s.db.Raw("SELECT pg_promote(true, 60)").Scan(&done).Error; err != nil {
		return err
	}
	if !done {
		return fmt.Errorf("it didn't finish within a minute; run this again to see whether it has")
	}
	return nil
}
