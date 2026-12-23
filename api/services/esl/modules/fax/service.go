// Package fax is the ESL module that receives and sends faxes.
//
// The dialplan sends faxbox-<box id> here (a destination of type fax_box).
// The module answers, runs SpanDSP's rxfax into the box's inbox folder,
// records the result as a job with a reception leg, turns the TIFF into a
// PDF, and emails it to the box's addresses.
package fax

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"
	"callsign/services/fax/faxdoc"
	"callsign/services/fax/policy"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ServiceName is the module name the dialplan selects (callsign_app=fax).
const ServiceName = route.Fax

// Service implements the fax ESL module.
type Service struct {
	*esl.BaseService
	send  *sender
	calls atomic.Int32 // fax calls in progress, other than sends (counted by the sender)
}

// draining is set once the process is shutting down: no new fax starts.
var draining atomic.Bool

// Draining reports whether the fax server is waiting for its faxes to
// finish before a restart.
func Draining() bool { return draining.Load() }

// Drain stops new faxes (queued ones wait; new calls are turned away
// with a temporary failure, so the carrier tries again) and waits up to
// limit for the faxes in progress to end. It returns how many were still
// going when it gave up.
func (s *Service) Drain(limit time.Duration) int {
	draining.Store(true)
	deadline := time.Now().Add(limit)
	for {
		n := s.InFlight()
		if n == 0 || !time.Now().Before(deadline) {
			return n
		}
		time.Sleep(time.Second)
	}
}

// InFlight is how many faxes are being sent, received or passed through.
func (s *Service) InFlight() int {
	s.send.mu.Lock()
	n := s.send.running
	s.send.mu.Unlock()
	return n + int(s.calls.Load())
}

// New creates the fax module.
func New() *Service {
	return &Service{BaseService: esl.NewBaseService(ServiceName), send: newSender()}
}

// Init makes sure the fax folder exists.
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}
	if err := os.MkdirAll(esl.FaxRoot, 0755); err != nil {
		log.Warnf("Could not create fax directory: %v", err)
	}
	if manager != nil && manager.DB != nil {
		go s.worker()
	}
	return nil
}

// maxReceiveSeconds caps a received fax call: an hour is far more than
// any real fax takes.
const maxReceiveSeconds = 3600

// spandspEvents are SpanDSP's receive events: negotiation, each page, and
// the final result.
const spandspEvents = "CUSTOM spandsp::rxfaxnegociateresult spandsp::rxfaxpageresult spandsp::rxfaxresult"

