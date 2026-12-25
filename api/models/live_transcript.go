package models

import (
	"time"

	"gorm.io/gorm"
)

// How a transcript was made.
const (
	TranscriptSourceRecording = "recording" // from the recording's file
	TranscriptSourceLive      = "live"      // during the call
)

// LiveTranscriptFor is the call's live transcript, if it has one.
func LiveTranscriptFor(db *gorm.DB, tenantID uint, callUUID string) (*Transcription, bool) {
	if callUUID == "" {
		return nil, false
	}
	var t Transcription
	if db.Where("tenant_id = ? AND source = ? AND call_uuid = ?", tenantID, TranscriptSourceLive, callUUID).
		First(&t).Error != nil {
		return nil, false
	}
	return &t, true
}

// LinkLiveTranscript gives a recording the live transcript of its call, so
// it shows with the recording and goes when the recording does. It reports
// whether the recording has one.
func LinkLiveTranscript(db *gorm.DB, rec *CallRecording) bool {
	if rec.CallUUID == "" {
		return false
	}
	db.Model(&Transcription{}).
		Where("tenant_id = ? AND source = ? AND call_uuid = ? AND call_recording_id = 0", rec.TenantID, TranscriptSourceLive, rec.CallUUID).
		Update("call_recording_id", rec.ID)
	var t Transcription
	if db.Select("id", "status").Where("call_recording_id = ? AND source = ?", rec.ID, TranscriptSourceLive).
		First(&t).Error != nil {
		return false
	}
	// The recording shows as transcribed once the call's lines are saved.
	if string(t.Status) == AIJobDone {
		db.Model(&CallRecording{}).Where("id = ? AND transcription_status IN ?", rec.ID, []string{"", AIJobSkipped}).
			Updates(map[string]interface{}{"transcription_status": AIJobDone, "transcription_error": ""})
	}
	return true
}

// PurgeExpiredLiveTranscripts deletes live transcripts of calls with no
// recording once they're older than the tenant's recording retention.
// Those linked to a recording go with it. It returns how many it deleted.
func PurgeExpiredLiveTranscripts(db *gorm.DB, now time.Time) (int, error) {
	var tenants []uint
	if err := db.Model(&Transcription{}).Where("source = ? AND call_recording_id = 0", TranscriptSourceLive).
		Distinct().Pluck("tenant_id", &tenants).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, tenantID := range tenants {
		cutoff := now.AddDate(0, 0, -RecordingRetentionDays(db, tenantID))
		var ids []uint
		db.Unscoped().Model(&Transcription{}).
			Where("tenant_id = ? AND source = ? AND call_recording_id = 0 AND created_at < ?", tenantID, TranscriptSourceLive, cutoff).
			Pluck("id", &ids)
		if len(ids) == 0 {
			continue
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Unscoped().Where("transcription_id IN ?", ids).Delete(&TranscriptionSegment{}).Error; err != nil {
				return err
			}
			return tx.Unscoped().Where("id IN ?", ids).Delete(&Transcription{}).Error
		}); err != nil {
			return n, err
		}
		n += len(ids)
	}
	return n, nil
}
