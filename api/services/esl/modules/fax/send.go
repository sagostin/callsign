package fax

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"
	"callsign/services/fax/policy"
	"callsign/services/fax/retention"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Sending: a durable queue in fax_jobs. The worker claims a job with a
// lease, picks a carrier through the tenant's outbound routes, and
// originates a call whose answer is handed back to this module (the same
// outbound socket as received faxes), which runs txfax and records the
// attempt. Failures are retried with backoff, rotating through the
// route's gateways; permanent ones (no such number) end the job.

const (
	claimLease      = 45 * time.Minute // longer than any fax call (attemptWait + originate)
	pollEvery       = 3 * time.Second
	originateWait   = 90 * time.Second // originate_timeout is 60 s
	attemptWait     = 30 * time.Minute // a 50-page fax at a slow rate
	preparedCleanup = 5 * time.Minute
	purgeEvery      = time.Hour // faxes past their box's retention
)

// retryBackoff is the wait before attempt 2, 3 and 4+.
var retryBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// permanentCauses end a job at once: retrying won't help.
var permanentCauses = map[string]bool{
	"UNALLOCATED_NUMBER":       true,
	"NO_ROUTE_DESTINATION":     true,
	"INVALID_NUMBER_FORMAT":    true,
	"NUMBER_CHANGED":           true,
	"INCOMPATIBLE_DESTINATION": true,
	"BEARERCAPABILITY_NOTAUTH": true,
	"OUTGOING_CALL_BARRED":     true,
}

// causeText explains a hangup cause to people.
var causeText = map[string]string{
	"USER_BUSY":                "The line was busy",
	"NO_ANSWER":                "Nobody answered",
	"NO_USER_RESPONSE":         "Nobody answered",
	"CALL_REJECTED":            "The call was rejected",
	"UNALLOCATED_NUMBER":       "The number doesn't exist",
	"NO_ROUTE_DESTINATION":     "The carrier has no route to the number",
	"INVALID_NUMBER_FORMAT":    "The number isn't valid",
	"NUMBER_CHANGED":           "The number has changed",
	models.LineCause:           "No line was free",
	"NORMAL_TEMPORARY_FAILURE": "The carrier had a temporary failure",
	"RECOVERY_ON_TIMER_EXPIRE": "The carrier didn't respond",
	"GATEWAY_DOWN":             "The carrier is unreachable",
	"DESTINATION_OUT_OF_ORDER": "The number is out of order",
	"ORIGINATOR_CANCEL":        "The send was cancelled",
	"NORMAL_CLEARING":          "The call ended",
}

// CauseText is a readable version of a hangup cause.
func CauseText(cause string) string {
	if t, ok := causeText[cause]; ok {
		return t
	}
	return strings.ReplaceAll(strings.ToLower(cause), "_", " ")
}

var (
	gatewayNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	dialNumberRE  = regexp.MustCompile(`^\+?[0-9*#]+$`)
)

// sender is the worker's state.
type sender struct {
	mu        sync.Mutex
	running   int
	perTenant map[uint]int
	waiters   map[uint]chan faxResult // by attempt (leg) id
	max       int
	maxTenant int
}

func newSender() *sender {
	return &sender{
		perTenant: map[uint]int{},
		waiters:   map[uint]chan faxResult{},
		max:       envInt("FAX_MAX_CHANNELS", 4),
		maxTenant: envInt("FAX_MAX_CHANNELS_PER_TENANT", 2),
	}
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

func (s *sender) wait(legID uint) chan faxResult {
	ch := make(chan faxResult, 1)
	s.mu.Lock()
	s.waiters[legID] = ch
	s.mu.Unlock()
	return ch
}

func (s *sender) done(legID uint) {
	s.mu.Lock()
	delete(s.waiters, legID)
	s.mu.Unlock()
}

func (s *sender) deliver(legID uint, res faxResult) {
	s.mu.Lock()
	ch := s.waiters[legID]
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- res:
		default:
		}
	}
}

