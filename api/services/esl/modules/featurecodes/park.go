package featurecodes

import (
	"callsign/models"
	"fmt"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handlePark handles valet parking (auto slot assignment)
func handlePark(ctx *ExecutionContext) {
	fc := ctx.FeatureCode
	lotName := parkLot(ctx)

	// Find available slot
	slot, err := models.GetAvailableSlot(ctx.DB, ctx.TenantID, lotName)
	if err != nil {
		log.Warnf("No parking slots available")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}

	parkInSlot(ctx, slot, lotName, ctx.Params["announce"] != "no", fc.ParkTimeout)
}

// parkLot is the code's parking lot ("default" when unset).
func parkLot(ctx *ExecutionContext) string {
	if lot := strings.TrimSpace(ctx.Params["lot"]); lot != "" {
		return lot
	}
	return "default"
}

// parkSlotNumber reads the slot from the code's setting (dialled after
// the code, asked for, or fixed).
func parkSlotNumber(ctx *ExecutionContext) (int, bool) {
	n, err := strconv.Atoi(ctx.target("slot", promptBeep, 4))
	if err != nil || n < 0 {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return 0, false
	}
	return n, true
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
		ctx.Conn.Execute("playback", promptConfirm, true)
		ctx.Conn.Execute("say", fmt.Sprintf("en number iterated %d", slot.SlotNumber), true)
	}

	slot.ParkCall(ctx.DB, ctx.UUID, ctx.CallerID, ctx.CallerName, ctx.CallerID)
	lamp := models.ParkLampTarget(slot.SlotNumber)
	ctx.Service.Manager().Lamp(models.LampPark, lamp, ctx.Domain, true)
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
	ctx.Service.Manager().Lamp(models.LampPark, lamp, ctx.Domain, false)
	log.WithField("slot", slot.SlotNumber).Info("Park ended")
}

// handleParkSlot parks to a specific slot (e.g., *7001 for slot 01)
func handleParkSlot(ctx *ExecutionContext) {
	fc := ctx.FeatureCode
	slotNum, ok := parkSlotNumber(ctx)
	if !ok {
		return
	}
	lotName := parkLot(ctx)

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
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}

	parkInSlot(ctx, slot, lotName, true, fc.ParkTimeout)
}

// handleParkRetrieve retrieves from a parking slot
func handleParkRetrieve(ctx *ExecutionContext) {
	slotNum, ok := parkSlotNumber(ctx)
	if !ok {
		return
	}
	lotName := parkLot(ctx)

	// Get slot
	slot, err := models.GetSlotByNumber(ctx.DB, ctx.TenantID, slotNum, lotName)
	if err != nil || !slot.IsOccupied {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}

	// Free the slot before bridging: valet_park on an occupied slot connects
	// to the parked call and only returns when that conversation ends.
	slot.RetrieveCall(ctx.DB)
	ctx.Service.Manager().Lamp(models.LampPark, models.ParkLampTarget(slotNum), ctx.Domain, false)
	log.WithFields(log.Fields{
		"slot":   slotNum,
		"caller": ctx.CallerID,
	}).Info("Retrieving call from parking slot")

	ctx.Conn.Execute("valet_park", fmt.Sprintf("%s %d", valetLot(ctx.Domain, lotName), slotNum), true)
}
