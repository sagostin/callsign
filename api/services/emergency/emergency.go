// Package emergency tells a tenant's people when someone dials an emergency
// number: by email, by text, and as the call.emergency event. It never
// touches the call itself, which goes out whatever happens here.
package emergency

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/events"
	"callsign/services/messaging"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Call is an emergency call as the phone system saw it.
type Call struct {
	TenantID  uint
	CallID    string
	Number    string // what was dialled
	Extension string // or the number the call came from
	At        time.Time
}

// Notifier sends the alerts.
type Notifier struct {
	DB *gorm.DB
	// SendEmail and SendText send one alert.
	SendEmail func(tenantID uint, to, subject, body string) error
	SendText  func(tenantID uint, from, to, body string) error
	// Retry is how long to wait before each further try of an email.
	Retry []time.Duration
	// RecordDelay is how long after a call record to check that the live
	// event raised the alert.
	RecordDelay time.Duration

	// Recorded is called once a call is stored: from then on calls from
	// outside get in whatever the tenant's line limit.
	Recorded func()

	mu sync.Mutex
}

// New makes a Notifier that sends through the tenant's mail server and
// numbers.
func New(db *gorm.DB, mailer *email.Service, texts *messaging.Manager) *Notifier {
	n := &Notifier{DB: db, Retry: []time.Duration{5 * time.Second, 30 * time.Second}, RecordDelay: 5 * time.Second}
	n.SendEmail = func(tenantID uint, to, subject, body string) error {
		var t models.Tenant
		db.Select("id", "settings").First(&t, tenantID)
		svc := mailer.ForTenant(t.Settings)
		if svc == nil {
			return fmt.Errorf("no email server is set up")
		}
		return svc.Send(to, subject, body, "")
	}
	n.SendText = func(tenantID uint, from, to, body string) error {
		if texts == nil {
			return fmt.Errorf("texting isn't set up")
		}
		if messaging.OptedOut(db, tenantID, messaging.E164(db, tenantID, from), messaging.E164(db, tenantID, to)) {
			return messaging.ErrOptedOut
		}
		// The plan's text limits and the texting switch don't hold up an emergency.
		return texts.Send(messaging.Outbound{TenantID: tenantID, From: from, To: to, Body: body, AutoReply: true, Emergency: true})
	}
	return n
}

// Raise records an emergency call and tells the tenant's people, once per
// call. It returns when every alert is sent or has failed.
func (n *Notifier) Raise(c Call) {
	n.mu.Lock()
	row, isNew := n.record(c)
	n.mu.Unlock()
	if !isNew {
		return
	}
	if n.Recorded != nil {
		n.Recorded()
	}
	log.WithFields(log.Fields{"tenant": c.TenantID, "extension": row.Extension, "number": row.Number, "call": row.CallID}).Warn("Emergency number dialled")

	data := map[string]interface{}{"call_id": row.CallID, "number": row.Number, "extension": row.Extension,
		"callback": row.Callback, "test": row.Test()}
	if row.CallerName != "" {
		data["caller_name"] = row.CallerName
	}
	if row.Address != "" {
		data["location"] = map[string]string{"name": row.LocationName, "address": row.Address}
	}
	events.Publish(n.DB, c.TenantID, events.CallEmergency, data, events.Options{OrderKey: "call:" + row.CallID})

	subject, body, text := message(row, models.ZoneOfNumber(n.DB, c.TenantID, row.Extension))
	a := models.EmergencyAlertsOf(n.DB, c.TenantID)
	n.send(c.TenantID, a, subject, body, text, n.Retry, func(ds []models.EmergencyDelivery) {
		if err := n.DB.Model(row).Select("Deliveries").Updates(&models.EmergencyCall{Deliveries: ds}).Error; err != nil {
			log.WithError(err).Error("Emergency alert: could not record who was told")
		}
	})
}

// FromRecord raises the alert from a call's record, unless the live event
// already has: that one is missed while the phone system's event connection
// is down.
func (n *Notifier) FromRecord(c Call, ended time.Time) {
	time.Sleep(n.RecordDelay)
	var seen int64
	err := n.DB.Model(&models.EmergencyCall{}).Where("call_id = ? OR (tenant_id = ? AND started_at BETWEEN ? AND ?)",
		c.CallID, c.TenantID, c.At.Add(-2*time.Second), ended.Add(2*time.Second)).Count(&seen).Error
	if err == nil && seen > 0 {
		return
	}
	n.Raise(c)
}

