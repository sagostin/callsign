package fax

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/esl"
	"callsign/services/esl/route"
	"callsign/services/fax/delivery"
	"callsign/services/fax/render"

	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// extensionRE is an extension a fax can be sent on to.
var extensionRE = regexp.MustCompile(`^[0-9A-Za-z*#]{1,32}$`)

// planDelivery writes the deliveries for a job that has just finished;
// the worker runs them on its next tick.
func planDelivery(db *gorm.DB, jobID uint) {
	var job models.FaxJob
	if db.First(&job, jobID).Error != nil || job.FaxBoxID == nil {
		return
	}
	var box models.FaxBox
	if db.First(&box, *job.FaxBoxID).Error != nil {
		return
	}
	if ds := delivery.Plan(db, &job, &box, delivery.EventFor(&job), time.Now()); len(ds) > 0 {
		log.WithFields(log.Fields{"fax_job": job.ID, "deliveries": len(ds)}).Info("Fax: delivery planned")
	}
}

// runDeliveries claims the deliveries that are due and runs each.
func (s *Service) runDeliveries(m *esl.Manager) {
	db := m.DB
	now := time.Now()
	var due []models.FaxDelivery
	db.Where("status = ? AND next_at <= ? AND (claimed_until IS NULL OR claimed_until < ?)", models.FaxDeliveryPending, now, now).
		Order("next_at").Limit(20).Find(&due)
	for _, d := range due {
		// A call to an extension holds the claim for as long as it may run.
		lease := now.Add(2 * time.Minute)
		if d.Channel == models.FaxEndpointExtension {
			lease = now.Add(attemptWait + originateWait + time.Minute)
		}
		res := db.Model(&models.FaxDelivery{}).
			Where("id = ? AND status = ? AND (claimed_until IS NULL OR claimed_until < ?)", d.ID, models.FaxDeliveryPending, now).
			Update("claimed_until", lease)
		if res.RowsAffected == 1 {
			go s.runDelivery(m, d)
		}
	}
}

// runDelivery tries one delivery once and records the try as a leg.
func (s *Service) runDelivery(m *esl.Manager, d models.FaxDelivery) {
	db := m.DB
	var job models.FaxJob
	var box models.FaxBox
	var tenant models.Tenant
	if db.First(&job, d.FaxJobID).Error != nil || job.FaxBoxID == nil || db.Unscoped().First(&box, *job.FaxBoxID).Error != nil ||
		db.First(&tenant, d.TenantID).Error != nil {
		finishDelivery(m, &d, false, false, "The fax or its box no longer exists")
		return
	}
	start := time.Now()
	kind := models.FaxLegDelivery
	if d.Event != models.FaxEventReceived {
		kind = models.FaxLegNotify
	}
	leg := models.FaxAttempt{FaxJobID: job.ID, TenantID: job.TenantID, Kind: kind, Channel: d.Channel,
		Target: d.Target, Attempt: d.Attempts + 1, StartedAt: &start, Pages: job.Pages}

	var ok, retry bool
	var detail string
	switch d.Channel {
	case models.FaxEndpointEmail:
		ok, detail = faxEmail(db, m, &tenant, &box, &job, &d)
	case models.FaxEndpointWebhook:
		ok, retry, detail = faxWebhook(db, m, &box, &job, &d)
	case models.FaxEndpointExtension:
		// The call is its own leg, recorded as it runs.
		ok, retry, detail = s.faxToExtension(m, &tenant, &box, &job, &leg)
		finishDelivery(m, &d, ok, retry, detail)
		return
	default:
		detail = "Unknown delivery type " + d.Channel
	}
	end := time.Now()
	leg.EndedAt, leg.ResultText = &end, detail
	leg.Outcome = models.FaxOutcomeFailure
	if ok {
		leg.Outcome = models.FaxOutcomeSuccess
	}
	db.Create(&leg)
	finishDelivery(m, &d, ok, retry, detail)
}

// finishDelivery records a try: delivered, due again later, or given up,
// and moves the ladder on when it's settled.
func finishDelivery(m *esl.Manager, d *models.FaxDelivery, ok, retry bool, detail string) {
	db := m.DB
	now := time.Now()
	d.Attempts++
	updates := map[string]interface{}{"attempts": d.Attempts, "claimed_until": nil, "last_error": ""}
	settled := true
	switch {
	case ok:
		updates["status"] = models.FaxDeliveryDone
	case retry:
		if next, again := delivery.NextTry(d.Channel, d.Attempts, now); again {
			updates["status"], updates["next_at"], updates["last_error"] = models.FaxDeliveryPending, next, detail
			settled = false
			break
		}
		fallthrough
	default:
		updates["status"], updates["last_error"] = models.FaxDeliveryFailed, detail
	}
	db.Model(&models.FaxDelivery{}).Where("id = ?", d.ID).Updates(updates)
	if settled && d.Ladder {
		delivery.Advance(db, d.FaxJobID, d.Event, now)
	}
	log.WithFields(log.Fields{"fax_job": d.FaxJobID, "channel": d.Channel, "to": d.Target, "status": updates["status"],
		"try": d.Attempts, "detail": detail}).Info("Fax: delivery tried")
	m.NotifyCallEvent(d.TenantID, "fax_delivery", map[string]interface{}{
		"job_id": d.FaxJobID, "channel": d.Channel, "status": updates["status"],
	})
}

