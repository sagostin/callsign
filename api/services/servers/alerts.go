package servers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"callsign/database"
	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// AlertAfter is how long something must be wrong before admins are told,
	// and right again before they're told that. A restart or an upgrade takes
	// less.
	AlertAfter = 5 * time.Minute
	// staleFiles is how old a copy of files that is made every minute may be.
	staleFiles = time.Hour
	// farBehind is how many bytes of changes a copy of the database may miss.
	farBehind = 100 << 20
)

// ErrNoEmail means no email server is set up.
var ErrNoEmail = errors.New("no email server is set up under Global Settings")

// Problem is something wrong with a server or a copy.
type Problem struct {
	Name string // the same for as long as it lasts
	Text string
}

// Problems is what admins should know about the servers in list and the
// database they share.
func Problems(list []Listed, d *Database, now time.Time) (out []Problem) {
	add := func(name, text string, args ...any) { out = append(out, Problem{name, fmt.Sprintf(text, args...)}) }
	up := map[string]bool{}
	sharing := 0
	for _, s := range list {
		up[s.Name] = s.State == "working"
		if s.Address != "" {
			sharing++
		}
	}
	old := func(at *time.Time) bool { return at != nil && now.Sub(*at) > staleFiles }

	for _, s := range list {
		about := func(what string) string { return "server/" + s.Name + "/" + what }
		switch {
		case s.Standby:
			standbyProblems(s, old, func(what, text string, args ...any) { add(about(what), text, args...) })
			continue
		case s.Address == "" || sharing < 2:
			continue
		case s.State == "lost", s.State == "stopped" && s.Tenants > 0:
			text := fmt.Sprintf("%s isn't running, or can't reach the database.", s.Name)
			if s.State == "stopped" {
				text = fmt.Sprintf("%s was stopped and hasn't been started again.", s.Name)
			}
			if s.Tenants > 0 {
				text += fmt.Sprintf(" Its tenants (%d) can't make or get calls. If it won't be back soon, move them to another server.", s.Tenants)
			}
			add(about("down"), "%s", text)
			continue
		case s.State == "waiting":
			continue // it is starting
		}
		var none []string
		for _, other := range s.NoCalls {
			if up[other] { // of one that is down it's clear
				none = append(none, other)
			}
		}
		if len(none) > 0 {
			add(about("calls"), "%s can't send calls to %s. Is FreeSWITCH up there, and SIP (port 5080) open between the servers?", s.Name, strings.Join(none, ", "))
		}
		if c := s.Safe; c != nil && up[c.On] {
			if c.Problem != "" {
				add(about("files"), "Some files of %s's tenants can't be copied to %s: %s.", s.Name, c.On, c.Problem)
			} else if old(c.At) {
				add(about("files"), "The copies on %s of the files of %s's tenants were last brought up to date %s.", c.On, s.Name, when(*c.At))
			}
		}
	}
	if sharing > 1 && d != nil {
		if text := databaseProblem(d); text != "" {
			add("database", "%s", text)
		}
	}
	return out
}

func standbyProblems(s Listed, old func(*time.Time) bool, add func(what, text string, args ...any)) {
	switch {
	case s.Note != "":
		add("note", "%s can't be the standby as it is: %s.", s.Name, strings.TrimSuffix(s.Note, "."))
		return
	case s.Database != nil && s.Database.Broken:
		add("database", "The standby, %s, was away too long and can't catch up. Set it up again: ./standby.sh allow on this server, ./standby.sh join on %s.", s.Name, s.Name)
		return
	case s.State != "waiting":
		add("down", "The standby, %s, hasn't been heard from since %s. If the working server fails now, the standby is missing what came after that.", s.Name, when(s.LastSeen))
		return
	case s.Database != nil && !s.Database.Connected:
		add("database", "The standby, %s, runs, but its database doesn't follow this one, so it gets older. Can it reach port 5432 here?", s.Name)
	case s.Database != nil && s.Database.Behind > farBehind:
		add("database", "The database of the standby, %s, is more than %d MB of changes behind. Is the connection between the servers fast enough?", s.Name, farBehind>>20)
	}
	if s.FilesProblem != "" {
		add("files", "Files can't be copied to the standby, %s: %s.", s.Name, strings.TrimSuffix(s.FilesProblem, "."))
	} else if old(s.FilesAt) {
		add("files", "The standby, %s, last had all files %s.", s.Name, when(*s.FilesAt))
	}
}