// worker claims and sends queued faxes until the process ends.
func (s *Service) worker() {
	if m := s.Manager(); m != nil {
		recoverInterrupted(m.DB, processStart)
	}
	tick := time.NewTicker(pollEvery)
	clean := time.NewTicker(preparedCleanup)
	var lastPurge time.Time // the first cleanup purges
	defer tick.Stop()
	defer clean.Stop()
	for {
		select {
		case <-tick.C:
			if draining.Load() {
				continue // left queued for the next process
			}
			s.claimAndRun()
			if m := s.Manager(); m != nil {
				s.runDeliveries(m)
			}
		case <-clean.C:
			if m := s.Manager(); m != nil {
				CleanupPrepared(m.DB)
				policy.Cleanup(m.DB, time.Now())
				if time.Since(lastPurge) >= purgeEvery {
					lastPurge = time.Now()
					if n := retention.Purge(m.DB, lastPurge); n > 0 {
						log.Infof("Fax: retention deleted %d old fax(es)", n)
					}
				}
			}
		}
	}
}

// claimAndRun starts as many due jobs as the channel limits allow.
func (s *Service) claimAndRun() {
	m := s.Manager()
	if m == nil || !m.IsConnected() {
		return
	}
	db := m.DB
	s.send.mu.Lock()
	free := s.send.max - s.send.running
	s.send.mu.Unlock()
	if free <= 0 {
		return
	}
	now := time.Now()
	due := []string{models.FaxStatusQueued, models.FaxStatusRetry, models.FaxStatusSending}
	var jobs []models.FaxJob
	models.Here(db, "tenant_id").Where("direction = ? AND status IN ? AND (next_retry_at IS NULL OR next_retry_at <= ?) AND (claimed_until IS NULL OR claimed_until < ?)",
		"outbound", due, now, now).Order("created_at").Limit(free * 4).Find(&jobs)
	for _, job := range jobs {
		s.send.mu.Lock()
		if s.send.running >= s.send.max || s.send.perTenant[job.TenantID] >= s.send.maxTenant {
			s.send.mu.Unlock()
			continue
		}
		// The lease: whoever's update matches the row owns the job.
		until := now.Add(claimLease)
		res := db.Model(&models.FaxJob{}).
			Where("id = ? AND status IN ? AND (claimed_until IS NULL OR claimed_until < ?)", job.ID, due, now).
			Updates(map[string]interface{}{"status": models.FaxStatusSending, "phase": "SENDING", "claimed_until": until})
		if res.Error != nil || res.RowsAffected != 1 {
			s.send.mu.Unlock()
			continue
		}
		s.send.running++
		s.send.perTenant[job.TenantID]++
		s.send.mu.Unlock()
		go func(job models.FaxJob) {
			defer func() {
				s.send.mu.Lock()
				s.send.running--
				s.send.perTenant[job.TenantID]--
				s.send.mu.Unlock()
			}()
			s.runJob(m, job)
		}(job)
	}
}