// Handle receives one fax call.
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()
	m := s.Manager()
	if m == nil {
		return
	}
	if ev.Get("Variable_fax_attempt_id") != "" {
		s.handleSend(conn, ev) // part of a send, already counted
		return
	}
	s.calls.Add(1)
	defer s.calls.Add(-1)
	if draining.Load() {
		s.refuseDraining(conn, ev, m.DB)
		return
	}
	if ev.Get("Variable_"+route.FaxModeVar) == route.FaxModeBridgeOut {
		s.bridgeOut(conn, ev)
		return
	}
	db := m.DB
	callUUID := ev.Get("Unique-Id")
	domain := ev.Get("Variable_domain_name")
	boxID, _ := strconv.ParseUint(ev.Get("Variable_fax_box_id"), 10, 64)
	callerNum := ev.Get("Caller-Caller-Id-Number")
	callerName := ev.Get("Caller-Caller-Id-Name")
	logger := log.WithFields(log.Fields{"uuid": callUUID, "domain": domain, "fax_box": boxID})

	var tenant models.Tenant
	if err := db.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		logger.Warn("Fax: unknown domain")
		conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}
	var box models.FaxBox
	if err := db.Where("id = ? AND tenant_id = ? AND enabled = ?", boxID, tenant.ID, true).First(&box).Error; err != nil {
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "No fax box "+strconv.Itoa(int(boxID)), "")
		conn.Execute("hangup", "UNALLOCATED_NUMBER", false)
		return
	}
	if !models.ModuleEnabled(db, tenant.ID, models.ModuleFax) {
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "Fax is turned off", "")
		conn.Execute("hangup", "FACILITY_NOT_SUBSCRIBED", false)
		return
	}

	if box.InboundMode == models.FaxInboundRingExtension {
		s.bridgeIn(conn, ev, m, logger, &tenant, &box)
		return
	}

	// The job is the inbox entry; it exists while the fax arrives so the
	// portal can show it as receiving.
	now := time.Now()
	jobUUID := uuid.New()
	callID, _ := uuid.Parse(callUUID)
	path := esl.FaxInboxPath(tenant.ID, box.UUID.String(), jobUUID.String())
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		logger.WithError(err).Error("Fax: cannot create the inbox folder")
	}
	job := models.FaxJob{
		UUID:         jobUUID,
		TenantID:     tenant.ID,
		FaxBoxID:     &box.ID,
		Direction:    "inbound",
		CallerNumber: callerNum,
		CalleeNumber: box.DID,
		CallerIDName: callerName,
		Status:       "receiving",
		Phase:        "RECEIVING",
		FileName:     path,
		StartedAt:    &now,
		SourceType:   "call",
		SourceID:     ev.Get("Variable_sip_gateway_name"),
		MaxRetries:   0,
	}
	if callID != uuid.Nil {
		job.CallUUID = &callID
	}
	if err := db.Create(&job).Error; err != nil {
		logger.WithError(err).Error("Fax: cannot create the job")
		conn.Execute("hangup", "TEMPORARY_FAILURE", false)
		return
	}
	models.LogCallStep(db, tenant.ID, callUUID, models.StepFax, "Fax box "+box.Name, "Receiving a fax")
	m.NotifyCallEvent(tenant.ID, "fax_receiving", map[string]interface{}{"job_id": job.ID, "box_id": box.ID, "from": callerNum})

	// T.38: accept it always; ask for it only on calls from outside, where
	// a carrier may offer it. Devices and other PBXes stay on G.711.
	outside := ev.Get("Variable_call_direction") == "inbound"
	header := box.Header
	if header == "" {
		header = box.CallerIDName
	}
	conn.Send("event plain " + spandspEvents)
	// How this call negotiates: the policy's rules for the caller and
	// the box's number, probing and defaults.
	dec := policy.Resolve(db, tenant.ID, callerNum, box.DID, policy.Softmodem, now)
	var settings [][2]string
	for _, kv := range [][2]string{
		{"fax_ident", faxSafe(box.DID)},
		{"fax_header", faxSafe(header)},
		{"jitterbuffer_msec", "60:120"},
	} {
		if _, set := dec.Vars[kv[0]]; !set {
			settings = append(settings, kv)
		}
	}
	settings = append(settings, dec.ChannelVars(outside)...)
	for _, kv := range settings {
		conn.Execute("set", kv[0]+"="+kv[1], true)
	}
	conn.Execute("answer", "", true)
	// A fax call that stalls would otherwise hold the line for ever.
	conn.Execute("sched_hangup", fmt.Sprintf("+%d ALLOTTED_TIMEOUT", maxReceiveSeconds), true)
	conn.Execute("playback", "silence_stream://1000", true)

	started := time.Now()
	var res faxResult
	done, err := conn.Execute("rxfax", path, true)
	if err == nil {
		res.addVars(done.Get)
	}
	logger.WithError(err).WithField("took", time.Since(started).Round(time.Second)).Info("Fax: rxfax finished")
	if !conn.HungUp() {
		conn.Execute("hangup", "NORMAL_CLEARING", false)
	}
	collect(conn, callUUID, &res)
	ended := time.Now()

	s.finish(db, m, logger, &tenant, &box, &job, &res, started, ended, callUUID, dec, outside)
}

// collect reads the call's remaining events: SpanDSP's reports and the
// hangup (which carries the final fax variables), until the call ends.
func collect(conn *esl.Call, callUUID string, res *faxResult) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ev, err := conn.ReadEventTimeout(time.Until(deadline))
		if err != nil || ev == nil {
			return
		}
		if id := ev.Get("Unique-Id"); id != "" && id != callUUID {
			continue
		}
		switch ev.Get("Event-Name") {
		case "CUSTOM":
			res.addEvent(ev)
		case "CHANNEL_HANGUP", "CHANNEL_HANGUP_COMPLETE":
			res.addVars(ev.Get)
			if ev.Get("Event-Name") == "CHANNEL_HANGUP_COMPLETE" {
				return
			}
		}
	}
}

