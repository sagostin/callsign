package models

import "gorm.io/gorm"

// ExtensionHistory is the latest calls an extension made, answered or
// missed. The numbers on a call aren't enough: a call out shows the
// company's number as its caller, and one that came by a number, a menu or a
// queue was made to that.
func ExtensionHistory(db *gorm.DB, tenantID uint, ext string, limit int) ([]CallRecord, error) {
	calls := []CallRecord{}
	if ext == "" {
		return calls, nil
	}
	reached := db.Model(&CallEvent{}).Select("call_uuid").Where("tenant_id = ? AND kind = ? AND number = ?", tenantID, StepExtension, ext)
	err := db.Where("tenant_id = ? AND (caller_id_number = ? OR destination_number = ? OR extension = ? OR answered_by = ? OR aleg_uuid IN (?))",
		tenantID, ext, ext, ext, ext, reached).Order("start_time DESC").Limit(limit).Find(&calls).Error
	return calls, err
}
