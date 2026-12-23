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

// DefaultDays applies to faxes with no box (or whose box was deleted).
const DefaultDays = 90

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

// Purge deletes every finished fax older than its box's retention
// (RetentionDays; 0 keeps them for good). It returns how many it deleted.
func Purge(db *gorm.DB, now time.Time) int {
	var boxes []models.FaxBox
	db.Unscoped().Select("id", "retention_days", "deleted_at").Find(&boxes)
	n := 0
	var live []uint
	for _, b := range boxes {
		if b.DeletedAt.Valid {
			continue // its faxes follow the default, below
		}
		live = append(live, b.ID)
		if b.RetentionDays <= 0 {
			continue
		}
		n += purge(db, now, b.RetentionDays, func(q *gorm.DB) *gorm.DB { return q.Where("fax_box_id = ?", b.ID) })
	}
	n += purge(db, now, DefaultDays, func(q *gorm.DB) *gorm.DB {
		if len(live) == 0 {
			return q
		}
		return q.Where("fax_box_id IS NULL OR fax_box_id NOT IN ?", live)
	})
	return n
}

// purge deletes the finished faxes scope picks that ended over days ago.
func purge(db *gorm.DB, now time.Time, days int, scope func(*gorm.DB) *gorm.DB) int {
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