// faxEmail sends one delivery's email. Email is tried once.
func faxEmail(db *gorm.DB, m *esl.Manager, tenant *models.Tenant, box *models.FaxBox, job *models.FaxJob, d *models.FaxDelivery) (bool, string) {
	var settings models.Tenant
	db.Select("settings").First(&settings, tenant.ID)
	mailer := m.Email.ForTenant(settings.Settings)
	if mailer == nil {
		return false, "No email server is set up"
	}
	subject, body, files := faxEmailContent(db, tenant, box, job, d)
	if err := mailer.SendFiles(d.Target, subject, body, files); err != nil {
		return false, err.Error()
	}
	return true, "Sent"
}

// faxEmailContent is an email's subject, body and attachments.
func faxEmailContent(db *gorm.DB, tenant *models.Tenant, box *models.FaxBox, job *models.FaxJob, d *models.FaxDelivery) (string, string, []email.File) {
	var files []email.File
	doc := delivery.Document(job)
	attachDoc := func() bool {
		if doc == "" {
			return false
		}
		data, err := os.ReadFile(doc)
		if err != nil {
			return false
		}
		files = append(files, email.File{Name: fmt.Sprintf("fax-%d%s", job.ID, filepath.Ext(doc)), Data: data})
		return true
	}
	attachReport := func() {
		files = append(files, email.File{Name: fmt.Sprintf("fax-%d-report.pdf", job.ID), Data: reportPDF(db, tenant, box, job)})
	}

	if d.Event == models.FaxEventReceived {
		status := "Received"
		if job.Partial {
			status = fmt.Sprintf("Partly received: the call ended after %d pages", job.Pages)
		}
		note := "The fax document is attached to this email."
		if d.EmailKind == models.FaxEmailReport {
			attachReport()
			note = "The delivery report is attached. Open the fax box in CallSign to see the fax."
		} else if !attachDoc() {
			note = "The fax document could not be attached. Open the fax box in CallSign to see it."
		}
		subject, body := models.RenderEmail(db, tenant.ID, models.EmailFax, map[string]string{
			"from_number": job.CallerNumber, "from_name": job.CallerIDName, "to_number": job.CalleeNumber,
			"box_name": box.Name, "pages": strconv.Itoa(job.Pages), "status": status, "attachment_note": note,
		})
		return subject, body, files
	}

	attachReport()
	note := "The delivery report is attached."
	if d.EmailKind == models.FaxEmailFull {
		if attachDoc() {
			note = "The delivery report and your document are attached."
		}
	}
	kind := models.EmailFaxSent
	if d.Event == models.FaxEventFailed {
		kind = models.EmailFaxFailed
	}
	subject, body := models.RenderEmail(db, tenant.ID, kind, map[string]string{
		"to_number": job.CalleeNumber, "box_name": box.Name, "subject": job.Subject,
		"pages": strconv.Itoa(job.Pages), "attempts": strconv.Itoa(job.Attempts),
		"reason": firstNonEmpty(job.LastError, job.ResultText, "Unknown"), "attachment_note": note,
	})
	return subject, body, files
}

// outcomeWords are a leg's outcome as the report shows it.
var outcomeWords = map[string]string{
	models.FaxOutcomeSuccess: "OK", models.FaxOutcomeFailure: "Failed",
	models.FaxOutcomePartial: "Partial", models.FaxOutcomeSkipped: "Skipped", "": "Unfinished",
}

