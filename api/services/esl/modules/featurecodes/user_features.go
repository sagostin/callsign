package featurecodes

import (
	"callsign/models"
	"callsign/services/esl"
	"fmt"

	log "github.com/sirupsen/logrus"
)

// handleVoicemail opens a mailbox in CallSign's voicemail module.
func handleVoicemail(ctx *ExecutionContext) {
	vm := ctx.Service.Manager().Voicemail()
	if vm == nil {
		log.Error("Voicemail module not registered")
		return
	}
	vc := esl.VoicemailCall{
		UUID: ctx.UUID, Domain: ctx.Domain,
		CallerID: ctx.CallerID, CallerName: ctx.CallerName,
	}

	if ctx.Function == models.FnVoicemailDeposit {
		switch ctx.Params["mailbox"] {
		case "fixed":
			vc.Mailbox = ctx.Params["fixed_mailbox"]
		default: // from_digits
			vc.Mailbox = ctx.FeatureCode.MailboxFromCapture(ctx.DestNumber)
		}
		if vc.Mailbox == "" {
			ctx.Conn.Execute("playback", "voicemail/vm-not_available.wav", true)
			return
		}
		vc.SkipGreeting = ctx.Params["greeting"] == "skip"
		vc.SkipInstructions = ctx.Params["instructions"] == "skip"
		vm.Deposit(ctx.Conn, vc)
		return
	}

	switch ctx.Params["mailbox"] {
	case "ask":
		vc.Mailbox = ""
	case "fixed":
		vc.Mailbox = ctx.Params["fixed_mailbox"]
	default: // own
		vc.Mailbox = ctx.CallerID
	}
	vc.SkipPINForOwn = ctx.Params["pin"] == "skip_own"
	vm.Check(ctx.Conn, vc)
}

// callerExtension loads the calling extension, or plays "not authorised".
func callerExtension(ctx *ExecutionContext) (*models.Extension, bool) {
	var ext models.Extension
	if err := ctx.DB.Where("extension = ? AND tenant_id = ?", ctx.CallerID, ctx.TenantID).
		First(&ext).Error; err != nil {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return nil, false
	}
	return &ext, true
}

// forwardColumns are the extension's enabled/destination columns for each
// call forward type.
var forwardColumns = map[string][2]string{
	"all":            {"forward_all_enabled", "forward_all_destination"},
	"busy":           {"forward_busy_enabled", "forward_busy_destination"},
	"no_answer":      {"forward_no_answer_enabled", "forward_no_answer_destination"},
	"not_registered": {"forward_user_not_registered_enabled", "forward_user_not_registered_destination"},
}

// handleCallForward turns one of the caller's forwards on or off.
func handleCallForward(ctx *ExecutionContext) {
	ext, ok := callerExtension(ctx)
	if !ok {
		return
	}
	kind := ctx.Params["type"]
	cols, ok := forwardColumns[kind]
	if !ok {
		kind, cols = "all", forwardColumns["all"]
	}
	var current bool
	var saved string
	switch kind {
	case "busy":
		current, saved = ext.ForwardBusyEnabled, ext.ForwardBusyDestination
	case "no_answer":
		current, saved = ext.ForwardNoAnswerEnabled, ext.ForwardNoAnswerDestination
	case "not_registered":
		current, saved = ext.ForwardUserNotRegisteredEnabled, ext.ForwardUserNotRegisteredDestination
	default:
		current, saved = ext.ForwardAllEnabled, ext.ForwardAllDestination
	}

	enable := setMode(ctx.Params["mode"], current)
	updates := map[string]interface{}{cols[0]: enable}
	if enable {
		var dest string
		switch ctx.Params["destination"] {
		case "fixed":
			dest = ctx.Params["fixed_destination"]
		case "from_digits":
			dest = ctx.capture()
		default: // ask; a toggle reuses the saved number
			if ctx.Params["mode"] == "toggle" && saved != "" {
				dest = saved
			} else {
				dest = ctx.ask(promptEnterNumber, 20)
			}
		}
		if dest == "" {
			ctx.Conn.Execute("playback", promptInvalid, true)
			return
		}
		updates[cols[1]] = dest
	}
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Updates(updates)
	ctx.Service.clearDirectoryCache(ctx.Domain)

	if kind == "all" {
		state := models.PresenceAvailable
		if enable {
			state = models.PresenceState("forwarded")
		}
		models.UpdatePresence(ctx.DB, ctx.TenantID, ctx.CallerID, state)
		if manager := ctx.Service.Manager(); manager != nil {
			manager.SendForwardPresence(ctx.CallerID, ctx.Domain, enable)
		}
	}
	log.WithFields(log.Fields{"ext": ctx.CallerID, "type": kind, "enabled": enable}).Info("Call forward set")
	if enable {
		ctx.Conn.Execute("playback", promptForwardOn, true)
	} else {
		ctx.Conn.Execute("playback", promptForwardOff, true)
	}
}

// handleDND turns the caller's do not disturb on or off.
func handleDND(ctx *ExecutionContext) {
	ext, ok := callerExtension(ctx)
	if !ok {
		return
	}
	enable := setMode(ctx.Params["mode"], ext.DoNotDisturb)
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Update("do_not_disturb", enable)

	if enable {
		models.UpdatePresence(ctx.DB, ctx.TenantID, ctx.CallerID, models.PresenceDND)
	} else {
		models.UpdatePresence(ctx.DB, ctx.TenantID, ctx.CallerID, models.PresenceAvailable)
	}
	ctx.Service.clearDirectoryCache(ctx.Domain)
	if manager := ctx.Service.Manager(); manager != nil {
		manager.SendDNDPresence(ctx.CallerID, ctx.Domain, enable)
	}
	if enable {
		ctx.Conn.Execute("playback", promptDNDOn, true)
	} else {
		ctx.Conn.Execute("playback", promptDNDOff, true)
	}
}