// runJob makes one attempt at sending a job.
func (s *Service) runJob(m *esl.Manager, job models.FaxJob) {
	db := m.DB
	logger := log.WithFields(log.Fields{"fax_job": job.ID, "to": job.CalleeNumber, "tenant": job.TenantID})
	var tenant models.Tenant
	var box models.FaxBox
	if db.First(&tenant, job.TenantID).Error != nil || job.FaxBoxID == nil || db.First(&box, *job.FaxBoxID).Error != nil {
		s.finishJob(db, m, &job, nil, faxResult{ResultText: "The fax box no longer exists"}, true)
		return
	}
	if _, err := os.Stat(job.FileName); err != nil {
		s.finishJob(db, m, &job, nil, faxResult{ResultText: "The fax document is no longer stored"}, true)
		return
	}

	var legs int64
	db.Model(&models.FaxAttempt{}).Where("fax_job_id = ? AND kind = ?", job.ID, models.FaxLegTransmission).Count(&legs)
	now := time.Now()
	leg := models.FaxAttempt{FaxJobID: job.ID, TenantID: job.TenantID, Kind: models.FaxLegTransmission,
		Attempt: int(legs) + 1, StartedAt: &now}

	// The carrier: the tenant's outbound routes, with the call classes
	// and tags of the box's extension, if it has one.
	call := models.RouteCall{Number: job.CalleeNumber}
	if box.Extension != "" {
		var ext models.Extension
		if db.Where("tenant_id = ? AND extension = ?", job.TenantID, box.Extension).First(&ext).Error == nil {
			perms := models.EffectivePermissionsOf(db, &ext)
			call.TollAllow, call.Tags, call.Extension = perms.TollAllow, perms.Tags, ext.Extension
		}
	}
	pick, err := models.PickRoute(db, job.TenantID, call)
	switch {
	case pick.Emergency:
		err = errors.New("faxes can't be sent to emergency numbers")
	case errors.Is(err, models.ErrCallLimit), errors.Is(err, models.ErrCountryOff):
		err = errors.New(pick.Refusal(err))
	case err == nil && !dialNumberRE.MatchString(pick.Sent):
		err = fmt.Errorf("the number %q can't be dialled", pick.Sent)
	}
	if err != nil {
		leg.Target = job.CalleeNumber
		s.endLeg(db, &leg, faxResult{ResultText: capitalize(err.Error())})
		s.finishJob(db, m, &job, &leg, faxResult{ResultText: capitalize(err.Error())}, true)
		return
	}
	gw := pick.Gateways[job.Attempts%len(pick.Gateways)]
	if !gatewayNameRE.MatchString(gw.GatewayName) {
		s.endLeg(db, &leg, faxResult{ResultText: "Gateway name " + gw.GatewayName + " can't be dialled"})
		s.finishJob(db, m, &job, &leg, faxResult{ResultText: "The carrier gateway's name can't be dialled"}, true)
		return
	}
	// How this attempt negotiates: the policy for the two numbers, made
	// safer by what earlier attempts of this job went through.
	dec := policy.Resolve(db, job.TenantID, box.DID, job.CalleeNumber, policy.Softmodem, time.Now())
	var prior []models.FaxAttempt
	db.Where("fax_job_id = ? AND kind = ?", job.ID, models.FaxLegTransmission).Order("attempt").Find(&prior)
	policy.Escalate(&dec, prior)

	callUUID := uuid.New()
	leg.CallUUID, leg.Gateway, leg.Target = &callUUID, gw.GatewayName, pick.Sent
	leg.Policy, leg.PolicyRuleIDs, leg.T38Requested = dec.Summary(), dec.RuleIDList(), dec.T38 && dec.T38Request
	db.Create(&leg)
	db.Model(&models.FaxJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{
		"attempts": gorm.Expr("attempts + 1"), "call_uuid": callUUID,
		"endpoint_type": "gateway", "endpoint_name": gw.GatewayName,
	})
	job.Attempts++

	header := box.Header
	if header == "" {
		header = box.CallerIDName
	}
	// The PBX's own wiring (policy.ValidateVar refuses these names)…
	vars := []string{
		"origination_uuid=" + callUUID.String(),
		route.VarName + "=" + route.Fax,
		"fax_attempt_id=" + strconv.Itoa(int(leg.ID)),
		"domain_name=" + varValue(tenant.Domain),
	}
	// …defaults a rule may override, then the policy's settings.
	for _, kv := range [][2]string{
		{"origination_caller_id_number", box.DID},
		{"origination_caller_id_name", box.CallerIDName},
		{"fax_ident", box.DID},
		{"fax_header", header},
		{"fax_verbose", "true"},
		{"ignore_early_media", "true"},
		{"originate_timeout", "60"},
		{"jitterbuffer_msec", "60:120"},
		{"hangup_after_bridge", "true"},
	} {
		if _, set := dec.Vars[kv[0]]; !set {
			vars = append(vars, kv[0]+"="+varValue(kv[1]))
		}
	}
	for _, kv := range dec.ChannelVars(true) {
		vars = append(vars, kv[0]+"="+varValue(kv[1]))
	}
	vars = append(vars, pick.CarrierVars(models.LineVars(db, job.TenantID, false), job.TenantID, call.Extension))
	cmd := originateCommand(vars, gw.Leg(pick.Sent), route.Address())
	logger.WithFields(log.Fields{"gateway": gw.GatewayName, "attempt": leg.Attempt}).Info("Fax: sending")
	models.LogCallStep(db, job.TenantID, callUUID.String(), models.StepFax,
		fmt.Sprintf("Sending a %d-page fax from %s", job.Pages, box.Name), "attempt "+strconv.Itoa(leg.Attempt))
	models.LogCallStep(db, job.TenantID, callUUID.String(), models.StepRoute,
		"Route "+pick.Route.Name+" via "+gw.GatewayName, "sent as "+pick.Sent)
	m.NotifyCallEvent(job.TenantID, "fax_sending", map[string]interface{}{"job_id": job.ID, "to": job.CalleeNumber, "attempt": leg.Attempt})

	res := s.call(m, &leg, cmd)
	s.learn(db, logger, job.TenantID, box.DID, job.CalleeNumber, job.CalleeNumber, res)
	permanent := !res.Success && permanentCauses[res.HangupCause]
	s.finishJob(db, m, &job, &leg, res, permanent)
}

