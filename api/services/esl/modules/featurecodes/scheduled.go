package featurecodes

import (
	"fmt"
	"time"

	"callsign/models"
	"callsign/services/wakeup"

	log "github.com/sirupsen/logrus"
)

// The answered leg of a scheduled call (wake-up, reminder, check-in): the
// worker placed it with scheduled_call=<uuid> and the socket brings it
// here. Play the message, ask for 1 or 2 if the call wants confirming,
// and report how it went.

const (
	promptWakeup  = "ivr/ivr-this_is_your_wakeup_call.wav"
	promptGoodbye = "voicemail/vm-goodbye.wav"
	menuTries     = 3
)

// scheduledMessage plays what the call is for.
func (ctx *ExecutionContext) scheduledMessage(w *models.WakeupCall) {
	if f := models.ResolveIVRAudio(ctx.DB, ctx.TenantID, w.Prompt); f != "" {
		ctx.Conn.Execute("playback", f, true)
		return
	}
	switch w.Purpose {
	case models.PurposeReminder:
		ctx.sayText("This is your reminder call.")
	case models.PurposeCheckIn:
		ctx.sayText("This is your check-in call.")
	default:
		ctx.Conn.Execute("playback", promptWakeup, true)
	}
}

// scheduledMenu is what to press, given the snoozes left.
func scheduledMenu(w *models.WakeupCall) string {
	if w.SnoozeMin > 0 && w.Snoozes < models.MaxWakeupSnoozes {
		return fmt.Sprintf("Press 1 to confirm. Press 2 to snooze for %d minutes.", w.SnoozeMin)
	}
	return "Press 1 to confirm."
}

func answerScheduledCall(ctx *ExecutionContext, token string) {
	var w models.WakeupCall
	if ctx.DB.Where("uuid = ? AND tenant_id = ? AND status = ?", token, ctx.TenantID, models.WakeupRinging).First(&w).Error != nil {
		log.WithField("uuid", ctx.UUID).Warn("Scheduled call: answered, but no attempt is under way for it")
		return
	}
	ctx.Conn.Execute("sleep", "500", true) // the phone's audio settles after answering
	if !w.Confirm {
		ctx.scheduledMessage(&w)
		ctx.Conn.Execute("playback", promptGoodbye, true)
		wakeup.Finish(ctx.DB, &w, models.OutcomeAnswered, "answered", time.Now())
		return
	}
	snooze := w.SnoozeMin > 0 && w.Snoozes < models.MaxWakeupSnoozes
	for try := 0; try < menuTries; try++ {
		ctx.scheduledMessage(&w)
		switch ctx.readDigits(ctx.spokenFile(scheduledMenu(&w)), 1, 1, 5000) {
		case "1":
			ctx.sayText("Thank you.")
			ctx.Conn.Execute("playback", promptGoodbye, true)
			wakeup.Finish(ctx.DB, &w, models.OutcomeConfirmed, "confirmed", time.Now())
			return
		case "2":
			if snooze {
				ctx.sayText(fmt.Sprintf("I'll call you again in %d minutes.", w.SnoozeMin))
				wakeup.Finish(ctx.DB, &w, models.OutcomeSnoozed, "snoozed", time.Now())
				return
			}
		}
		if ctx.hungUp() {
			break
		}
	}
	wakeup.Finish(ctx.DB, &w, models.OutcomeAnswered, "answered, but not confirmed", time.Now())
}

// answerMessageCall plays a call request's message (POST /v1/calls with
// on_answer and no "to") to whoever answered.
func answerMessageCall(ctx *ExecutionContext, token string) {
	var cr models.CallRequest
	if ctx.DB.Where("uuid = ? AND tenant_id = ?", token, ctx.TenantID).First(&cr).Error != nil {
		log.WithField("uuid", ctx.UUID).Warn("Call request: answered, but no request matches it")
		return
	}
	// Twice: a phone that answers by itself may miss the start.
	for i := 0; i < 2; i++ {
		ctx.Conn.Execute("sleep", "600", true)
		if ctx.hungUp() {
			return
		}
		if f := models.ResolveIVRAudio(ctx.DB, ctx.TenantID, cr.Play); f != "" {
			ctx.Conn.Execute("playback", f, true)
		} else {
			ctx.sayText(cr.Say)
		}
	}
}
