package featurecodes

import (
	"callsign/models"
	"fmt"
	"strconv"

	log "github.com/sirupsen/logrus"
)

// handlePark handles valet parking (auto slot assignment)
func handlePark(ctx *ExecutionContext) {
	fc := ctx.FeatureCode
	lotName := fc.ParkLotName
	if lotName == "" {
		lotName = "default"
	}

	// Find available slot
	slot, err := models.GetAvailableSlot(ctx.DB, ctx.TenantID, lotName)
	if err != nil {
		log.Warnf("No parking slots available")
		ctx.Conn.Execute("playback", "ivr/ivr-no_parking_slots_available.wav", true)
		return
	}

	parkInSlot(ctx, slot, lotName, fc.ParkAnnounce, fc.ParkTimeout)
}

// valetLot is the mod_valet_parking lot for a tenant's parking lot. Lots
// are per tenant so slot numbers don't collide across tenants.
func valetLot(domain, lotName string) string {
	if lotName == "" || lotName == "default" {
		return domain
	}
	return domain + "-" + lotName
}

// parkInSlot announces the slot, marks it taken, then parks the caller.
// valet_park holds the caller until someone retrieves them, the park
// times out or they hang up, so everything the caller should hear, and
// the BLF lamp, comes first; the slot is freed when the park ends.
func parkInSlot(ctx *ExecutionContext, slot *models.ParkSlot, lotName string, announce bool, timeout int) {
	if announce {
		ctx.Conn.Execute("playback", "ivr/ivr-call_parked_at.wav", true)
		ctx.Conn.Execute("say", fmt.Sprintf("en number iterated %d", slot.SlotNumber), true)
	}

	slot.ParkCall(ctx.DB, ctx.UUID, ctx.CallerID, ctx.CallerName, ctx.CallerID)
	blf := fmt.Sprintf("park+*57%02d", slot.SlotNumber)
	ctx.Service.sendPresenceNotify(ctx.Domain, blf, "confirmed")
	log.WithFields(log.Fields{"slot": slot.SlotNumber, "caller": ctx.CallerID}).Info("Call parked")

	if timeout > 0 {
		ctx.Conn.Execute("set", fmt.Sprintf("valet_parking_timeout=%d", timeout), true)
	}
	ctx.Conn.Execute("valet_park", fmt.Sprintf("%s %d", valetLot(ctx.Domain, lotName), slot.SlotNumber), true)

	// The park is over. Free the slot unless another call has taken it
	// since (the retriever frees it first; see handleParkRetrieve).
	ctx.DB.Model(&models.ParkSlot{}).
		Where("id = ? AND call_uuid = ?", slot.ID, ctx.UUID).
		Updates(map[string]interface{}{
			"is_occupied": false, "call_uuid": "", "parked_by": "",
			"caller_id_name": "", "caller_id_number": "", "blf_state": "idle",
		})
	ctx.Service.sendPresenceNotify(ctx.Domain, blf, "terminated")
	log.WithField("slot", slot.SlotNumber).Info("Park ended")
}

// handleParkSlot parks to a specific slot (e.g., *7001 for slot 01)
func handleParkSlot(ctx *ExecutionContext) {
	fc := ctx.FeatureCode

	// Get slot number from regex capture or action_data
	slotStr := ctx.GetCapture("slot")
	if slotStr == "" {
		slotStr = ctx.GetCapture("1") // Numbered capture
	}
	if slotStr == "" {
		slotStr = fc.ActionData
	}

	if slotStr == "" {
		// Prompt for slot
		ctx.Conn.Execute("playback", "ivr/ivr-enter_slot_number.wav", true)
		if ev, err := ctx.Conn.Execute("read", "1 4 tone_stream://%(250,50,440) slot 5000 #", true); err == nil {
			slotStr = ev.Get("Variable_slot")
		}
	}

	slotNum, err := strconv.Atoi(slotStr)
	if err != nil {
		ctx.Conn.Execute("playback", "ivr/ivr-invalid_slot.wav", true)
		return
	}

	lotName := fc.ParkLotName
	if lotName == "" {
		lotName = "default"
	}

	// Get or create slot
	slot, err := models.GetSlotByNumber(ctx.DB, ctx.TenantID, slotNum, lotName)
	if err != nil {
		// Create slot if doesn't exist
		slot = &models.ParkSlot{
			TenantID:   ctx.TenantID,
			Domain:     ctx.Domain,
			SlotNumber: slotNum,
			LotName:    lotName,
		}
		ctx.DB.Create(slot)
	}

	if slot.IsOccupied {
		ctx.Conn.Execute("playback", "ivr/ivr-slot_occupied.wav", true)
		return
	}

	parkInSlot(ctx, slot, lotName, true, fc.ParkTimeout)
}

// handleParkRetrieve retrieves from a parking slot
func handleParkRetrieve(ctx *ExecutionContext) {
	fc := ctx.FeatureCode

	// Get slot number from regex capture
	slotStr := ctx.GetCapture("slot")
	if slotStr == "" {
		slotStr = ctx.GetCapture("1")
	}
	if slotStr == "" {
		slotStr = fc.ActionData
	}

	if slotStr == "" {
		// Prompt for slot
		ctx.Conn.Execute("playback", "ivr/ivr-enter_slot_number.wav", true)
		if ev, err := ctx.Conn.Execute("read", "1 4 tone_stream://%(250,50,440) slot 5000 #", true); err == nil {
			slotStr = ev.Get("Variable_slot")
		}
	}

	slotNum, err := strconv.Atoi(slotStr)
	if err != nil {
		ctx.Conn.Execute("playback", "ivr/ivr-invalid_slot.wav", true)
		return
	}

	lotName := fc.ParkLotName
	if lotName == "" {
		lotName = "default"
	}

	// Get slot
	slot, err := models.GetSlotByNumber(ctx.DB, ctx.TenantID, slotNum, lotName)
	if err != nil || !slot.IsOccupied {
		ctx.Conn.Execute("playback", "ivr/ivr-slot_not_found.wav", true)
		return
	}

	// Free the slot before bridging: valet_park on an occupied slot connects
	// to the parked call and only returns when that conversation ends.
	slot.RetrieveCall(ctx.DB)
	ctx.Service.sendPresenceNotify(ctx.Domain, fmt.Sprintf("park+*57%02d", slotNum), "terminated")
	log.WithFields(log.Fields{
		"slot":   slotNum,
		"caller": ctx.CallerID,
	}).Info("Retrieving call from parking slot")

	ctx.Conn.Execute("valet_park", fmt.Sprintf("%s %d", valetLot(ctx.Domain, lotName), slotNum), true)
}
