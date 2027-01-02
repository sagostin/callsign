// Package tollguard counts the calls tenants place through carriers as they
// happen, and tells people when one reaches a call limit (models.CallLimit).
// Refusing calls past a limit isn't done here but where calls are routed
// (models.PickRule).
package tollguard

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/events"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// Every is how often calls that go on are looked at, for the minutes.
	Every = 30 * time.Second
	// settle is how long a call may be new before the switch is asked
	// whether it still has it.
	settle = time.Minute
	// tellFor is how long an email that can't be sent is tried again.
	tellFor = 6 * time.Hour
)

// Guard counts the calls of one server's switch.
type Guard struct {
	DB     *gorm.DB
	Server string // this server's name
	// API asks the switch.
	API func(string) (string, error)
	// Email sends with the tenant's email settings, System to all system
	// admins.
	Email  func(tenantID uint, to, subject, body string) error
	System func(subject, body string) error
	URL    string // of the admin site, "" when it isn't known

	now    func() time.Time
	failed string // why the last email couldn't be sent, once in the log
}

func (g *Guard) time() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// Leg takes one event of a leg to a carrier.
func (g *Guard) Leg(leg esl.OutsideLeg) {
	c := leg.Call
	c.Server = g.Server
	row := models.OutsideCall{}
	found := g.DB.Where("call_id = ? AND number = ?", c.CallID, c.Number).Limit(1).Find(&row)
	if found.Error != nil {
		log.WithError(found.Error).Warn("Call limits: a call couldn't be counted")
		return
	}
	isNew := found.RowsAffected == 0
	switch {
	case isNew && leg.Ended:
		// Nothing was heard of it before, so how long it was isn't known.
		c.EndedAt = &leg.At
	case !isNew && row.LegID != c.LegID && !leg.Ended:
		// The next trunk, after one that failed.
		row.LegID, row.EndedAt = c.LegID, nil
	case !isNew && row.LegID != c.LegID:
		return // the end of the one before it
	}
	if isNew {
		if err := g.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&c).Error; err != nil {
			log.WithError(err).Warn("Call limits: a call couldn't be counted")
			return
		}
		row = c
	}
	if leg.Answered && row.AnsweredAt == nil {
		row.AnsweredAt = &leg.At
	}
	if leg.Ended {
		end(&row, leg.At)
	}
	if err := g.DB.Model(&models.OutsideCall{}).Where("id = ?", row.ID).
		Updates(map[string]any{"leg_id": row.LegID, "answered_at": row.AnsweredAt, "ended_at": row.EndedAt, "seconds": row.Seconds}).Error; err != nil {
		log.WithError(err).Warn("Call limits: a call couldn't be counted")
	}
	if isNew || leg.Ended {
		g.note(&row)
	}
}

func end(c *models.OutsideCall, at time.Time) {
	c.EndedAt = &at
	if c.AnsweredAt != nil {
		c.Seconds = max(0, int(at.Sub(*c.AnsweredAt).Seconds()))
	}
}

// note sees whether the call has its extension or tenant reach a limit.
func (g *Guard) note(c *models.OutsideCall) {
	hits, err := models.NoteLimits(g.DB, c, g.time())
	if err != nil {
		log.WithError(err).Warn("Call limits: couldn't be checked")
	}
	for i := range hits {
		h := &hits[i]
		rule := h.Rule()
		log.WithFields(log.Fields{"tenant": h.TenantID, "extension": h.Extension, "limit": rule.Text(), "action": h.Action}).Warn("Call limit reached")
		events.Publish(g.DB, h.TenantID, events.CallLimitReached, map[string]any{"extension": h.Extension, "limit": rule.Text(),
			"calls": h.Calls, "minutes": h.Minutes, "last_number": h.LastNumber, "stopped": h.Action == models.LimitStop},
			events.Options{OrderKey: fmt.Sprintf("limit:%d", h.ID)})
	}
	if len(hits) > 0 {
		go g.Tell()
	}
}

// Run looks at calls that go on, ends those the switch no longer has, and
// sends what couldn't be sent.
func (g *Guard) Run(stop <-chan struct{}) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			g.Sweep()
		}
	}
}

