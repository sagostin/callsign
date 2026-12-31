// Package wakeup rings scheduled calls: wake-up calls, reminders and
// lone-worker check-ins.
package wakeup

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl/route"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Every is how often due calls are checked.
var Every = 20 * time.Second

// MissAfter is how late a call may ring (FreeSWITCH down, API restarting)
// before it is skipped as missed rather than ringing at the wrong hour.
var MissAfter = 30 * time.Minute

// Lease is how long an attempt may run (ringing, then the prompt and the
// keypress) before it is taken as lost and tried again.
var Lease = 5 * time.Minute

// RingSeconds is how long the phone rings each try.
const RingSeconds = 45

// MaxParallel limits calls being placed at once.
const MaxParallel = 20

// Var names the channel variable that tells the answered call which
// scheduled call it is (its UUID).
const Var = "scheduled_call"

// Dialer places calls; *esl.Manager satisfies it.
type Dialer interface {
	IsConnected() bool
	DialAPI(command string, timeout time.Duration) (string, error)
}

// Scheduler rings due scheduled calls.
type Scheduler struct {
	DB     *gorm.DB
	Dialer Dialer
	Now    func() time.Time // tests

	wg  sync.WaitGroup
	sem chan struct{}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Run checks for due calls until stop closes.
func (s *Scheduler) Run(stop <-chan struct{}) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.RunDue()
		}
	}
}

// Wait waits for the calls RunDue started (tests).
func (s *Scheduler) Wait() { s.wg.Wait() }

// RunDue starts every call whose time has come, once each, and finishes
// attempts whose lease ran out. Calls are placed in the background, so a
// phone ringing for 45 seconds doesn't hold up the next room's call.
func (s *Scheduler) RunDue() {
	if s.sem == nil {
		s.sem = make(chan struct{}, MaxParallel)
	}
	now := s.now()
	var due []models.WakeupCall
	if err := models.Here(s.DB, "tenant_id").Where("status IN ? AND next_run_at IS NOT NULL AND next_run_at <= ?",
		[]string{models.WakeupPending, models.WakeupActive, models.WakeupRinging}, now).
		Order("next_run_at").Limit(200).Find(&due).Error; err != nil {
		log.WithError(err).Warn("wakeup: listing due calls failed")
		return
	}
	for i := range due {
		w := due[i]
		if w.Status == models.WakeupRinging {
			// Nothing reported back: FreeSWITCH or this API went away mid-call.
			Finish(s.DB, &w, models.OutcomeFailed, "the call was lost before it finished", now)
			continue
		}
		late := w.Attempts == 0 && now.Sub(*w.NextRunAt) > MissAfter
		if !late && (s.Dialer == nil || !s.Dialer.IsConnected()) {
			continue // wait for the phone system; past MissAfter it's missed
		}
		if !s.claim(&w, now) {
			continue
		}
		s.wg.Add(1)
		s.sem <- struct{}{}
		go func() {
			defer func() { <-s.sem; s.wg.Done() }()
			s.attempt(&w, now)
		}()
	}
}

// claim starts an attempt: only the instance that moves the row on rings.
func (s *Scheduler) claim(w *models.WakeupCall, now time.Time) bool {
	due := *w.NextRunAt
	upd := map[string]interface{}{"status": models.WakeupRinging, "next_run_at": now.Add(Lease),
		"attempts": gorm.Expr("attempts + 1"), "last_run_at": now}
	if w.OccurrenceAt == nil {
		upd["occurrence_at"] = due
		w.OccurrenceAt = &due
	}
	res := s.DB.Model(&models.WakeupCall{}).Where("id = ? AND next_run_at = ? AND status IN ?",
		w.ID, due, []string{models.WakeupPending, models.WakeupActive}).Updates(upd)
	if res.Error != nil || res.RowsAffected != 1 {
		return false
	}
	w.Status, w.Attempts = models.WakeupRinging, w.Attempts+1
	w.NextRunAt = &due
	return true
}