// call dials an originate whose answered call handleSend runs, and waits
// for its result. The leg must already exist.
func (s *Service) call(m *esl.Manager, leg *models.FaxAttempt, cmd string) faxResult {
	ch := s.send.wait(leg.ID)
	defer s.send.done(leg.ID)
	body, err := m.DialAPI(cmd, originateWait)
	if failed, ok := originateFailure(body, err); ok {
		// The call never connected: busy, no answer, no such number…
		s.endLeg(m.DB, leg, failed)
		return failed
	}
	// Answered: the module's handler runs txfax and reports here.
	select {
	case res := <-ch:
		return res
	case <-time.After(attemptWait):
		res := faxResult{ResultText: "No result from the fax call"}
		s.endLeg(m.DB, leg, res)
		return res
	}
}

// endLeg records an attempt's result.
func (s *Service) endLeg(db *gorm.DB, leg *models.FaxAttempt, res faxResult) {
	end := time.Now()
	leg.EndedAt = &end
	leg.Outcome = res.outcome()
	leg.Pages, leg.TransferredPages = res.TotalPages, res.TransferredPages
	leg.HangupCause, leg.ResultCode, leg.ResultText = res.HangupCause, res.ResultCode, res.ResultText
	leg.TransferRate, leg.ECM, leg.V17Disabled, leg.T38Status = res.TransferRate, res.ECM, res.V17Disabled, res.T38Status
	leg.UsedT38 = usedT38(res.T38Status)
	leg.RemoteID, leg.Negotiations, leg.BadRows = res.RemoteID, res.Negotiations, res.BadRows
	leg.ResultVars, leg.PageResults = res.varsJSON(), res.pagesJSON()
	if leg.ID == 0 {
		db.Create(leg)
		return
	}
	db.Save(leg)
}