// handleCallFlowToggle moves call flows to their next mode. (It used to
// flip a "status" on a dialplan row that nothing reads, so it never
// switched anything.)
func handleCallFlowToggle(ctx *ExecutionContext) {
	q := ctx.DB.Where("tenant_id = ? AND enabled = ?", ctx.TenantID, true)
	var flows []models.CallFlow
	switch ctx.Params["call_flow"] {
	case "all":
		q.Find(&flows)
	default:
		number := ""
		switch ctx.Params["call_flow"] {
		case "fixed":
			number = ctx.Params["fixed_call_flow"]
		case "from_digits":
			number = ctx.capture()
		default: // ask, unless there's only one
			var all []models.CallFlow
			ctx.DB.Where("tenant_id = ? AND enabled = ?", ctx.TenantID, true).Find(&all)
			if len(all) == 1 {
				flows = all
				break
			}
			number = ctx.ask(promptEnterExt, 10)
		}
		if number != "" {
			q.Where("extension = ? OR feature_code = ?", number, number).Find(&flows)
		}
	}
	if len(flows) == 0 {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}

	state := 0
	for i := range flows {
		f := &flows[i]
		if n := len(f.Destinations); n > 0 {
			f.CurrentState = (f.CurrentState + 1) % n
		}
		state = f.CurrentState
		ctx.DB.Model(&models.CallFlow{}).Where("id = ?", f.ID).Update("current_state", f.CurrentState)
		log.WithFields(log.Fields{"flow": f.Name, "state": f.CurrentState}).Info("Call flow switched")
	}
	ctx.Service.clearDialplanCache(ctx.Domain)

	// The first mode is "day"; any other is announced as night mode.
	if state == 0 {
		ctx.Conn.Execute("playback", promptDayMode, true)
	} else {
		ctx.Conn.Execute("playback", promptNightMode, true)
	}
}

// handleRecord turns automatic recording of the caller's calls on or off.
// It changes the extension's setting; calls already up aren't affected.
func handleRecord(ctx *ExecutionContext) {
	ext, ok := callerExtension(ctx)
	if !ok {
		return
	}
	enable := setMode(ctx.Params["mode"], ext.RecordInbound || ext.RecordOutbound)
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Updates(map[string]interface{}{
		"record_inbound":  enable,
		"record_outbound": enable,
	})
	ctx.Service.clearDirectoryCache(ctx.Domain)
	if enable {
		ctx.Conn.Execute("playback", promptRecordOn, true)
	} else {
		ctx.Conn.Execute("playback", promptRecordOff, true)
	}
}

// handleQueueLogin handles agent login feature code (*90 by default)
func handleQueueLogin(ctx *ExecutionContext) {
	setQueueAgentStatus(ctx, models.AgentStatusAvailable, promptLoggedIn)
}

// handleQueueLogout handles agent logout feature code (*91 by default)
func handleQueueLogout(ctx *ExecutionContext) {
	setQueueAgentStatus(ctx, models.AgentStatusLoggedOut, promptLoggedOut)
}

// setQueueAgentStatus sets the calling extension's agent status. The agent
// is ext@domain; it has one row per queue it serves, and all of them change
// together because mod_callcenter has a single status per agent.
func setQueueAgentStatus(ctx *ExecutionContext, status models.AgentStatus, prompt string) {
	agentName := fmt.Sprintf("%s@%s", ctx.CallerID, ctx.Domain)
	res := ctx.DB.Model(&models.QueueAgent{}).
		Where("tenant_id = ? AND agent_name = ?", ctx.TenantID, agentName).
		Update("status", status)
	if res.Error != nil || res.RowsAffected == 0 {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	if manager := ctx.Service.Manager(); manager != nil && manager.Client != nil {
		manager.Client.API(fmt.Sprintf("callcenter_config agent set status %s '%s'", agentName, status))
	}
	ctx.Conn.Execute("playback", prompt, true)
}

// handleSpeedDial dials a fixed number, or the slot of the tenant's speed
// dial list whose prefix is this code (*0 + 1 → slot 1 of the "*0" list).
func handleSpeedDial(ctx *ExecutionContext) {
	dest := ""
	if ctx.Params["target"] == "fixed" {
		dest = ctx.Params["fixed_target"]
	} else if slot := atoiOr(ctx.capture(), -1); slot >= 0 {
		var groups []models.SpeedDialGroup
		ctx.DB.Where("tenant_id = ? AND prefix = ? AND enabled = ?", ctx.TenantID, ctx.FeatureCode.Code, true).
			Find(&groups)
		for _, g := range groups {
			for _, e := range g.Entries {
				if e.Slot == slot && dest == "" {
					dest = e.Destination
				}
			}
		}
	}
	if dest == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.Conn.Execute("playback", promptConfirm, true)
	ctx.Conn.Execute("transfer", fmt.Sprintf("%s XML %s", dest, ctx.Domain), true)
}

// handleConference sends the caller to a conference room's extension,
// where the conference module handles PINs and moderators.
func handleConference(ctx *ExecutionContext) {
	room := ""
	switch ctx.Params["room"] {
	case "from_digits", "ask", "fixed":
		room = ctx.target("room", promptEnterExt, 10)
	default: // own
		room = ctx.CallerID
	}
	if room == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.Conn.Execute("transfer", fmt.Sprintf("%s XML %s", room, ctx.Domain), true)
}
