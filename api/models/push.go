package models

import (
	"fmt"
	"strconv"
	"time"

	"callsign/services/esl/route"

	"gorm.io/gorm"
)

// PushSubscription is a browser or installed app that can be woken for a
// call while it's closed. There's one for each softphone sign-in.
type PushSubscription struct {
	ID        uint `gorm:"primaryKey"`
	CreatedAt time.Time
	UpdatedAt time.Time

	TenantID             uint `gorm:"index;not null"`
	ExtensionID          uint `gorm:"index;not null"`
	ClientRegistrationID uint `gorm:"uniqueIndex;not null"`
	// SessionKey is the portal sign-in it came from: when that has ended,
	// calls don't show here.
	SessionKey string `gorm:"size:64;index;not null"`

	// Where the browser's maker takes messages for it, and its keys.
	Endpoint string `gorm:"type:text;not null"`
	P256dh   string `gorm:"size:200;not null"`
	Auth     string `gorm:"type:text;not null"` // sealed (SealSecret)
}

// PushKey is the server's own key pair, which push services know it by.
// Browsers' subscriptions only work with the key they were made with.
type PushKey struct {
	ID        uint `gorm:"primaryKey"`
	CreatedAt time.Time
	Private   string `gorm:"type:text;not null"` // sealed (SealSecret)
}

// WakeVar carries a subscription's id to the wake module.
const WakeVar = "callsign_wake"

// WakeHeader tells the app which push a call belongs to.
const WakeHeader = "X-Callsign-Wake"

// livePush is a query for subscriptions whose sign-in still lasts.
func livePush(db *gorm.DB, now time.Time) *gorm.DB {
	now = now.UTC()
	return db.Model(&PushSubscription{}).Where("session_key IN (?)", db.Model(&AuthSession{}).Select("key").
		Where("revoked_at IS NULL AND expires_at > ? AND idle_until > ?", now, now))
}

// LivePushSubscription is a subscription that may be told of a call now,
// with the sign-in it wakes; nil when there's none.
func LivePushSubscription(db *gorm.DB, id uint) (*PushSubscription, *ClientRegistration, *Extension) {
	var s PushSubscription
	if id == 0 || livePush(db, time.Now()).Where("id = ?", id).First(&s).Error != nil {
		return nil, nil, nil
	}
	var reg ClientRegistration
	if db.Where("id = ? AND extension_id = ? AND enabled = ?", s.ClientRegistrationID, s.ExtensionID, true).First(&reg).Error != nil {
		return nil, nil, nil
	}
	var ext Extension
	if db.Where("id = ? AND tenant_id = ? AND enabled = ?", s.ExtensionID, s.TenantID, true).First(&ext).Error != nil ||
		!SoftphoneAllowed(db, &ext) {
		return nil, nil, nil
	}
	return &s, &reg, &ext
}

// markWakes notes which endpoints can be woken.
func markWakes(db *gorm.DB, ext *Extension, endpoints []Endpoint) {
	var subs []PushSubscription
	if livePush(db, time.Now()).Where("extension_id = ?", ext.ID).Find(&subs).Error != nil {
		return
	}
	for i := range endpoints {
		for _, s := range subs {
			if id := endpoints[i].ClientRegistrationID; id != nil && *id == s.ClientRegistrationID {
				endpoints[i].wake = s.ID
			}
		}
	}
}

// WakeLeg starts the dial string of a closed app's leg. It only rings:
// "loopback/app=…" would do too, but starts its audio at once, and the first
// leg with audio stops the others.
const WakeLeg = "loopback/socket:"

// WakeLegs are legs that ring closed apps. FreeSWITCH can only ring what's
// signed in, so each runs on the server: the wake module shows the call on
// the device, waits for its app to sign in, then rings that.
func WakeLegs(endpoints []Endpoint) []string {
	var legs []string
	for _, e := range endpoints {
		if e.wake != 0 {
			legs = append(legs, fmt.Sprintf("[%s=%s,%s=%s,process_cdr=false]%s%s async full/default/inline",
				route.VarName, route.Wake, WakeVar, strconv.FormatUint(uint64(e.wake), 10), WakeLeg, route.Address()))
		}
	}
	return legs
}