// finish records the result, makes the PDF and delivers the fax.
func (s *Service) finish(db *gorm.DB, m *esl.Manager, logger *log.Entry, tenant *models.Tenant, box *models.FaxBox,
	job *models.FaxJob, res *faxResult, started, ended time.Time, callUUID string, dec policy.Decision, outside bool) {
	outcome := res.outcome()
	pages := res.TransferredPages
	if res.TotalPages < pages {
		res.TotalPages = pages
	}

	// The PDF people open; the TIFF stays as received.
	pdfPath := ""
	if pages > 0 {
		pdfPath = strings.TrimSuffix(job.FileName, ".tif") + ".pdf"
		if n, err := faxdoc.TIFFFileToPDF(job.FileName, pdfPath); err != nil {
			logger.WithError(err).Warn("Fax: PDF conversion failed")
			pdfPath = ""
		} else if n > pages {
			pages = n
		}
	}
	var size int64
	if st, err := os.Stat(job.FileName); err == nil {
		size = st.Size()
	}

	status := "complete"
	if outcome != models.FaxOutcomeSuccess {
		status = "failed"
	}
	updates := map[string]interface{}{
		"status":            status,
		"phase":             "DONE",
		"success":           res.Success,
		"partial":           outcome == models.FaxOutcomePartial,
		"pages":             pages,
		"transferred_pages": res.TransferredPages,
		"pdf_file_name":     pdfPath,
		"file_size":         size,
		"hangup_cause":      res.HangupCause,
		"remote_id":         res.RemoteID,
		"transfer_rate":     res.TransferRate,
		"ecm":               res.ECM,
		"t38_status":        res.T38Status,
		"result_code":       res.ResultCode,
		"result_text":       res.ResultText,
		"completed_at":      ended,
		"attempts":          1,
	}
	if outcome != models.FaxOutcomeSuccess {
		updates["last_error"] = firstNonEmpty(res.ResultText, res.HangupCause)
	}
	db.Model(job).Updates(updates)
	job.PDFFileName = pdfPath

	var callID *uuid.UUID
	if id, err := uuid.Parse(callUUID); err == nil {
		callID = &id
	}
	db.Create(&models.FaxAttempt{
		FaxJobID: job.ID, TenantID: tenant.ID, Kind: models.FaxLegReception, Attempt: 1,
		CallUUID: callID, Gateway: job.SourceID,
		Policy: dec.Summary(), PolicyRuleIDs: dec.RuleIDList(), T38Requested: dec.T38 && dec.T38Request && outside,
		UsedT38:   usedT38(res.T38Status),
		T38Status: res.T38Status, ECM: res.ECM, V17Disabled: res.V17Disabled,
		TransferRate: res.TransferRate, Negotiations: res.Negotiations, RemoteID: res.RemoteID,
		Outcome: outcome, Pages: res.TotalPages, TransferredPages: res.TransferredPages, BadRows: res.BadRows,
		HangupCause: res.HangupCause, ResultCode: res.ResultCode, ResultText: res.ResultText,
		ResultVars: res.varsJSON(), PageResults: res.pagesJSON(),
		StartedAt: &started, EndedAt: &ended,
	})

	label := fmt.Sprintf("Received a %d-page fax", pages)
	switch outcome {
	case models.FaxOutcomePartial:
		label = fmt.Sprintf("Fax cut off after %d pages", pages)
	case models.FaxOutcomeFailure:
		label = "Fax not received"
	}
	models.LogCallStep(db, tenant.ID, callUUID, models.StepFax, label, firstNonEmpty(res.ResultText, res.HangupCause))
	s.learn(db, logger, tenant.ID, job.CallerNumber, box.DID, job.CallerNumber, *res)
	m.NotifyCallEvent(tenant.ID, "fax_received", map[string]interface{}{
		"job_id": job.ID, "box_id": box.ID, "from": job.CallerNumber, "pages": pages, "outcome": outcome,
	})
	logger.WithFields(log.Fields{"outcome": outcome, "pages": pages, "result": res.ResultText}).Info("Fax received")

	// Nothing arrived: recorded, but nobody is told.
	if outcome == models.FaxOutcomeFailure {
		return
	}
	planDelivery(db, job.ID)
}

// faxSafe keeps a value usable as a channel variable: SpanDSP prints the
// header on every page, and "set" takes the rest of the line.
func faxSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > 60 {
		s = s[:60]
	}
	return strings.TrimSpace(s)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// refuseDraining turns a fax call away while the server drains. The
// temporary cause tells the carrier (or the fax machine) to try again.
func (s *Service) refuseDraining(conn *esl.Call, ev *eventsocket.Event, db *gorm.DB) {
	callUUID := ev.Get("Unique-Id")
	log.WithField("uuid", callUUID).Info("Fax: turned a call away, the fax server is restarting")
	var tenant models.Tenant
	if db.Where("domain = ?", ev.Get("Variable_domain_name")).First(&tenant).Error == nil {
		models.LogCallStep(db, tenant.ID, callUUID, models.StepBlocked, "Fax server restarting", "asked to try again")
	}
	conn.Execute("hangup", "NORMAL_TEMPORARY_FAILURE", false)
}
