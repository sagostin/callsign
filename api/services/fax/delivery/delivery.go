// Package delivery decides where a fax goes once it has arrived or been
// sent: the box's notify addresses, the sender, and the endpoint ladder.
//
// The ladder: a box's endpoints for an event replace the tenant's.
// Endpoints run by priority, lowest first; everything at one priority
// runs at once, and the next priority runs only if every delivery at
// this one failed. Priority 666 never delivers; 999 is simply last.
package delivery

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"callsign/models"

	"gorm.io/gorm"
)

// DocLinkTTL is how long a webhook's document link works.
const DocLinkTTL = 7 * 24 * time.Hour

// Retry schedules: the wait before each further try. Email is tried once,
// so a failure never sends a second copy.
var (
	webhookBackoff   = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}
	extensionBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}
)

// NextTry returns when to try a delivery again after its attempts-th
// failed try, or false when it has had all its tries.
func NextTry(channel string, attempts int, now time.Time) (time.Time, bool) {
	var b []time.Duration
	switch channel {
	case models.FaxEndpointWebhook:
		b = webhookBackoff
	case models.FaxEndpointExtension:
		b = extensionBackoff
	}
	if attempts < 1 || attempts > len(b) {
		return time.Time{}, false
	}
	return now.Add(b[attempts-1]), true
}

// MaxTries is how many times a channel is tried.
func MaxTries(channel string) int {
	switch channel {
	case models.FaxEndpointWebhook:
		return len(webhookBackoff) + 1
	case models.FaxEndpointExtension:
		return len(extensionBackoff) + 1
	}
	return 1
}

// EventFor is the event a finished job raises: received for an inbound
// fax, sent or failed for an outbound one. "" means nobody is told:
// nothing arrived, or the send was cancelled or is still going.
func EventFor(job *models.FaxJob) string {
	if job.Phase == models.FaxPhaseBridged {
		return "" // passed through: nothing was stored
	}
	if job.Direction == "inbound" {
		if job.Status == models.FaxStatusComplete || (job.Partial && job.Pages > 0) {
			return models.FaxEventReceived
		}
		return ""
	}
	switch job.Status {
	case models.FaxStatusComplete:
		return models.FaxEventSent
	case models.FaxStatusFailed:
		return models.FaxEventFailed
	}
	return ""
}

// Plan writes the deliveries for one event of a job and returns them.
// The first rung of the ladder and every delivery off the ladder are due
// now; later rungs wait.
func Plan(db *gorm.DB, job *models.FaxJob, box *models.FaxBox, event string, now time.Time) []models.FaxDelivery {
	if event == "" || box == nil {
		return nil
	}
	var out []models.FaxDelivery
	add := func(d models.FaxDelivery) {
		d.TenantID, d.FaxJobID, d.Event = job.TenantID, job.ID, event
		out = append(out, d)
	}

	// Off the ladder: the box's notify addresses get received faxes…
	if event == models.FaxEventReceived && box.EmailOnReceive {
		for _, a := range box.NotifyEmails {
			add(models.FaxDelivery{Channel: models.FaxEndpointEmail, Target: a, EmailKind: models.FaxEmailFull})
		}
	}
	// …and the sender hears how their fax went.
	if event != models.FaxEventReceived && (job.SentBy != nil || job.SenderEmail != "") {
		when := box.NotifySender
		if when == "" {
			when = "failure"
		}
		if when == "always" || (when == "failure" && event == models.FaxEventFailed) {
			to := job.SenderEmail // a fax that came in by email
			if job.SentBy != nil {
				var u models.User
				if db.Select("email").First(&u, *job.SentBy).Error == nil {
					to = u.Email
				}
			}
			if to != "" {
				kind := models.FaxEmailReport
				if event == models.FaxEventFailed {
					kind = models.FaxEmailFull
				}
				add(models.FaxDelivery{Channel: models.FaxEndpointEmail, Target: to, EmailKind: kind})
			}
		}
	}

	for _, ep := range Endpoints(db, job.TenantID, box.ID, event) {
		base := models.FaxDelivery{EndpointID: &ep.ID, Channel: ep.EndpointType, Ladder: true, Level: ep.Priority, EmailKind: ep.EmailKind}
		switch ep.EndpointType {
		case models.FaxEndpointEmail:
			kind := ep.EmailKind
			if kind == models.FaxEmailFullFailure {
				if event != models.FaxEventFailed {
					continue
				}
				base.EmailKind = models.FaxEmailFull
			}
			for _, a := range SplitAddresses(ep.Endpoint) {
				d := base
				d.Target = a
				add(d)
			}
		case models.FaxEndpointWebhook:
			d := base
			d.Target = ep.Endpoint
			if !ep.Inline {
				tok := make([]byte, 24)
				rand.Read(tok)
				exp := now.Add(DocLinkTTL)
				d.DocToken, d.DocExpires = hex.EncodeToString(tok), &exp
			}
			add(d)
		case models.FaxEndpointExtension:
			if event == models.FaxEventReceived {
				d := base
				d.Target = ep.Endpoint
				add(d)
			}
		}
	}
	out = dedupe(out)

	first := uint(0)
	found := false
	for _, d := range out {
		if d.Ladder && (!found || d.Level < first) {
			first, found = d.Level, true
		}
	}
	for i := range out {
		if out[i].Ladder && out[i].Level != first {
			out[i].Status = models.FaxDeliveryWaiting
			continue
		}
		out[i].Status, out[i].NextAt = models.FaxDeliveryPending, &now
	}
	if len(out) > 0 {
		db.Create(&out)
	}
	return out
}