// databaseProblem is about the copy of a database that several servers share.
// Without one that was set up, nothing is wrong.
func databaseProblem(d *Database) string {
	var lost, outdated []string
	for _, h := range d.Hosts {
		switch h.State {
		case "lost":
			lost = append(lost, h.Host)
		case "outdated":
			outdated = append(outdated, h.Host)
		}
	}
	again := "./standby.sh allow-database on the server with the database, ./standby.sh join-database on the other."
	switch {
	case len(outdated) > 0:
		return fmt.Sprintf("The database has no copy: another took the place of the one on %s, which is out of date. Make it the copy: %s", strings.Join(outdated, ", "), again)
	case d.Copy != nil && d.Copy.Broken:
		return "The copy of the database was away too long and can't catch up. Set it up again: " + again
	case len(lost) > 0:
		return fmt.Sprintf("The database has no copy that is up to date: the one on %s doesn't answer.", strings.Join(lost, ", "))
	case d.Copy != nil && !d.Copy.Connected:
		return "The copy of the database doesn't follow it, so it gets older. Is its server up, and can it reach port 5432 on the one with the database?"
	case d.Copy != nil && d.Copy.Behind > farBehind:
		return fmt.Sprintf("The copy of the database is more than %d MB of changes behind. Is the connection between the servers fast enough?", farBehind>>20)
	}
	return ""
}

