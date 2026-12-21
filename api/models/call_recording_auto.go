package models

import (
	"path/filepath"
	"time"

	"gorm.io/gorm"
)

// CallRecordingsRoot is where FreeSWITCH writes call recordings. The API
// container mounts the same /var/lib/freeswitch, so it can stream the files
// straight from CallRecording.FilePath.
const CallRecordingsRoot = "/var/lib/freeswitch/recordings"

// DefaultRecordingRetentionDays applies when the tenant has no profile, or
// the profile has no retention set.
const DefaultRecordingRetentionDays = 90

// CallRecordingPath returns where a call's recording goes:
// <root>/<domain>/<YYYY>/<MM>/<DD>/<name>.wav
func CallRecordingPath(domain, name string, at time.Time) string {
	return filepath.Join(CallRecordingsRoot, domain,
		at.Format("2006"), at.Format("01"), at.Format("02"), name+".wav")
}

// RecordingRetentionDays returns how long a tenant keeps recordings: its
// profile's RecordingRetention, or the default.
func RecordingRetentionDays(db *gorm.DB, tenantID uint) int {
	var t Tenant
	if err := db.Select("id", "profile_id").First(&t, tenantID).Error; err != nil || t.ProfileID == nil {
		return DefaultRecordingRetentionDays
	}
	var p TenantProfile
	if err := db.Select("id", "recording_retention").First(&p, *t.ProfileID).Error; err != nil || p.RecordingRetention <= 0 {
		return DefaultRecordingRetentionDays
	}
	return p.RecordingRetention
}
