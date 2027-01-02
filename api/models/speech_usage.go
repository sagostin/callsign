package models

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SpeechUsage is how many characters the system's speech providers spoke for
// a tenant in a calendar month (UTC). A tenant's own providers aren't
// counted, nor is audio that was already made or FreeSWITCH's own voices.
type SpeechUsage struct {
	TenantID   uint   `json:"tenant_id" gorm:"primaryKey;autoIncrement:false"`
	Month      string `json:"month" gorm:"primaryKey;size:7"` // 2026-12
	Characters int64  `json:"characters" gorm:"not null;default:0"`
}

// TableName keeps the name readable.
func (SpeechUsage) TableName() string { return "speech_usage" }

// ErrSpokenLimit is shown to people as it is.
var ErrSpokenLimit = errors.New("This is longer than what's left of this month's characters for speech providers' voices. Use a built-in voice, or a shorter text")

// spokenLimitKey is a tenant's own limit in its settings, set by a system
// admin in place of the one from its plan or the system: below 0 is none.
const spokenLimitKey = "spoken_characters"

func speechMonth(now time.Time) string { return now.UTC().Format("2006-01") }

// SpokenLimit is how many characters a tenant may have spoken a month; 0 is
// no limit.
func SpokenLimit(db *gorm.DB, tenantID uint) int64 {
	if n := tenantOverride(db, tenantID, spokenLimitKey); n != 0 {
		return int64(max(n, 0))
	}
	return int64(settingInt(tenantLayers(db, tenantID), SettingsCallHandling, SetCHSpokenPerMonth))
}

// SpokenCharacters is how many it had spoken this month.
func SpokenCharacters(db *gorm.DB, tenantID uint, now time.Time) (int64, error) {
	var n int64
	err := db.Model(&SpeechUsage{}).Where("tenant_id = ? AND month = ?", tenantID, speechMonth(now)).
		Select("COALESCE(SUM(characters), 0)").Scan(&n).Error
	return n, err
}

// TakeSpoken counts n characters before a provider is asked to speak them,
// or returns ErrSpokenLimit when they'd pass the limit. giveBack takes them
// off again, for when the provider didn't. It's one statement, so texts
// spoken at the same time, by any server, can't pass the limit together.
func TakeSpoken(db *gorm.DB, tenantID uint, n int, now time.Time) (giveBack func(), err error) {
	if tenantID == 0 || n <= 0 { // the system's own recordings
		return func() {}, nil
	}
	month, limit := speechMonth(now), SpokenLimit(db, tenantID)
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&SpeechUsage{TenantID: tenantID, Month: month}).Error; err != nil {
		return nil, err
	}
	row := func() *gorm.DB { return db.Model(&SpeechUsage{}).Where("tenant_id = ? AND month = ?", tenantID, month) }
	q := row()
	if limit > 0 {
		q = q.Where("characters + ? <= ?", n, limit)
	}
	res := q.Update("characters", gorm.Expr("characters + ?", n))
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrSpokenLimit
	}
	return func() { row().Update("characters", gorm.Expr("characters - ?", n)) }, nil
}

// SpokenByProvider is how many characters each speech provider, the
// system's or a tenant's own, spoke for a tenant in a calendar month (UTC),
// to hold against the provider's bill. Tenant 0 is the system's own shared
// recordings and tests. The limit goes by SpeechUsage.
type SpokenByProvider struct {
	TenantID   uint   `json:"tenant_id" gorm:"primaryKey;autoIncrement:false"`
	Month      string `json:"month" gorm:"primaryKey;size:7"`
	ProfileID  uint   `json:"profile_id" gorm:"primaryKey;autoIncrement:false"`
	Own        bool   `json:"own"` // the tenant's own provider
	Characters int64  `json:"characters" gorm:"not null;default:0"`
	Times      int64  `json:"times" gorm:"not null;default:0"`
}

// TableName keeps the name readable.
func (SpokenByProvider) TableName() string { return "spoken_by_provider" }

// CountSpoken adds what a provider spoke.
func CountSpoken(db *gorm.DB, tenantID uint, p *SpeechProfile, n int, now time.Time) error {
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "month"}, {Name: "profile_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"characters": gorm.Expr("spoken_by_provider.characters + ?", n), "times": gorm.Expr("spoken_by_provider.times + 1")}),
	}).Create(&SpokenByProvider{TenantID: tenantID, Month: speechMonth(now), ProfileID: p.ID, Own: p.TenantID != nil, Characters: int64(n), Times: 1}).Error
}