// finishJob decides what happens to a job after an attempt: done,
// retried later or given up.
func (s *Service) finishJob(db *gorm.DB, m *esl.Manager, job *models.FaxJob, leg *models.FaxAttempt, res faxResult, permanent bool) {
	var cur models.FaxJob
	db.Select("status", "attempts", "max_retries").First(&cur, job.ID)
	updates := map[string]interface{}{
		"claimed_until":     nil,
		"hangup_cause":      res.HangupCause,
		"result_code":       res.ResultCode,
		"result_text":       res.ResultText,
		"remote_id":         res.RemoteID,
		"transfer_rate":     res.TransferRate,
		"ecm":               res.ECM,
		"t38_status":        res.T38Status,
		"transferred_pages": res.TransferredPages,
	}
	event, now := "", time.Now()
	switch {
	case res.Success:
		updates["status"], updates["phase"], updates["success"] = models.FaxStatusComplete, "DONE", true
		updates["completed_at"], updates["last_error"], updates["next_retry_at"] = now, "", nil
		event = "fax_sent"
	case cur.Status == models.FaxStatusCancelled:
		updates["status"], updates["phase"], updates["completed_at"] = models.FaxStatusCancelled, "DONE", now
		updates["last_error"] = "Cancelled"
	case permanent || cur.Attempts >= cur.MaxRetries+1:
		updates["status"], updates["phase"], updates["completed_at"] = models.FaxStatusFailed, "DONE", now
		updates["last_error"], updates["next_retry_at"] = firstNonEmpty(res.ResultText, CauseText(res.HangupCause)), nil
		event = "fax_failed"
	default:
		wait := retryBackoff[min(cur.Attempts-1, len(retryBackoff)-1)]
		wait = time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64()))
		updates["status"], updates["phase"] = models.FaxStatusRetry, "WAITING"
		updates["next_retry_at"] = now.Add(wait)
		updates["last_error"] = firstNonEmpty(res.ResultText, CauseText(res.HangupCause))
		event = "fax_retry"
	}
	db.Model(&models.FaxJob{}).Where("id = ?", job.ID).Updates(updates)

	callUUID := ""
	if leg != nil && leg.CallUUID != nil {
		callUUID = leg.CallUUID.String()
	}
	if callUUID != "" {
		switch event {
		case "fax_sent":
			models.LogCallStep(db, job.TenantID, callUUID, models.StepFax, fmt.Sprintf("Fax sent: %d pages", res.TransferredPages), res.ResultText)
		case "fax_failed":
			models.LogCallStep(db, job.TenantID, callUUID, models.StepFax, "Fax not sent; giving up", updates["last_error"].(string))
		case "fax_retry":
			models.LogCallStep(db, job.TenantID, callUUID, models.StepFax, "Fax not sent; will retry", updates["last_error"].(string))
		}
	}
	if event != "" {
		m.NotifyCallEvent(job.TenantID, event, map[string]interface{}{"job_id": job.ID, "to": job.CalleeNumber, "attempt": cur.Attempts})
	}
	if event == "fax_sent" || event == "fax_failed" {
		planDelivery(db, job.ID)
	}
	log.WithFields(log.Fields{"fax_job": job.ID, "event": event, "result": res.ResultText, "cause": res.HangupCause}).Info("Fax: attempt finished")
}

// txEvents are SpanDSP's send events.
const txEvents = "CUSTOM spandsp::txfaxnegociateresult spandsp::txfaxpageresult spandsp::txfaxresult"

// handleSend runs txfax on an answered outgoing fax call.
func (s *Service) handleSend(conn *esl.Call, ev *eventsocket.Event) {
	m := s.Manager()
	db := m.DB
	callUUID := ev.Get("Unique-Id")
	legID, _ := strconv.ParseUint(ev.Get("Variable_fax_attempt_id"), 10, 64)
	var leg models.FaxAttempt
	var job models.FaxJob
	if db.First(&leg, legID).Error != nil || db.First(&job, leg.FaxJobID).Error != nil {
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}
	conn.Send("event plain " + txEvents)
	// A fax call that stalls would otherwise hold the line for ever:
	// allow two minutes to start and three per page.
	limit := min(120+180*max(job.Pages, 1), maxReceiveSeconds)
	conn.Execute("sched_hangup", fmt.Sprintf("+%d ALLOTTED_TIMEOUT", limit), true)
	started := time.Now()
	var res faxResult
	done, err := conn.Execute("txfax", job.FileName, true)
	if err == nil {
		res.addVars(done.Get)
	}
	log.WithError(err).WithFields(log.Fields{"fax_job": job.ID, "uuid": callUUID, "took": time.Since(started).Round(time.Second)}).Info("Fax: txfax finished")
	if !conn.HungUp() {
		conn.Execute("hangup", "NORMAL_CLEARING", false)
	}
	collect(conn, callUUID, &res)
	if res.TotalPages == 0 {
		res.TotalPages = job.Pages
	}
	if res.ResultText == "" && !res.Success {
		res.ResultText = CauseText(res.HangupCause)
		if res.ResultText == "" && err != nil {
			res.ResultText = "The fax could not be run: " + err.Error()
		}
	}
	s.endLeg(db, &leg, res)
	s.send.deliver(leg.ID, res)
}

// usedT38 reads SpanDSP's fax_t38_status.
func usedT38(status string) bool {
	s := strings.ToLower(status)
	return s == "negotiated" || s == "on" || s == "true"
}

