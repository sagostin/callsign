// Package alerts tells admins when callers wait too long in a queue, a trunk
// stops working or an address is banned for attacking, and when that is
// over. Each is told once, however long it lasts. Trouble with the servers
// themselves is in services/servers.
package alerts

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// Every is how often those who wait in queues are looked at; the rest
	// is every second or fourth time.
	Every = 15 * time.Second
	// unseen is how long something may go unnoticed (the API was stopped)
	// before it counts as starting again.
	unseen = 5 * time.Minute
	// forgotten is how long it stays when nobody can say whether it's over.
	forgotten = 24 * time.Hour
	// tellFor is how long an email that can't be sent is tried again, and
	// again how long after each try.
	tellFor = 6 * time.Hour
	again   = time.Minute
)

// Watcher looks at one server's queues and trunks.
type Watcher struct {
	DB *gorm.DB
	// API asks the switch.
	API func(string) (string, error)
	// Leading is whether this server does what is done once.
	Leading func() bool
	// Problem is why a trunk can't work, "" when nothing is known.
	Problem func(trunk uint) string
	// Email sends with the tenant's email settings, System with the provider's.
	Email  func(tenantID uint, to, subject, body string) error
	System func(to, subject, body string) error
	// Admins are the provider's admins.
	Admins func() ([]string, error)
	URL    string // of the admin site, "" when it isn't known

	now    func() time.Time
	rounds int
	wait   time.Time // no emails until then, after one that failed
	failed string    // why, once in the log

	mu   sync.Mutex
	legs map[string]*lately // by trunk
}

type state int

const (
	unknown state = iota // nobody can say now
	fine
	bad
)

// finding is how one thing is now.
type finding struct {
	models.Alert // what it is, and what to say when it's bad
	state        state
	after, clear time.Duration // how long it must be bad, or fine, to be told
	// from is when the time it's about began: today, for a day's figure.
	// What started before is dropped, and it's told once since then.
	from time.Time
}

func (w *Watcher) time() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// Run looks until stop.
func (w *Watcher) Run(stop <-chan struct{}) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			w.Look()
		}
	}
}

// Look is one round of Run.
func (w *Watcher) Look() {
	look := func(what, server string, kinds []string, find func(time.Time) ([]finding, error)) {
		now := w.time()
		found, err := find(now)
		if err == nil {
			err = w.follow(server, kinds, found, now)
		}
		if err != nil {
			log.WithError(err).Warnf("Alerts: %s couldn't be looked at", what)
		}
	}
	here := models.ThisServer()
	look("queues", here, []string{models.AlertQueueWait}, w.waits)
	if w.rounds%2 == 0 {
		look("trunks", here, []string{models.AlertTrunk}, w.trunks)
	}
	if w.rounds%4 == 0 {
		look("today's queue calls", here, []string{models.AlertQueueShare}, w.shares)
		if w.Leading == nil || w.Leading() {
			look("banned addresses", "", []string{models.AlertAttack, models.AlertGuessing}, w.attacks)
			w.DB.Where("over_at < ?", w.time().AddDate(0, 0, -models.AlertDays)).Delete(&models.Alert{})
		}
	}
	w.rounds++
	w.Tell()
}

// follow compares how things are with how they were. What was wrong and isn't
// in found any more (a queue deleted, its alert turned off) ends unsaid.
func (w *Watcher) follow(server string, kinds []string, found []finding, now time.Time) error {
	var open []models.Alert
	if err := w.DB.Where("server = ? AND kind IN ? AND over_at IS NULL", server, kinds).Find(&open).Error; err != nil {
		return err
	}
	drop := func(a *models.Alert) error {
		if a.RaisedAt == nil {
			return w.DB.Delete(a).Error
		}
		return w.DB.Model(a).Updates(map[string]any{"over_at": now, "over_told": now}).Error
	}
	for _, f := range found {
		i := slices.IndexFunc(open, func(a models.Alert) bool { return a.Kind == f.Kind && a.Ref == f.Ref })
		var a *models.Alert
		if i >= 0 {
			was := open[i]
			open = slices.Delete(open, i, i+1)
			if a = &was; was.Since.Before(f.from) {
				if err := drop(a); err != nil {
					return err
				}
				a = nil
			}
		}
		var err error
		switch {
		case f.state == bad && a == nil:
			if !f.from.IsZero() {
				var n int64
				w.DB.Model(&models.Alert{}).Where("server = ? AND kind = ? AND ref = ? AND since >= ? AND raised_at IS NOT NULL", server, f.Kind, f.Ref, f.from).Count(&n)
				if n > 0 {
					continue
				}
			}
			a = &f.Alert
			a.Server, a.Since, a.Seen = server, now, now
			if f.after == 0 {
				a.RaisedAt = &now
			}
			err = w.DB.Create(a).Error
		case f.state == bad:
			if a.RaisedAt == nil && now.Sub(a.Seen) > unseen {
				a.Since = now
			}
			a.Title, a.Text, a.Over, a.Link, a.Also = f.Title, f.Text, f.Over, f.Link, f.Also
			a.Seen, a.FineSince = now, nil
			if a.RaisedAt == nil && now.Sub(a.Since) >= f.after {
				a.RaisedAt = &now
			}
			err = w.DB.Save(a).Error
		case a == nil:
		case f.state == unknown:
			if now.Sub(a.Seen) > forgotten {
				err = drop(a)
			}
		case a.RaisedAt == nil:
			err = drop(a)
		case f.clear == 0 || a.FineSince != nil && now.Sub(*a.FineSince) >= f.clear:
			err = w.DB.Model(a).Updates(map[string]any{"over_at": now, "over": f.Over}).Error
		case a.FineSince == nil:
			err = w.DB.Model(a).Update("fine_since", now).Error
		}
		if err != nil {
			return err
		}
	}
	for i := range open {
		if err := drop(&open[i]); err != nil {
			return err
		}
	}
	return nil
}