// Endpoints are the enabled endpoints that hear about an event for a box:
// the box's own, or the tenant's when the box has none for it.
func Endpoints(db *gorm.DB, tenantID, boxID uint, event string) []models.FaxEndpoint {
	events := []string{event, "all"}
	if event == models.FaxEventFailed {
		events = []string{models.FaxEventSent, "all"}
	}
	q := func(scope string) []models.FaxEndpoint {
		var eps []models.FaxEndpoint
		tx := db.Where("enabled = ? AND priority <> ? AND events IN ? AND tenant_id = ?", true, models.FaxPriorityNever, events, tenantID)
		if scope == "box" {
			tx = tx.Where("type = ? AND fax_box_id = ?", "box", boxID)
		} else {
			tx = tx.Where("type = ?", "tenant")
		}
		tx.Order("priority, id").Find(&eps)
		return eps
	}
	if eps := q("box"); len(eps) > 0 {
		return eps
	}
	return q("tenant")
}

// dedupe sends each address one email per event: an address in a full
// email isn't also sent the report, and repeats are dropped. The first
// (off the ladder, then the lowest rung) is kept.
func dedupe(in []models.FaxDelivery) []models.FaxDelivery {
	sort.SliceStable(in, func(i, j int) bool {
		a, b := in[i], in[j]
		if a.Ladder != b.Ladder {
			return !a.Ladder
		}
		return a.Level < b.Level
	})
	full := map[string]bool{}
	for _, d := range in {
		if d.Channel == models.FaxEndpointEmail && d.EmailKind == models.FaxEmailFull {
			full[strings.ToLower(d.Target)] = true
		}
	}
	seen := map[string]bool{}
	var out []models.FaxDelivery
	for _, d := range in {
		key := d.Channel + "|" + strings.ToLower(d.Target)
		if d.Channel == models.FaxEndpointEmail {
			if d.EmailKind != models.FaxEmailFull && full[strings.ToLower(d.Target)] {
				continue
			}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

// SplitAddresses reads a comma, semicolon or space separated address list.
func SplitAddresses(s string) []string {
	var out []string
	for _, a := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' }) {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// Advance moves a job's ladder on after a delivery on it finished: once
// any rung delivers, the rungs after it are skipped; once every delivery
// on the current rung has failed, the next rung is due.
func Advance(db *gorm.DB, jobID uint, event string, now time.Time) {
	var rows []models.FaxDelivery
	db.Select("id", "level", "status").Where("fax_job_id = ? AND event = ? AND ladder = ?", jobID, event, true).Find(&rows)
	running, delivered := false, false
	next, hasNext := uint(0), false
	for _, r := range rows {
		switch r.Status {
		case models.FaxDeliveryDone:
			delivered = true
		case models.FaxDeliveryPending:
			running = true
		case models.FaxDeliveryWaiting:
			if !hasNext || r.Level < next {
				next, hasNext = r.Level, true
			}
		}
	}
	base := db.Model(&models.FaxDelivery{}).Where("fax_job_id = ? AND event = ? AND ladder = ? AND status = ?", jobID, event, true, models.FaxDeliveryWaiting)
	switch {
	case delivered:
		base.Updates(map[string]interface{}{"status": models.FaxDeliverySkipped, "last_error": "Delivered by an earlier endpoint"})
	case !running && hasNext:
		base.Where("level = ?", next).Updates(map[string]interface{}{"status": models.FaxDeliveryPending, "next_at": now})
	}
}