func (s *Scheduler) attempt(w *models.WakeupCall, now time.Time) {
	// Too late to ring at all: a wake-up an hour late is worse than none.
	if w.Attempts == 1 && now.Sub(*w.NextRunAt) > MissAfter {
		Finish(s.DB, w, models.OutcomeMissed, "more than "+MissAfter.String()+" late (the phone system was down)", now)
		return
	}
	if !s.Dialer.IsConnected() {
		Finish(s.DB, w, models.OutcomeFailed, "the phone system isn't connected", now)
		return
	}
	var ext models.Extension
	if s.DB.Where("tenant_id = ? AND extension = ?", w.TenantID, w.Extension).First(&ext).Error != nil {
		Finish(s.DB, w, models.OutcomeFailed, "extension "+w.Extension+" doesn't exist", now)
		return
	}
	if w.RespectDND && ext.DoNotDisturb {
		Finish(s.DB, w, models.OutcomeDND, "skipped: the extension is on do not disturb", now)
		return
	}
	cmd, err := s.command(w)
	if err != nil {
		Finish(s.DB, w, models.OutcomeFailed, err.Error(), now)
		return
	}
	body, err := s.Dialer.DialAPI(cmd, (RingSeconds+15)*time.Second)
	if outcome, why := dialFailure(body, err); outcome != "" {
		Finish(s.DB, w, outcome, why, s.now())
		return
	}
	// Answered: the call is now with the feature code module, which plays
	// the message and reports how it went.
	log.WithFields(log.Fields{"wakeup_id": w.ID, "extension": w.Extension, "tenant_id": w.TenantID}).Info("wakeup: answered")
}

// CallerIDName is what the phone shows for a scheduled call.
func CallerIDName(purpose string) string {
	switch purpose {
	case models.PurposeReminder:
		return "Reminder"
	case models.PurposeCheckIn:
		return "Check-in call"
	}
	return "Wake-up call"
}

func (s *Scheduler) command(w *models.WakeupCall) (string, error) {
	var tenant models.Tenant
	if err := s.DB.Select("id", "domain").First(&tenant, w.TenantID).Error; err != nil {
		return "", fmt.Errorf("tenant not found")
	}
	if !validExtension(w.Extension) {
		return "", fmt.Errorf("invalid extension %q", w.Extension)
	}
	vars := []string{
		route.VarName + "=" + route.FeatureCodes,
		Var + "=" + w.UUID.String(),
		"domain_name=" + tenant.Domain,
		"ignore_early_media=true",
		fmt.Sprintf("originate_timeout=%d", RingSeconds),
		"origination_caller_id_name='" + CallerIDName(w.Purpose) + "'",
		"origination_caller_id_number=" + w.Extension,
	}
	return fmt.Sprintf("originate {%s}user/%s@%s '&socket(%s async full)'",
		strings.Join(vars, ","), w.Extension, tenant.Domain, route.Address()), nil
}

var causeRE = regexp.MustCompile(`^[A-Z][A-Z_]+$`)

// dialFailure reads originate's reply: "" when the call was answered. A
// refused call comes back as "-ERR CAUSE", which the event socket hands
// over as an error.
func dialFailure(body string, err error) (outcome, why string) {
	body = strings.TrimSpace(body)
	if err != nil {
		body = "-ERR " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(err.Error()), "-ERR"))
	}
	if strings.HasPrefix(body, "+OK") {
		return "", ""
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	if err != nil && !causeRE.MatchString(cause) {
		return models.OutcomeFailed, "couldn't ring: " + err.Error()
	}
	switch cause {
	case "USER_BUSY":
		return models.OutcomeBusy, "busy"
	case "NO_ANSWER", "NO_USER_RESPONSE", "ORIGINATOR_CANCEL", "CALL_REJECTED", "ALLOTTED_TIMEOUT", "NORMAL_CLEARING":
		return models.OutcomeNoAnswer, "no answer"
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		return models.OutcomeFailed, "the phone isn't registered"
	}
	if cause == "" {
		cause = "no reply"
	}
	return models.OutcomeFailed, "couldn't ring: " + cause
}

// validExtension keeps the dial string to digits and the few characters
// extensions use, so a stored value can't inject channel variables.
func validExtension(ext string) bool {
	if ext == "" || len(ext) > 32 {
		return false
	}
	for _, r := range ext {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
