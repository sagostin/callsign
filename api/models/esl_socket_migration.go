package models

import (
	"callsign/services/esl/route"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// MigrateLegacyESLSockets rewrites stored dialplan XML that still targets the
// old one-listener-per-module socket addresses (127.0.0.N:9001) so it uses the
// single shared listener with callsign_app set. Safe to run on every startup.
// Call route.SetAddress first.
func MigrateLegacyESLSockets(db *gorm.DB) error {
	var dialplans []Dialplan
	if err := db.Unscoped().
		Where("dialplan_xml LIKE ?", "%:9001 async full%").
		Find(&dialplans).Error; err != nil {
		return err
	}

	updated := 0
	for _, dp := range dialplans {
		xml, changed := route.RewriteLegacy(dp.DialplanXML)
		if !changed {
			continue
		}
		if err := db.Unscoped().Model(&Dialplan{}).
			Where("id = ?", dp.ID).
			Update("dialplan_xml", xml).Error; err != nil {
			return err
		}
		updated++
	}
	if updated > 0 {
		log.Infof("Rewrote %d stored dialplan(s) to use the shared ESL socket", updated)
	}
	return nil
}
