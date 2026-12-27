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
	park(ctx, 0, ctx.Params["announce"] != "no")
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
	if err != nil || n < 1 {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return 0, false
	}
	return n, true
}

// park puts the call in slot number, or the first free one (0). It
// announces the slot and lights its lamp first: valet_park holds the call
// until someone picks it up, it goes back to the parker or it hangs up.
// services/parking frees the slot, on the switch's word.
func park(ctx *ExecutionContext, number int, announce bool) {
	lot, set := parkLot(ctx), models.ParkSettingsFor(ctx.DB, ctx.TenantID, ctx.FeatureCode.ParkTimeout)
	call := models.ParkedCall{UUID: ctx.UUID, CallerName: ctx.CallerName, CallerNumber: ctx.CallerID, ReturnSecs: set.ReturnSecs,
		ParkedBy: models.Transferrer(ctx.DB, ctx.TenantID, ctx.ReferredBy)}
	if call.ParkedBy == "" {
		// Dialled, not transferred here: the parker's own leg, usually
		// about to hand over the caller they have on hold.
		call.ParkedBy, call.Self = ctx.AuthExt, ctx.AuthExt != ""
	}
	slot, err := models.ParkInSlot(ctx.DB, ctx.TenantID, ctx.Domain, lot, number, set.Slots, call)
	if err != nil {
		log.WithError(err).WithFields(log.Fields{"domain": ctx.Domain, "slot": number}).Warn("Call not parked")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	ctx.Service.Manager().Lamp(models.LampPark, models.ParkLampTarget(slot.SlotNumber), ctx.Domain, true)
	log.WithFields(log.Fields{"slot": slot.SlotNumber, "caller": ctx.CallerID, "by": call.ParkedBy}).Info("Call parked")

	if announce {
		ctx.Conn.Execute("playback", promptConfirm, true)
		ctx.Conn.Execute("say", fmt.Sprintf("en number iterated %d", slot.SlotNumber), true)
	}
	if music := models.HoldMusic(ctx.DB, ctx.TenantID, nil); music != "" {
		// Passed on to a caller transferred into the slot.
		ctx.Conn.Execute("set", "valet_hold_music="+music, true)
	}
	ctx.Conn.Execute("valet_park", fmt.Sprintf("%s %d", models.ValetLot(ctx.Domain, lot), slot.SlotNumber), true)
}

// handleParkSlot parks to a specific slot (e.g., *5701 for slot 1)
func handleParkSlot(ctx *ExecutionContext) {
	if n, ok := parkSlotNumber(ctx); ok {
		park(ctx, n, true)
	}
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
	models.FreeSlot(ctx.DB, slot.CallUUID)
	ctx.Service.Manager().Lamp(models.LampPark, models.ParkLampTarget(slotNum), ctx.Domain, false)
	log.WithFields(log.Fields{
		"slot":   slotNum,
		"caller": ctx.CallerID,
	}).Info("Retrieving call from parking slot")

	ctx.Conn.Execute("valet_park", fmt.Sprintf("%s %d", models.ValetLot(ctx.Domain, lotName), slotNum), true)
}
