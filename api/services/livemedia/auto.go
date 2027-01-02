package livemedia

import (
	"errors"
	"strings"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// Bridged starts automatic live transcription on a call that just
// connected, when its tenant has it on and one of the call's extensions is
// included. get reads a header of the CHANNEL_BRIDGE event (named as the
// event socket client gives them: Unique-Id, Variable_user_name), which is
// the calling leg's: its stream carries both parties. A refusal (the limits,
// the minutes, the module) is kept on the call for the operator panel and
// logged once; it isn't retried.
func (m *Manager) Bridged(get func(string) string) {
	callUUID := get("Unique-Id")
	if !callUUIDRe.MatchString(callUUID) {
		return
	}
	domain := firstOf(get("Variable_domain_name"), get("Variable_dialed_domain"))
	if domain == "" {
		return
	}
	var tenant models.Tenant
	if m.cfg.DB.Select("id").Where("domain = ?", domain).First(&tenant).Error != nil {
		return
	}
	db := m.cfg.DB
	if !models.ModuleEnabled(db, tenant.ID, models.ModuleTranscription) ||
		models.TranscriptionSettingsFor(db, tenant.ID).LiveMode != models.TranscribeAutomatic {
		return
	}
	if !m.includes(tenant.ID, partyNumbers(get)) {
		return
	}
	err := m.Start(tenant.ID, callUUID, "automatic")
	switch {
	case err == nil, errors.Is(err, ErrStreaming):
		return
	case errors.Is(err, ErrBadCall):
		return
	}
	m.refused(tenant.ID, callUUID, err)
}

// includes reports whether automatic live transcription takes a call
// between these numbers: if any is one of the tenant's extensions, when one
// of those is included; otherwise by the tenant's own switch.
func (m *Manager) includes(tenantID uint, numbers []string) bool {
	var exts []models.Extension
	if len(numbers) > 0 {
		m.cfg.DB.Where("tenant_id = ? AND extension IN ?", tenantID, numbers).Find(&exts)
	}
	if len(exts) == 0 {
		return models.LiveAutoTranscribe(m.cfg.DB, tenantID, nil)
	}
	for i := range exts {
		if models.LiveAutoTranscribe(m.cfg.DB, tenantID, &exts[i]) {
			return true
		}
	}
	return false
}

// refused keeps why an automatic start didn't happen, until the call ends.
func (m *Manager) refused(tenantID uint, callUUID string, err error) {
	m.cfg.DB.Where("call_uuid = ?", callUUID).Delete(&models.LiveStream{})
	m.cfg.DB.Create(&models.LiveStream{TenantID: tenantID, CallUUID: callUUID, StartedBy: "automatic",
		StartedAt: time.Now(), State: models.LiveStreamFailed, Error: truncate(err.Error(), 255)})
	log.WithFields(log.Fields{"call": callUUID, "tenant": tenantID}).
		Warnf("Automatic live transcription didn't start: %v", err)
}

// partyNumbers are the user and dialed numbers an event names, without
// duplicates or empties.
func partyNumbers(get func(string) string) []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range []string{"Variable_user_name", "Variable_dialed_user", "Caller-Caller-Id-Number",
		"Caller-Destination-Number", "Other-Leg-Caller-Id-Number", "Other-Leg-Destination-Number"} {
		v := strings.TrimSpace(get(h))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