// Sweep is one round of Run.
func (g *Guard) Sweep() {
	now := g.time()
	var live []models.OutsideCall
	if err := g.DB.Where("server = ? AND ended_at IS NULL", g.Server).Order("id").Find(&live).Error; err != nil {
		log.WithError(err).Warn("Call limits: couldn't read the calls that go on")
		return
	}
	for i := range live {
		c := &live[i]
		if now.Sub(c.StartedAt) > settle {
			// Its end is missed when the switch or the API restarts.
			out, err := g.API("uuid_exists " + c.LegID)
			if err == nil && strings.TrimSpace(out) == "false" {
				g.DB.Model(&models.OutsideCall{}).Where("id = ? AND leg_id = ? AND ended_at IS NULL", c.ID, c.LegID).Update("ended_at", now)
				continue
			}
		}
		if c.AnsweredAt != nil {
			g.note(c)
		}
	}
	g.DB.Where("started_at < ? AND ended_at IS NOT NULL", now.AddDate(0, 0, -models.OutsideCallDays)).Delete(&models.OutsideCall{})
	g.Tell()
}

// Tell emails about the limits reached that nobody was told of yet. Each is
// told once, whichever server gets to it.
func (g *Guard) Tell() {
	now := g.time()
	var hits []models.CallLimitHit
	if err := g.DB.Where("told_at IS NULL AND at > ?", now.Add(-tellFor)).Order("tenant_id, id").Find(&hits).Error; err != nil {
		log.WithError(err).Warn("Call limits: couldn't read what to tell")
		return
	}
	byTenant := map[uint][]models.CallLimitHit{}
	for _, h := range hits {
		if g.DB.Model(&models.CallLimitHit{}).Where("id = ? AND told_at IS NULL", h.ID).Update("told_at", now).RowsAffected == 1 {
			byTenant[h.TenantID] = append(byTenant[h.TenantID], h)
		}
	}
	for id, hits := range byTenant {
		if err := g.tell(id, hits); err != nil {
			if err.Error() != g.failed {
				log.WithError(err).WithField("tenant", id).Warn("Call limits: nobody could be told by email")
				g.failed = err.Error()
			}
			for _, h := range hits {
				g.DB.Model(&models.CallLimitHit{}).Where("id = ?", h.ID).Update("told_at", nil)
			}
			continue
		}
		g.failed = ""
	}
}

// tell emails the tenant's admins, and system admins about the provider's
// limits. It fails when nobody got it.
func (g *Guard) tell(tenantID uint, hits []models.CallLimitHit) error {
	var t models.Tenant
	if err := g.DB.Select("id", "name", "settings").First(&t, tenantID).Error; err != nil {
		return nil // deleted meanwhile
	}
	zone := models.TenantLocation(g.DB, tenantID)
	message := func(hits []models.CallLimitHit, page string) (subject, body string) {
		var b strings.Builder
		stopped := false
		for i := range hits {
			h := &hits[i]
			rule := h.Rule()
			fmt.Fprintf(&b, "%s, by %s. The limit is %s.\n", h.Text(g.DB), h.At.In(zone).Format("Jan 2, 3:04 PM MST"), rule.Text())
			fmt.Fprintf(&b, "Last number called: %s\n", h.LastNumber)
			if h.Action == models.LimitStop {
				stopped = true
				b.WriteString("More such calls are refused now, until earlier ones are older than the limit's time, or an admin allows them again. Calls that were going on weren't cut off. Emergency calls always go out.\n")
			} else {
				b.WriteString("This limit only warns. Calls still go out.\n")
			}
			b.WriteString("\n")
		}
		b.WriteString("If nobody there made these calls, someone may have their password. Change the extension's passwords, and sign its phones in again.\n")
		if g.URL != "" {
			fmt.Fprintf(&b, "\nLimits, and what reached them: %s%s\n", g.URL, page)
		}
		subject = "Call limit reached at " + t.Name
		if stopped {
			subject = "Calls stopped at a limit at " + t.Name
		}
		return subject, b.String()
	}

	var provider []models.CallLimitHit
	for _, h := range hits {
		if h.Provider {
			provider = append(provider, h)
		}
	}
	var problem error = errors.New("no admin has an email address")
	sent := false
	if len(provider) > 0 {
		subject, body := message(provider, "/system/call-limits")
		if err := g.System(subject, body); err != nil {
			problem = err
		} else {
			sent = true
		}
	}
	var to []string
	g.DB.Model(&models.User{}).Distinct("email").Where("tenant_id = ? AND role = ? AND enabled = ? AND email <> ''", tenantID, models.RoleTenantAdmin, true).Pluck("email", &to)
	subject, body := message(hits, fmt.Sprintf("/t/%d/admin/call-limits", tenantID))
	for _, addr := range to {
		if err := g.Email(tenantID, addr, subject, body); err != nil {
			problem = err
		} else {
			sent = true
		}
	}
	if sent {
		return nil
	}
	return problem
}
