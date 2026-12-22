package models

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LastCaller is the most recent call to an extension, for call return
// (*69). Call control records it as the extension starts to ring; one row
// per extension, overwritten each call.
type LastCaller struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TenantID  uint      `json:"tenant_id" gorm:"not null;uniqueIndex:idx_last_caller"`
	Extension string    `json:"extension" gorm:"size:32;not null;uniqueIndex:idx_last_caller"`
	Number    string    `json:"number"`
	Name      string    `json:"name"`
	Hidden    bool      `json:"hidden"` // the caller withheld their number
	At        time.Time `json:"at"`
}

// RecordLastCaller remembers who just called an extension. A call from
// the extension to itself isn't recorded.
func RecordLastCaller(db *gorm.DB, tenantID uint, ext, number, name string, hidden bool) error {
	number = strings.TrimSpace(number)
	if tenantID == 0 || ext == "" || number == "" || number == ext {
		return nil
	}
	if strings.EqualFold(number, "anonymous") || strings.EqualFold(number, "restricted") {
		hidden = true
	}
	row := LastCaller{TenantID: tenantID, Extension: ext, Number: number, Name: name, Hidden: hidden, At: time.Now()}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "extension"}},
		DoUpdates: clause.AssignmentColumns([]string{"number", "name", "hidden", "at"}),
	}).Create(&row).Error
}

// LastCallerOf returns who last called an extension, if anyone has.
func LastCallerOf(db *gorm.DB, tenantID uint, ext string) (LastCaller, bool) {
	var lc LastCaller
	err := db.Where("tenant_id = ? AND extension = ?", tenantID, ext).First(&lc).Error
	return lc, err == nil
}