// reportPDF is a job's delivery report: a row per call.
func reportPDF(db *gorm.DB, tenant *models.Tenant, box *models.FaxBox, job *models.FaxJob) []byte {
	loc := models.TenantLocation(db, tenant.ID)
	var legs []models.FaxAttempt
	db.Where("fax_job_id = ? AND kind IN ?", job.ID, []string{models.FaxLegReception, models.FaxLegTransmission, models.FaxLegBridge}).
		Order("id").Find(&legs)
	title, from, to := "Fax sent", box.DID, job.CalleeNumber
	switch {
	case job.Direction == "inbound":
		title, from, to = "Fax received", job.CallerNumber, job.CalleeNumber
	case job.Status == models.FaxStatusFailed:
		title = "Fax not sent"
	}
	r := render.Report{
		Title: title,
		Facts: [][2]string{
			{"Fax", fmt.Sprintf("#%d (%s)", job.ID, job.UUID)},
			{"From", strings.TrimSpace(from + " " + box.Name)},
			{"To", to},
			{"Pages", strconv.Itoa(job.Pages)},
			{"Result", firstNonEmpty(job.ResultText, job.LastError, job.Status)},
		},
		Columns: []string{"Try", "Time", "Call ID", "Result", "Pages", "Message"},
	}
	for _, l := range legs {
		when, call := "", ""
		if l.StartedAt != nil {
			when = l.StartedAt.In(loc).Format("Jan 2 15:04:05")
		}
		if l.CallUUID != nil {
			call = l.CallUUID.String()[:8]
		}
		r.Rows = append(r.Rows, []string{strconv.Itoa(l.Attempt), when, call, outcomeWords[l.Outcome],
			fmt.Sprintf("%d/%d", l.TransferredPages, max(l.Pages, l.TransferredPages)), firstNonEmpty(l.ResultText, l.HangupCause)})
	}
	return render.ReportPDF(r)
}

// faxWebhook posts one delivery's webhook.
func faxWebhook(db *gorm.DB, m *esl.Manager, box *models.FaxBox, job *models.FaxJob, d *models.FaxDelivery) (ok, retry bool, detail string) {
	var ep models.FaxEndpoint
	if d.EndpointID == nil || db.First(&ep, *d.EndpointID).Error != nil {
		return false, false, "The webhook was deleted"
	}
	var legs []models.FaxAttempt
	db.Where("fax_job_id = ?", job.ID).Order("id").Find(&legs)
	publicURL := ""
	if m.Config != nil {
		publicURL = m.Config.PublicURL
	}
	now := time.Now()
	p, err := delivery.BuildPayload(job, box, legs, d, publicURL, now)
	if err != nil {
		return false, false, err.Error()
	}
	call := ""
	if job.CallUUID != nil {
		call = job.CallUUID.String()
	}
	res := delivery.Post(ep.Endpoint, ep.Secret, p, d.Attempts+1, call, now)
	return res.OK(), res.Retry, res.Detail
}

// faxToExtension sends a received fax on to a fax machine on an
// extension, over audio: a device on the PBX's own network rarely needs
// T.38, and audio is what every analogue adapter handles.
func (s *Service) faxToExtension(m *esl.Manager, tenant *models.Tenant, box *models.FaxBox, job *models.FaxJob, leg *models.FaxAttempt) (ok, retry bool, detail string) {
	db := m.DB
	if !extensionRE.MatchString(leg.Target) {
		return false, false, "Extension " + leg.Target + " can't be dialled"
	}
	if job.FileName == "" {
		return false, false, "The fax document is no longer stored"
	}
	if _, err := os.Stat(job.FileName); err != nil {
		return false, false, "The fax document is no longer stored"
	}
	callUUID := uuid.New()
	leg.CallUUID = &callUUID
	db.Create(leg)
	header := firstNonEmpty(box.Header, box.CallerIDName)
	vars := []string{
		"origination_uuid=" + callUUID.String(),
		route.VarName + "=" + route.Fax,
		"fax_attempt_id=" + strconv.Itoa(int(leg.ID)),
		"domain_name=" + varValue(tenant.Domain),
		"origination_caller_id_number=" + varValue(firstNonEmpty(job.CallerNumber, box.DID)),
		"origination_caller_id_name=" + varValue(firstNonEmpty(job.CallerIDName, box.Name)),
		"fax_ident=" + varValue(box.DID),
		"fax_header=" + varValue(header),
		"fax_enable_t38=false",
		"fax_enable_t38_request=false",
		"fax_use_ecm=true",
		"fax_verbose=true",
		"ignore_early_media=true",
		"originate_timeout=45",
	}
	cmd := originateCommand(vars, "user/"+leg.Target+"@"+tenant.Domain, route.Address())
	models.LogCallStep(db, job.TenantID, callUUID.String(), models.StepFax,
		fmt.Sprintf("Sending a received %d-page fax on to extension %s", job.Pages, leg.Target), "try "+strconv.Itoa(leg.Attempt))
	res := s.call(m, leg, cmd)
	if res.Success {
		return true, false, firstNonEmpty(res.ResultText, "OK")
	}
	// An extension that's offline, busy or not answering may be back later;
	// a fax that failed mid-call is tried again too.
	return false, true, firstNonEmpty(res.ResultText, CauseText(res.HangupCause), "The fax was not delivered")
}