// varValue makes a value safe inside an originate's {…}: characters that
// would end or split the variable are removed, and a value with spaces is
// single-quoted so the command's arguments stay together.
func varValue(v string) string {
	v = faxSafe(v)
	v = strings.Map(func(r rune) rune {
		switch r {
		case ',', '\'', '"', '{', '}', '^', '[', ']', '\\':
			return -1
		}
		return r
	}, v)
	if strings.ContainsAny(v, " \t") {
		return "'" + v + "'"
	}
	return v
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// CleanupPrepared deletes prepared documents nobody sent in time.
func CleanupPrepared(db *gorm.DB) {
	var old []models.FaxPrepared
	models.Here(db, "tenant_id").Where("expires_at < ?", time.Now()).Find(&old)
	for _, p := range old {
		if p.Dir != "" && strings.HasPrefix(filepath.Clean(p.Dir), esl.FaxRoot+"/") {
			os.RemoveAll(p.Dir)
		}
		db.Delete(&p)
	}
}

// processStart is when this process started: faxes it finds mid-call
// from before then were cut off by the restart.
var processStart = time.Now()

// recoverInterrupted cleans up after a restart, which drops every fax
// call's socket: faxes being sent are requeued (their open legs closed),
// and faxes being received before the restart are marked failed.
func recoverInterrupted(db *gorm.DB, before time.Time) {
	now := time.Now()
	res := models.Here(db, "tenant_id").Model(&models.FaxJob{}).
		Where("direction = ? AND status = ? AND created_at < ?", "inbound", "receiving", before).
		Updates(map[string]interface{}{"status": models.FaxStatusFailed, "phase": "DONE", "completed_at": now,
			"last_error": "Interrupted by a restart", "result_text": "Interrupted by a restart"})
	if res.RowsAffected > 0 {
		log.Infof("Fax: marked %d interrupted receptions as failed", res.RowsAffected)
	}
	// A bridge can't be resumed either; its call ended with the process.
	res = models.Here(db, "tenant_id").Model(&models.FaxJob{}).Where("status = ? AND created_at < ?", "bridging", before).
		Updates(map[string]interface{}{"status": models.FaxStatusFailed, "completed_at": now,
			"last_error": "Interrupted by a restart", "result_text": "Interrupted by a restart"})
	if res.RowsAffected > 0 {
		log.Infof("Fax: marked %d interrupted bridges as failed", res.RowsAffected)
	}

	var ids []uint
	models.Here(db, "tenant_id").Model(&models.FaxJob{}).Where("direction = ? AND status = ?", "outbound", models.FaxStatusSending).Pluck("id", &ids)
	if len(ids) == 0 {
		return
	}
	db.Model(&models.FaxAttempt{}).Where("fax_job_id IN ? AND kind = ? AND ended_at IS NULL", ids, models.FaxLegTransmission).
		Updates(map[string]interface{}{"ended_at": now, "outcome": models.FaxOutcomeFailure, "result_text": "Interrupted by a restart"})
	db.Model(&models.FaxJob{}).Where("id IN ?", ids).
		Updates(map[string]interface{}{"status": models.FaxStatusRetry, "phase": "WAITING", "claimed_until": nil, "next_retry_at": now})
	log.Infof("Fax: requeued %d faxes interrupted by a restart", len(ids))
}

// originateCommand builds the originate that dials a fax and hands the
// answered call to this module. originate splits its arguments on spaces,
// so the socket application is quoted: unquoted, FreeSWITCH runs
// socket(<addr>) without "async full" and answers each command only when
// its application ends, which stalls any fax that takes over a minute.
func originateCommand(vars []string, dial, addr string) string {
	return fmt.Sprintf("originate {%s}%s '&socket(%s async full)'", strings.Join(vars, ","), dial, addr)
}

var causeRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)

// originateFailure reads an originate that didn't connect. FreeSWITCH
// answers "-ERR <cause>", which the ESL library returns as an error whose
// text is the cause; anything else that isn't "+OK" is a failure too.
func originateFailure(body string, err error) (faxResult, bool) {
	if err != nil {
		if cause := strings.TrimSpace(err.Error()); causeRE.MatchString(cause) {
			return faxResult{HangupCause: cause, ResultText: CauseText(cause)}, true
		}
		return faxResult{ResultText: "FreeSWITCH: " + err.Error()}, true
	}
	body = strings.TrimSpace(body)
	if strings.HasPrefix(body, "+OK") {
		return faxResult{}, false
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	return faxResult{HangupCause: cause, ResultText: CauseText(cause)}, true
}
