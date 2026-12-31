// Package recordingstorage watches how full each tenant's recording storage
// is, and tells its admins before recording stops.
package recordingstorage

import (
	"fmt"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// warnAt is how full, in percent, admins are first told at.
const warnAt = 80

// Watcher checks every tenant each time Check is called.
type Watcher struct {
	DB *gorm.DB
	// SendEmail sends one message through the tenant's mail server.
	SendEmail func(tenantSettings, to, subject, body string) error
	// Changed is called when some tenant became full or has room again:
	// outbound calls take that from a cached dialplan.
	Changed func()

	full map[uint]bool
}

// Check emails the admins of tenants that passed a level since they were
// last told, and reports changes.
func (w *Watcher) Check() {
	var tenants []models.Tenant
	if err := models.Here(w.DB, "id").Select("id", "name", "settings", "recording_alert").Where("enabled = ?", true).Find(&tenants).Error; err != nil {
		log.WithError(err).Error("Recording storage: couldn't list tenants")
		return
	}
	full, changed := map[uint]bool{}, false
	for _, t := range tenants {
		s, err := models.RecordingStorageOf(w.DB, t.ID)
		if err != nil {
			log.WithError(err).WithField("tenant", t.ID).Error("Recording storage: couldn't check a tenant")
			full[t.ID] = w.full[t.ID]
			continue
		}
		full[t.ID] = s.Full()
		changed = changed || full[t.ID] != w.full[t.ID]
		level := 0
		if s.Full() {
			level = 100
		} else if s.Percent() >= warnAt {
			level = warnAt
		}
		if level == t.RecordingAlert || !models.ModuleEnabled(w.DB, t.ID, models.ModuleRecording) {
			continue
		}
		if level > t.RecordingAlert && !w.tell(t, s) {
			continue // tried again next time
		}
		w.DB.Model(&models.Tenant{}).Where("id = ?", t.ID).UpdateColumn("recording_alert", level)
	}
	w.full = full
	if changed && w.Changed != nil {
		w.Changed()
	}
}

// tell emails the tenant's admins; false when nobody got it.
func (w *Watcher) tell(t models.Tenant, s models.RecordingStorage) bool {
	var to []string
	w.DB.Model(&models.User{}).Where("tenant_id = ? AND role = ? AND enabled = ? AND email <> ''", t.ID, models.RoleTenantAdmin, true).Pluck("email", &to)
	subject := fmt.Sprintf("Call recording storage is %d%% full", s.Percent())
	body := fmt.Sprintf("Call recordings for %s take up %s.\n\nWhen the storage is full, new calls won't be recorded. Recordings you already have are kept.\n", t.Name, s)
	if s.Full() {
		subject = "Calls are no longer being recorded: storage is full"
		body = fmt.Sprintf("Call recordings for %s take up %s, so new calls aren't being recorded. Recordings you already have are kept.\n", t.Name, s)
	}
	body += "\nTo make room, delete recordings you don't need on the Call Recordings page, keep them for fewer days, or ask your provider for more storage.\n"
	sent := false
	for _, addr := range to {
		if err := w.SendEmail(t.Settings, addr, subject, body); err != nil {
			log.WithError(err).WithField("tenant", t.ID).Warn("Recording storage: couldn't email an admin")
			continue
		}
		sent = true
	}
	log.WithFields(log.Fields{"tenant": t.ID, "storage": s.String(), "told": sent}).Warn("Recording storage is running out")
	return sent
}