// Test sends a test alert to everyone on the list and reports how each went.
func (n *Notifier) Test(tenantID uint, a models.EmergencyAlerts) []models.EmergencyDelivery {
	at := time.Now().In(models.TenantLocation(n.DB, tenantID)).Format("Jan 2 at 3:04 PM MST")
	var out []models.EmergencyDelivery
	n.send(tenantID, a, "Test of the emergency call alert",
		"This is a test, sent "+at+". Nobody has dialled an emergency number.\n\nYou are on the list of people told when someone does.\n",
		"TEST: you will be texted here when someone dials an emergency number. Nobody has.", nil,
		func(ds []models.EmergencyDelivery) { out = ds })
	return out
}

// record stores the call. isNew is false when it was already there.
func (n *Notifier) record(c Call) (*models.EmergencyCall, bool) {
	row := &models.EmergencyCall{TenantID: c.TenantID, CallID: c.CallID, StartedAt: c.At, Number: c.Number, Extension: c.Extension}
	if row.StartedAt.IsZero() {
		row.StartedAt = time.Now()
	}
	var ext *models.Extension
	var e models.Extension
	if n.DB.Where("tenant_id = ? AND extension = ?", c.TenantID, c.Extension).Limit(1).Find(&e).RowsAffected > 0 {
		ext = &e
		row.Callback = models.EmergencyCallerIDOf(n.DB, ext).Number
		row.CallerName = strings.TrimSpace(e.EffectiveCallerIDName)
		if row.CallerName == e.Extension {
			row.CallerName = ""
		}
	}
	if loc := models.ExtensionLocation(n.DB, c.TenantID, ext); loc != nil {
		row.LocationName, row.Address = loc.Name, loc.OneLine()
	}
	res := n.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
	if res.Error != nil {
		// Tell people even if it can't be recorded.
		log.WithError(res.Error).Error("Emergency alert: could not record the call")
		return row, true
	}
	return row, res.RowsAffected > 0
}

// send tells everyone at once, calling save with where things stand after
// each result.
func (n *Notifier) send(tenantID uint, a models.EmergencyAlerts, subject, body, text string, retry []time.Duration, save func([]models.EmergencyDelivery)) {
	ds := []models.EmergencyDelivery{}
	for _, to := range a.Emails {
		ds = append(ds, models.EmergencyDelivery{Kind: "email", To: to, Status: "sending"})
	}
	for _, to := range a.Phones {
		ds = append(ds, models.EmergencyDelivery{Kind: "text", To: to, Status: "sending"})
	}
	var mu sync.Mutex
	save(ds)
	var wg sync.WaitGroup
	for i := range ds {
		wg.Add(1)
		go func(i int, d models.EmergencyDelivery) {
			defer wg.Done()
			var err error
			d.Status = "sent"
			if d.Kind == "text" {
				// The queue does its own retries.
				d.Status = "queued"
				err = n.SendText(tenantID, a.TextFrom, d.To, text)
			} else {
				err = n.SendEmail(tenantID, d.To, subject, body)
				for _, wait := range retry {
					if err == nil {
						break
					}
					time.Sleep(wait)
					err = n.SendEmail(tenantID, d.To, subject, body)
				}
			}
			if err != nil {
				d.Status, d.Error = "failed", err.Error()
				log.WithError(err).WithFields(log.Fields{"tenant": tenantID, "kind": d.Kind}).Error("Emergency alert failed")
			}
			mu.Lock()
			defer mu.Unlock()
			ds[i] = d
			save(ds)
		}(i, ds[i])
	}
	wg.Wait()
}

// message writes the alert: an email's subject and body, and a text.
func message(c *models.EmergencyCall, zone *time.Location) (subject, body, text string) {
	who := c.Extension
	if c.CallerName != "" {
		who = c.CallerName + " (" + c.Extension + ")"
	}
	if who == "" {
		who = "an unknown caller"
	}
	where := c.Address
	if c.LocationName != "" && where != "" {
		where = c.LocationName + ", " + where
	} else if where == "" {
		where = c.LocationName
	}
	at := c.StartedAt.In(zone)
	lead, first := "EMERGENCY CALL", who+" dialled "+c.Number+"."
	if c.Test() {
		lead, first = "Address check", who+" dialled "+c.Number+", which checks the address on file. It is not an emergency."
	}
	subject = fmt.Sprintf("%s: %s dialled by %s", lead, c.Number, who)

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", first)
	line := func(label, v, missing string) {
		if v == "" {
			v = missing
		}
		fmt.Fprintf(&b, "%s: %s\n", label, v)
	}
	line("Location", where, "not set up. Ask the caller where they are.")
	line("Callback number", c.Callback, "not set up")
	line("Time", at.Format("Mon, Jan 2 2006, 3:04:05 PM MST"), "")
	body = b.String()

	if where == "" {
		where = "location not set up"
	}
	text = fmt.Sprintf("%s: %s dialled by %s at %s. %s.", lead, c.Number, who, at.Format("3:04 PM"), where)
	if c.Callback != "" {
		text += " Callback " + c.Callback + "."
	}
	return subject, body, text
}
