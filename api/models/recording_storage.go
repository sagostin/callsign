package models

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// LimitRecordingStorage is the resource name of recording storage in a
// tenant's usage. It's measured in MB there, unlike the counted resources.
const LimitRecordingStorage LimitResource = "recording_storage"

const recordingGB = int64(1) << 30

// RecordingStorage is how much of its space a tenant's call recordings take.
type RecordingStorage struct {
	Used  int64 `json:"used_bytes"`
	Limit int64 `json:"limit_bytes"` // -1 = no limit
}

// Full reports that no new recording may start. One that's going on is
// finished, and nothing stored is deleted to make room.
func (s RecordingStorage) Full() bool { return s.Limit >= 0 && s.Used >= s.Limit }

// Percent is how full it is; 0 with no limit.
func (s RecordingStorage) Percent() int {
	if s.Limit <= 0 {
		return 0
	}
	return int(s.Used * 100 / s.Limit)
}

func (s RecordingStorage) String() string {
	used := fmt.Sprintf("%.1f GB", float64(s.Used)/float64(recordingGB))
	if s.Limit < 0 {
		return used
	}
	return fmt.Sprintf("%s of %.4g GB", used, float64(s.Limit)/float64(recordingGB))
}

// recordingLimit is a tenant's limit in bytes: its own (recording_storage_gb
// in its settings, set by a system admin), else its plan's. Below zero is no
// limit; so is a plan's 0, as recording is turned off by its module.
func recordingLimit(tenantSettings string, plan *TenantProfile) int64 {
	var s struct {
		GB interface{} `json:"recording_storage_gb"`
	}
	_ = json.Unmarshal([]byte(tenantSettings), &s)
	if gb, ok := s.GB.(float64); ok && gb != 0 {
		if gb < 0 {
			return -1
		}
		return int64(gb * float64(recordingGB))
	}
	if plan == nil || plan.RecordingStorage <= 0 {
		return -1
	}
	return int64(plan.RecordingStorage) * recordingGB
}

// RecordingStorageOf is a tenant's recording storage now.
func RecordingStorageOf(db *gorm.DB, tenantID uint) (RecordingStorage, error) {
	s := RecordingStorage{Limit: -1}
	var t Tenant
	if err := db.Select("id", "settings").Limit(1).Find(&t, tenantID).Error; err != nil {
		return s, err
	}
	plan, err := tenantProfile(db, tenantID)
	if err != nil {
		return s, err
	}
	s.Limit = recordingLimit(t.Settings, plan)
	err = db.Model(&CallRecording{}).Where("tenant_id = ?", tenantID).Select("COALESCE(SUM(file_size), 0)").Scan(&s.Used).Error
	return s, err
}

// RecordingStorageFull reports whether a tenant has no room for another
// recording. When that can't be told, it has: a call isn't lost to an error.
func RecordingStorageFull(db *gorm.DB, tenantID uint) bool {
	s, err := RecordingStorageOf(db, tenantID)
	return err == nil && s.Full()
}

// CanRecord reports whether a new recording may start: the tenant has
// recording on, and room.
func CanRecord(db *gorm.DB, tenantID uint) bool {
	return ModuleEnabled(db, tenantID, ModuleRecording) && !RecordingStorageFull(db, tenantID)
}
