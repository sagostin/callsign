package models

import (
	"os"
	"path/filepath"
	"strings"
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

// PurgeExpiredRecordings deletes call recordings whose retention has run
// out (ExpiresAt before now), with their transcripts, summaries and files
// under root, at most limit at a time. Rows with no expiry (older manual
// ones) and archived rows are kept. It returns how many it deleted.
func PurgeExpiredRecordings(db *gorm.DB, root string, now time.Time, limit int) (int, error) {
	var recs []CallRecording
	if err := db.Select("id", "file_path").
		Where("expires_at > ? AND expires_at < ? AND archived = ?", time.Unix(0, 0), now, false).
		Order("expires_at").Limit(limit).Find(&recs).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := DeleteSummaries(tx, AISourceRecording, rec.ID); err != nil {
				return err
			}
			if err := DeleteRecordingTranscripts(tx, rec.ID); err != nil {
				return err
			}
			return tx.Delete(&CallRecording{}, rec.ID).Error
		}); err != nil {
			return n, err
		}
		n++
		if p := filepath.Clean(rec.FilePath); rec.FilePath != "" && filepath.IsAbs(p) {
			if rel, err := filepath.Rel(filepath.Clean(root), p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				_ = os.Remove(p)
			}
		}
	}
	return n, nil
}
