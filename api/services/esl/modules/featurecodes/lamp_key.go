package featurecodes

import (
	"fmt"
	"strings"

	"callsign/models"

	"gorm.io/gorm"
)

// lampKey is what pressing a phone key with a feature lamp does. The phone
// dials what its key watches ("park+*5701", "dnd+102"); it runs under the
// tenant's own code for the feature, so a code that is off stays off.
type lampKey struct {
	Code     *models.FeatureCode
	Function string
	Params   models.FeatureParams
	Dial     string // dial this instead
}

// pressedLampKey works out what the key dest, pressed by extension own
// ("" if the caller isn't signed in), does. nil: nothing.
func pressedLampKey(db *gorm.DB, tenantID uint, dest, own string) *lampKey {
	kind, target, ok := models.SplitLamp(dest)
	if !ok || target == "" {
		return nil
	}
	code := func(a models.FeatureCodeAction) *models.FeatureCode {
		var fc models.FeatureCode
		if db.Where("tenant_id = ? AND action = ? AND enabled = ?", tenantID, a, true).Order(`"order" ASC, id ASC`).First(&fc).Error != nil {
			return nil
		}
		return &fc
	}
	switch kind {
	case models.LampPark:
		// A call waits there: pick it up. The slot is free: park there.
		slot, ok := models.ParkLampSlot(target)
		if !ok {
			return nil
		}
		action := models.FCActionParkSlot
		var held int64
		db.Model(&models.ParkSlot{}).Where("tenant_id = ? AND slot_number = ? AND is_occupied = ?", tenantID, slot, true).Count(&held)
		if held > 0 {
			action = models.FCActionParkRetrieve
		}
		if fc := code(action); fc != nil {
			return &lampKey{Dial: fmt.Sprintf("%s%02d", fc.Code, slot)}
		}
	case models.LampFlow:
		fc := code(models.FCActionCallFlowToggle)
		if fc == nil {
			fc = &models.FeatureCode{Code: target, Action: models.FCActionCallFlowToggle}
		}
		return &lampKey{Code: fc, Function: models.FnCallFlowToggle,
			Params: models.FeatureParams{"call_flow": "fixed", "fixed_call_flow": target}}
	case models.LampDND, models.LampForward:
		// Only one's own: the lamp of another extension is for looking at.
		if own == "" || !strings.EqualFold(own, target) {
			return nil
		}
		if kind == models.LampDND {
			if fc := code(models.FCActionDND); fc != nil {
				return &lampKey{Code: fc, Function: models.FnDNDSet, Params: models.FeatureParams{"mode": "toggle"}}
			}
		} else if fc := code(models.FCActionCallForward); fc != nil {
			return &lampKey{Code: fc, Function: models.FnCallForwardSet, Params: models.FeatureParams{"mode": "toggle", "type": "all"}}
		}
	}
	return nil
}
