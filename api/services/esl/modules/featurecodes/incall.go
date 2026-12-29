package featurecodes

import (
	"callsign/models"
	"callsign/services/esl"
	"fmt"
	"regexp"
	"strings"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// promptDialTone asks for the number after an in-call code.
const promptDialTone = "tone_stream://%(8000,0,350,440)"

// inCallDigits is a number someone can key in after an in-call code.
var inCallDigits = regexp.MustCompile(`^\+?[0-9*]{1,32}$`)

// otherLeg is the leg a call is connected to, "" when it isn't.
func otherLeg(ev *eventsocket.Event) string {
	if v := ev.Get("Variable_bridge_uuid"); v != "" {
		return v
	}
	return ev.Get("Variable_signal_bond")
}

// handleInCallTransfer runs the codes pressed during a call: it asks for a
// number and sends the other person there, at once or after the extension has
// spoken to whoever answers. Dialled as a number, the codes can't do
// anything.
func handleInCallTransfer(ctx *ExecutionContext) {
	if !ctx.InCall {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	if ctx.Consulting {
		// Already asking someone: hanging up or # settles that first.
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	logger := log.WithFields(log.Fields{"ext": ctx.AuthExt, "leg": ctx.UUID, "peer": ctx.Peer, "code": ctx.FeatureCode.Code})
	var me models.Extension
	if err := ctx.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", ctx.TenantID, ctx.AuthExt, true).First(&me).Error; err != nil {
		logger.Warn("In-call transfer: no such extension")
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}

	// The keys now belong to the number, not to the codes.
	ctx.Conn.Execute("digit_action_set_realm", "none", true)
	defer ctx.Conn.Execute("digit_action_set_realm", models.InCallRealm, true)

	dest := ctx.ask(promptDialTone, 32)
	if ctx.Conn.HungUp() {
		return
	}
	if !inCallDigits.MatchString(dest) {
		logger.Info("In-call transfer: no number given")
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	logger = logger.WithField("to", dest)

	if ctx.Function == models.FnTransferBlind {
		perms := models.EffectivePermissionsOf(ctx.DB, &me)
		if err := esl.TransferOther(ctx.Service.Manager(), ctx.UUID, dest, ctx.Domain, perms, ctx.AuthExt); err != nil {
			logger.WithError(err).Warn("In-call transfer failed")
			ctx.Conn.Execute("playback", promptError, true)
			return
		}
		logger.Info("In-call transfer")
		return
	}

	// The code's dialplan extension places the second call from here (see
	// consultActions in handlers/freeswitch).
	logger.Info("In-call transfer: asking first")
	ctx.Conn.Execute("set", models.InCallTransferVar+"=attended:"+dest, true)
	ctx.Conn.Execute("set", models.InCallConsultVar+"="+consultDial(ctx, &me, dest), true)
}

// consultDial is the dial string for the second call of an attended
// transfer. It runs through the tenant's dialplan as the extension, so it
// can reach what the extension can dial, under the same rules.
func consultDial(ctx *ExecutionContext, me *models.Extension, dest string) string {
	name := me.EffectiveCallerIDName
	if name == "" {
		name = me.Extension
	}
	out := models.OutboundCallerIDOf(ctx.DB, me)
	sos := models.EmergencyCallerIDOf(ctx.DB, me)
	perms := models.EffectivePermissionsOf(ctx.DB, me)
	vars, carry := []string{"origination_caller_id_number=" + me.Extension, "origination_caller_id_name=" + dialValue(name)}, []string{}
	for _, v := range [][2]string{
		{"domain_name", ctx.Domain},
		{"toll_allow", perms.TollAllow}, {models.TagsVar, models.JoinTags(perms.Tags)},
		{models.LocationVar, models.LocationValue(perms.Location)}, {models.ByPersonVar, "true"},
		{"outbound_caller_id_name", out.Name}, {"outbound_caller_id_number", out.Number},
		{"emergency_caller_id_name", sos.Name}, {"emergency_caller_id_number", sos.Number},
	} {
		if val := dialValue(v[1]); val != "" {
			vars, carry = append(vars, v[0]+"="+val), append(carry, v[0])
		}
	}
	// The dialplan runs on the loopback's far side, which only gets the
	// variables named here.
	// Left to itself the loopback steps out once both sides have answered,
	// by bridging them directly, which cuts off the person waiting.
	vars = append(vars, "loopback_export="+strings.Join(carry, ","), "loopback_bowout=false", "loopback_bowout_on_execute=false")
	return fmt.Sprintf("{^^;%s}loopback/%s/%s/XML", strings.Join(vars, ";"), dest, ctx.Domain)
}

// dialValue is a value that can't end its place in a dial string.
func dialValue(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`;{}[]<>$'"\|`, r) {
			return -1
		}
		return r
	}, s))
}

// handleInCallRecord starts recording the call the code was pressed on, or
// stops the recording this extension started. The keys are the same for both.
func handleInCallRecord(ctx *ExecutionContext) {
	if !ctx.InCall {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	logger := log.WithFields(log.Fields{"ext": ctx.AuthExt, "leg": ctx.UUID, "code": ctx.FeatureCode.Code})
	m := ctx.Service.Manager()
	n, err := esl.StopRecording(ctx.DB, m, ctx.TenantID, ctx.UUID)
	if err != nil {
		logger.WithError(err).Warn("In-call recording didn't stop")
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	if n > 0 {
		esl.AnnounceRecordingTo(ctx.DB, m, ctx.TenantID, ctx.Peer, false)
		ctx.Conn.Execute("playback", promptRecordOff, true)
		return
	}
	switch _, err := esl.StartRecording(ctx.DB, m, ctx.TenantID, ctx.Domain, ctx.UUID); err {
	case nil:
		esl.AnnounceRecordingTo(ctx.DB, m, ctx.TenantID, ctx.Peer, true)
		ctx.Conn.Execute("playback", promptRecordOn, true)
	case esl.ErrAlreadyRecorded:
		// Automatic recording has it, and this code can't stop that.
		ctx.Conn.Execute("playback", promptRecordOn, true)
	default:
		logger.WithError(err).Warn("In-call recording didn't start")
		ctx.Conn.Execute("playback", promptError, true)
	}
}
