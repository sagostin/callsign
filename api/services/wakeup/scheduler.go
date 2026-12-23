// Package wakeup rings scheduled wake-up calls.
package wakeup

import (
	"fmt"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Every is how often due calls are checked.
var Every = 20 * time.Second

// MissAfter is how late a call may ring (FreeSWITCH down, API restarting)
// before it is skipped as missed rather than ringing at the wrong hour.
var MissAfter = 30 * time.Minute

// Prompt is played when the guest answers.
const Prompt = "ivr/ivr-this_is_your_wakeup_call.wav"

// Dialer places calls; *esl.Manager satisfies it.
type Dialer interface {
	IsConnected() bool
	BgAPI(command string) (string, error)
}

// Scheduler rings due wake-up calls.
type Scheduler struct {
	DB     *gorm.DB
	Dialer Dialer
	Now    func() time.Time // tests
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

// RunDue rings every call whose time has come, once each.
func (s *Scheduler) RunDue() {
	now := s.now()
	var due []models.WakeupCall
	if err := s.DB.Where("status IN ? AND next_run_at IS NOT NULL AND next_run_at <= ?",
		[]string{models.WakeupPending, models.WakeupActive}, now).
		Order("next_run_at").Limit(200).Find(&due).Error; err != nil {
		log.WithError(err).Warn("wakeup: listing due calls failed")
		return
	}
	for i := range due {
		s.ring(&due[i], now)
	}
}

func (s *Scheduler) ring(w *models.WakeupCall, now time.Time) {
	late := now.Sub(*w.NextRunAt) > MissAfter
	if !late && (s.Dialer == nil || !s.Dialer.IsConnected()) {
		return // try again next tick
	}

	// Claim the run first: only the instance that moves next_run_at on rings.
	loc := models.TenantLocation(s.DB, w.TenantID)
	var next interface{}
	if w.Recurrence != models.WakeupOnce {
		if n := w.NextRun(now, loc); n != nil {
			next = *n
		}
	}
	claim := s.DB.Model(&models.WakeupCall{}).
		Where("id = ? AND next_run_at = ?", w.ID, *w.NextRunAt).
		Updates(map[string]interface{}{"next_run_at": next, "last_run_at": now})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return
	}

	result, status := "", models.WakeupCompleted
	if late {
		result, status = "missed: more than "+MissAfter.String()+" late", models.WakeupFailed
	} else if err := s.dial(w); err != nil {
		result, status = "failed: "+err.Error(), models.WakeupFailed
	} else {
		result = "dialled at " + now.In(loc).Format("2006-01-02 15:04")
	}
	upd := map[string]interface{}{"last_result": result}
	if w.Recurrence == models.WakeupOnce || next == nil {
		upd["status"] = status
	}
	if err := s.DB.Model(&models.WakeupCall{}).Where("id = ?", w.ID).Updates(upd).Error; err != nil {
		log.WithError(err).WithField("wakeup_id", w.ID).Warn("wakeup: saving result failed")
	}
	log.WithFields(log.Fields{"wakeup_id": w.ID, "extension": w.Extension, "tenant_id": w.TenantID}).Info("wakeup: " + result)
}

func (s *Scheduler) dial(w *models.WakeupCall) error {
	var tenant models.Tenant
	if err := s.DB.Select("id", "domain").First(&tenant, w.TenantID).Error; err != nil {
		return fmt.Errorf("tenant not found")
	}
	if !validExtension(w.Extension) {
		return fmt.Errorf("invalid extension %q", w.Extension)
	}
	cmd := fmt.Sprintf("originate {ignore_early_media=true,originate_timeout=60,origination_caller_id_name=Wakeup,origination_caller_id_number=%s,wakeup_call_id=%d}user/%s@%s &playback(%s)",
		w.Extension, w.ID, w.Extension, tenant.Domain, Prompt)
	_, err := s.Dialer.BgAPI(cmd)
	return err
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
