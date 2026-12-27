// Package retention deletes faxes: one on request, or every fax older
// than its box keeps them.
package retention

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"gorm.io/gorm"
)

// batch is how many faxes one pass deletes at most.
const batch = 500

// finished are the statuses a fax can be deleted in: never while it is
// still being sent, received or passed through.
var finished = []string{models.FaxStatusComplete, models.FaxStatusFailed, models.FaxStatusCancelled}

// DeleteJob deletes a fax: its record, legs, deliveries, page results,
// notification log and its documents.
func DeleteJob(db *gorm.DB, job *models.FaxJob) error {
	if err := db.Unscoped().Delete(&models.FaxJob{}, job.ID).Error; err != nil {
		return err
	}
	db.Where("fax_job_id = ?", job.ID).Delete(&models.FaxAttempt{})
	db.Where("fax_job_id = ?", job.ID).Delete(&models.FaxDelivery{})
	db.Where("fax_job_id = ?", job.ID).Delete(&models.FaxPageResult{})
	db.Where("fax_job_id = ?", job.ID).Delete(&models.FaxNotificationLog{})
	for _, f := range []string{job.FileName, job.PDFFileName} {
		if f != "" && strings.HasPrefix(filepath.Clean(f), esl.FaxRoot+"/") {
			os.Remove(f)
		}
	}
	return nil
}

// Purge deletes every finished fax older than its box keeps them, or its
// tenant when the box has no value of its own, there is no box or the box was
// deleted (fax.retention_days; 0 keeps them for good). It returns how many it
// deleted.
func Purge(db *gorm.DB, now time.Time) int {
	var tenants []uint
	db.Unscoped().Model(&models.FaxJob{}).Distinct().Pluck("tenant_id", &tenants)
	n := 0
	for _, tenantID := range tenants {
		layers, err := models.LoadSettingLayers(db, tenantID, nil)
		if err != nil {
			// Without the settings the defaults could delete faxes that are
			// to be kept, so only a tenant that's gone gets those.
			var left int64
			if e := db.Model(&models.Tenant{}).Where("id = ?", tenantID).Count(&left).Error; e != nil || left > 0 {
				continue
			}
			layers = models.TenantSettingLayers(db, tenantID)
		}
		var boxes []models.FaxBox
		if db.Select("id", "retention_days").Where("tenant_id = ? AND retention_days IS NOT NULL", tenantID).Find(&boxes).Error != nil {
			continue
		}
		var own []uint
		for _, b := range boxes {
			own = append(own, b.ID)
			n += purge(db, now, layers.FaxRetentionDays(b.RetentionDays), func(q *gorm.DB) *gorm.DB {
				return q.Where("tenant_id = ? AND fax_box_id = ?", tenantID, b.ID)
			})
		}
		n += purge(db, now, layers.FaxRetentionDays(nil), func(q *gorm.DB) *gorm.DB {
			q = q.Where("tenant_id = ?", tenantID)
			if len(own) == 0 {
				return q
			}
			return q.Where("fax_box_id IS NULL OR fax_box_id NOT IN ?", own)
		})
	}
	return n
}

// purge deletes the finished faxes scope picks that ended over days ago (0:
// none).
func purge(db *gorm.DB, now time.Time, days int, scope func(*gorm.DB) *gorm.DB) int {
	if days <= 0 {
		return 0
	}
	cutoff := now.AddDate(0, 0, -days)
	n := 0
	for {
		var jobs []models.FaxJob
		scope(db.Unscoped().Model(&models.FaxJob{})).
			Where("status IN ? AND COALESCE(completed_at, created_at) < ?", finished, cutoff).
			Select("id", "file_name", "pdf_file_name").Limit(batch).Find(&jobs)
		for i := range jobs {
			if DeleteJob(db, &jobs[i]) == nil {
				n++
			}
		}
		if len(jobs) < batch {
			return n
		}
	}
}