func when(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04 UTC") }

// Alerts tells system admins by email of what is wrong with the servers and
// their copies, and when it is over.
type Alerts struct {
	DB   *gorm.DB
	Set  *database.Set
	URL  string // of the admin site, "" when it isn't known
	Send func(to, subject, body string) error

	now    func() time.Time
	failed string // why the last email couldn't be sent, once in the log
}

// Check is called every minute on the server that does what is done once.
func (a *Alerts) Check(ctx context.Context) {
	list, err := List(a.DB)
	if err != nil {
		log.Warnf("Server alerts: %v", err)
		return
	}
	now := time.Now()
	if a.now != nil {
		now = a.now()
	}
	at, err := databaseTime(a.DB) // the clock the servers' lines are by
	if err != nil {
		log.Warnf("Server alerts: %v", err)
		return
	}
	if a.now != nil {
		at = now
	}
	var d *Database
	if len(list) > 1 {
		d = Databases(ctx, a.DB, a.Set)
	}
	a.follow(Problems(list, d, at), now)
}

// follow compares what is wrong with what was.
func (a *Alerts) follow(problems []Problem, now time.Time) {
	var rows []models.ServerAlert
	if err := a.DB.Order("since, name").Find(&rows).Error; err != nil {
		log.Warnf("Server alerts: %v", err)
		return
	}
	var begun, over []models.ServerAlert
	for _, r := range rows {
		i := slices.IndexFunc(problems, func(p Problem) bool { return p.Name == r.Name })
		if i < 0 {
			if now.Sub(r.Seen) < AlertAfter {
				continue // it may come back
			}
			if r.Told == nil {
				a.DB.Delete(&r)
			} else {
				over = append(over, r)
			}
			continue
		}
		if r.Told == nil && now.Sub(r.Seen) > AlertAfter {
			r.Since = now // nobody looked in between
		}
		r.Text, r.Seen = problems[i].Text, now
		problems = slices.Delete(problems, i, i+1)
		if err := a.DB.Save(&r).Error; err != nil {
			log.Warnf("Server alerts: %v", err)
			return
		}
		if r.Told == nil && now.Sub(r.Since) >= AlertAfter {
			begun = append(begun, r)
		}
	}
	for _, p := range problems {
		if err := a.DB.Create(&models.ServerAlert{Name: p.Name, Text: p.Text, Since: now, Seen: now}).Error; err != nil {
			log.Warnf("Server alerts: %v", err)
		}
	}
	if len(begun) == 0 && len(over) == 0 {
		return
	}

	var b strings.Builder
	subject := "CallSign: a problem with the servers is over"
	if len(begun) > 0 {
		subject = "CallSign: a problem with the servers"
		for _, r := range begun {
			fmt.Fprintf(&b, "%s\n\n", r.Text)
		}
	}
	if len(over) > 0 {
		b.WriteString("No longer the case:\n\n")
		for _, r := range over {
			fmt.Fprintf(&b, "- %s\n", r.Text)
		}
		b.WriteString("\n")
	}
	if a.URL != "" {
		fmt.Fprintf(&b, "How the servers are now: %s/system/infrastructure\n", a.URL)
	} else {
		b.WriteString("System > Servers in the admin site shows how they are now.\n")
	}
	if err := TellAdmins(a.DB, a.Send, subject, b.String()); err != nil {
		if err.Error() != a.failed { // tried again each time
			log.Warnf("System admins couldn't be told of a problem with the servers: %v. %s", err, strings.ReplaceAll(b.String(), "\n", " "))
			a.failed = err.Error()
		}
		return
	}
	a.failed = ""
	for _, r := range begun {
		a.DB.Model(&r).Update("told", now)
	}
	for _, r := range over {
		a.DB.Delete(&r)
	}
}

// TellAdmins emails every system admin. It fails when none could be.
func TellAdmins(db *gorm.DB, send func(to, subject, body string) error, subject, body string) error {
	to, err := AdminEmails(db)
	if err != nil {
		return err
	}
	if len(to) == 0 {
		return errors.New("no system admin has an email address")
	}
	sent := false
	for _, addr := range to {
		if e := send(addr, subject, body); e != nil {
			err = e
		} else {
			sent = true
		}
	}
	if sent {
		return nil
	}
	return err
}

// AdminEmails are the addresses of the system admins who may sign in.
func AdminEmails(db *gorm.DB) (to []string, err error) {
	return to, db.Model(&models.User{}).Distinct("email").Where("role = ? AND enabled = ? AND email <> ''", models.RoleSystemAdmin, true).Pluck("email", &to).Error
}

// watchWorking has a standby tell admins when the working server is silent:
// nobody else can. ask is how that one is.
func (m *Member) watchWorking(ctx context.Context, every time.Duration, ask func(context.Context) (name string, working bool)) {
	name, heard, told, right, failed := "", time.Now(), false, time.Time{}, ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		n, working := ask(ctx)
		if ctx.Err() != nil {
			return
		}
		if n != "" {
			name = n
		}
		now := time.Now()
		subject, body := "", ""
		if working {
			if heard = now; !told {
				continue
			}
			if right.IsZero() {
				right = now
			}
			if now.Sub(right) < m.alertAfter {
				continue
			}
			subject = "CallSign: the working server is back"
			body = fmt.Sprintf("%s, the standby, hears from %s again.\n", m.name, name)
		} else {
			right = time.Time{}
			if told || now.Sub(heard) < m.alertAfter {
				continue
			}
			other := name
			if other == "" {
				other = "the working server"
			}
			subject = "CallSign: the working server doesn't answer"
			body = fmt.Sprintf("%s, the standby, hasn't heard from %s since %s.\n\n"+
				"If that server is down, phones can't call. To have the standby take its place, run ./standby.sh takeover on %s.\n\n"+
				"If phones still work, only the connection between the two is broken. Don't take over then, but mend it: until then the standby gets no files, and maybe no changes.\n",
				m.name, other, when(heard), m.name)
		}
		if err := m.Tell(subject, body); err != nil {
			if err.Error() != failed {
				log.Warnf("System admins couldn't be told %q: %v", subject, err)
				failed = err.Error()
			}
			continue
		}
		told, failed, right = !working, "", time.Time{}
	}
}
