package featurecodes

import (
	"strings"

	"callsign/models"
	"callsign/services/broadcast"

	log "github.com/sirupsen/logrus"
)

// answerBroadcastCall plays a broadcast's message to whoever answered, and
// offers to stop these calls.
func answerBroadcastCall(ctx *ExecutionContext, token string) {
	r, c, ok := broadcast.Answered(ctx.DB, ctx.TenantID, token)
	if !ok {
		log.WithField("uuid", ctx.UUID).Warn("Broadcast: answered, but no recipient matches the call")
		return
	}
	ctx.Conn.Execute("sleep", "800", true) // time to say hello
	if f := models.ResolveIVRAudio(ctx.DB, ctx.TenantID, c.Play); f != "" {
		ctx.Conn.Execute("playback", f, true)
	} else {
		ctx.sayText(c.Say)
	}
	if !c.OptOut || !strings.HasPrefix(r.Number, "+") || ctx.hungUp() {
		return
	}
	if ctx.readDigits(ctx.spokenFile("To stop getting these calls, press 9."), 1, 1, 4000) != "9" {
		return
	}
	if err := models.AddBroadcastOptOut(ctx.DB, ctx.TenantID, r.Number, c.ID); err != nil {
		log.WithError(err).WithField("campaign_id", c.ID).Error("Broadcast: couldn't save an opt-out")
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	ctx.DB.Model(&models.BroadcastRecipient{}).Where("id = ?", r.ID).Update("opted_out", true)
	ctx.sayText("You won't get these calls again. Goodbye.")
}
