package tts

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"callsign/models"
	"callsign/services/speech"
)

// told holds the tenants and months whose limit was logged.
var told sync.Map

// Speak has a provider say text for a tenant, and counts it against the
// tenant's characters a month unless the provider is the tenant's own. What
// each provider spoke is counted either way.
func Speak(ctx context.Context, db *gorm.DB, tenantID uint, p *models.SpeechProfile, text, voice string, speed float64) ([]byte, error) {
	now, n := time.Now(), utf8.RuneCountInString(text)
	count := func() {
		if err := models.CountSpoken(db, tenantID, p, n, now); err != nil {
			log.WithField("tenant_id", tenantID).Warn("Spoken characters weren't counted: ", err)
		}
	}
	if p.TenantID != nil {
		sound, err := speech.Speak(ctx, p, text, voice, speed)
		if err == nil {
			count()
		}
		return sound, err
	}
	giveBack, err := models.TakeSpoken(db, tenantID, n, now)
	if err != nil {
		if errors.Is(err, models.ErrSpokenLimit) {
			if _, before := told.LoadOrStore(fmt.Sprint(tenantID, now.UTC().Format(" 2006-01")), true); !before {
				log.WithField("tenant_id", tenantID).Warn("The tenant is at its spoken characters for this month: text that doesn't fit is said in the built-in voice")
			}
		}
		return nil, err
	}
	sound, err := speech.Speak(ctx, p, text, voice, speed)
	if err != nil {
		giveBack()
	} else {
		count()
	}
	return sound, err
}