// Tell emails about what this server saw and nobody was told of yet.
func (w *Watcher) Tell() {
	now := w.time()
	if now.Before(w.wait) {
		return
	}
	servers := []string{models.ThisServer()}
	if w.Leading == nil || w.Leading() {
		servers = append(servers, "")
	}
	var list []models.Alert
	// One that was over before anyone was told isn't worth an email.
	if err := w.DB.Where("server IN ? AND ((told_at IS NULL AND over_at IS NULL AND raised_at > ?) OR (told_at IS NOT NULL AND over_told IS NULL AND over_at > ?))",
		servers, now.Add(-tellFor), now.Add(-tellFor)).Order("id").Find(&list).Error; err != nil {
		log.WithError(err).Warn("Alerts: couldn't read what to tell")
		return
	}
	byTenant := map[uint][]models.Alert{}
	for _, a := range list {
		byTenant[a.TenantID] = append(byTenant[a.TenantID], a)
	}
	for _, id := range slices.Sorted(maps.Keys(byTenant)) {
		w.tell(id, byTenant[id], now)
	}
}

// tell sends each person one email about all of a tenant's alerts that
// concern them, or the provider's (0).
func (w *Watcher) tell(tenantID uint, list []models.Alert, now time.Time) {
	type reader struct {
		to     string
		system bool // of the provider's
	}
	var order []reader
	parts := map[reader][]models.Alert{}
	add := func(r reader, a models.Alert) {
		if _, ok := parts[r]; !ok {
			order = append(order, r)
		}
		if !slices.ContainsFunc(parts[r], func(b models.Alert) bool { return b.ID == a.ID }) {
			parts[r] = append(parts[r], a)
		}
	}
	var t models.Tenant
	var admins, providers []string
	var err error
	if tenantID > 0 {
		if err = w.DB.Select("id", "name").First(&t, tenantID).Error; err == nil {
			admins, err = models.TenantAdminEmails(w.DB, tenantID)
		}
	}
	if err == nil {
		providers, err = w.Admins()
	}
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) { // the tenant was deleted
			log.WithError(err).Warn("Alerts: couldn't read whom to tell")
		}
		return
	}
	sent, problem := map[uint]bool{}, map[uint]error{}
	for _, a := range list {
		for _, to := range admins {
			add(reader{to: to}, a)
		}
		also, _ := models.ReadEmails(a.Also)
		for _, to := range also {
			add(reader{to: to}, a)
		}
		if tenantID == 0 || a.Kind == models.AlertGuessing {
			for _, to := range providers {
				if !slices.Contains(admins, to) {
					add(reader{to: to, system: true}, a)
				}
			}
		}
	}
	for _, r := range order {
		subject, body := w.message(t, parts[r], r.system)
		send := func() error { return w.Email(tenantID, r.to, subject, body) }
		if r.system {
			send = func() error { return w.System(r.to, subject, body) }
		}
		err := send()
		for _, a := range parts[r] {
			if err == nil {
				sent[a.ID] = true
			} else {
				problem[a.ID] = err
			}
		}
	}
	for _, a := range list {
		if err := problem[a.ID]; err != nil && !sent[a.ID] {
			w.wait = now.Add(again)
			if err.Error() != w.failed {
				log.WithError(err).WithField("tenant", tenantID).Warnf("Alerts: nobody could be told by email: %s. %s", a.Title, a.Text)
				w.failed = err.Error()
			}
			continue
		}
		// With nobody to tell, the bell still shows it.
		col := "told_at"
		if a.OverAt != nil {
			col = "over_told"
		}
		w.DB.Model(&models.Alert{}).Where("id = ?", a.ID).Update(col, now)
		if sent[a.ID] {
			w.failed = ""
		}
	}
}

func (w *Watcher) message(t models.Tenant, list []models.Alert, system bool) (subject, body string) {
	var b strings.Builder
	var begun, over []models.Alert
	for _, a := range list {
		if a.OverAt != nil {
			over = append(over, a)
		} else {
			begun = append(begun, a)
		}
	}
	link := func(a models.Alert) {
		if w.URL == "" {
			return
		}
		path := a.Link
		if t.ID != 0 {
			path = fmt.Sprintf("/t/%d%s", t.ID, path)
		}
		fmt.Fprintf(&b, "%s%s\n", w.URL, path)
	}
	for _, a := range begun {
		fmt.Fprintf(&b, "%s\n\n%s\n", a.Title, a.Text)
		link(a)
		b.WriteString("\n")
	}
	if len(begun) > 0 {
		b.WriteString("You'll get one more email when this is over.\n")
	}
	if len(over) > 0 {
		if len(begun) > 0 {
			b.WriteString("\nResolved:\n\n")
		}
		for _, a := range over {
			fmt.Fprintf(&b, "%s It started %s.\n", a.Over, a.Since.In(models.TenantLocation(w.DB, t.ID)).Format("Jan 2, 3:04 PM MST"))
			link(a)
		}
	}
	switch {
	case len(begun) == 1:
		subject = begun[0].Title
	case len(begun) > 1:
		subject = fmt.Sprintf("%s, and %d more", begun[0].Title, len(begun)-1)
	case len(over) == 1:
		subject = "Resolved: " + over[0].Title
	default:
		subject = fmt.Sprintf("Resolved: %s, and %d more", over[0].Title, len(over)-1)
	}
	if t.ID != 0 {
		subject += " (" + t.Name + ")"
	}
	return subject, b.String()
}
