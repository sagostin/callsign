package featurecodes

import (
	"callsign/models"
	"callsign/services/esl"
	"errors"
	"fmt"
	"regexp"
	"strings"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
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
		AuthExtension: ctx.AuthExt,
	}

	if ctx.Function == models.FnVoicemailDeposit {
		switch ctx.Params["mailbox"] {
		case "fixed":
			vc.Mailbox = ctx.Params["fixed_mailbox"]
		default: // from_digits
			vc.Mailbox = ctx.FeatureCode.MailboxFromCapture(ctx.DestNumber)
		}
		if vc.Mailbox == "" {
			ctx.Conn.Execute("playback", "voicemail/vm-that_was_an_invalid_ext.wav", true)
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
	default: // own: the mailbox of the extension the phone signed in as.
		// A call that isn't from one of the tenant's phones (no signed-in
		// extension) is asked for a mailbox and its PIN instead.
		vc.Mailbox = ctx.AuthExt
	}
	vc.SkipPINForOwn = ctx.Params["pin"] == "skip_own"
	vm.Check(ctx.Conn, vc)
}

// callerExtension loads the extension the caller's phone or app signed in
// as, or plays "not authorised".
func callerExtension(ctx *ExecutionContext) (*models.Extension, bool) {
	ext, err := lookupCallerExtension(ctx.DB, ctx.TenantID, ctx.AuthExt)
	if err != nil {
		log.WithFields(log.Fields{"caller": ctx.CallerID, "code": ctx.FeatureCode.Code}).
			Warn("Feature code refused: call isn't from a signed-in phone or app of this tenant")
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return nil, false
	}
	return ext, true
}

// errNotSignedIn means the call didn't come from one of the tenant's phones
// or apps, so it may not change any extension's settings.
var errNotSignedIn = errors.New("caller isn't signed in as an extension")

// lookupCallerExtension finds the extension a feature code may change:
// the one the caller's endpoint signed in as (ExecutionContext.AuthExt).
// Caller ID number is never used: a phone can send any number, and would
// then change someone else's forwarding, DND or recording.
func lookupCallerExtension(db *gorm.DB, tenantID uint, authExt string) (*models.Extension, error) {
	if authExt == "" {
		return nil, errNotSignedIn
	}
	var ext models.Extension
	if err := db.Where("extension = ? AND tenant_id = ?", authExt, tenantID).First(&ext).Error; err != nil {
		return nil, err
	}
	return &ext, nil
}

// forwardColumns are the extension's enabled/destination columns for each
// call forward type.
var forwardColumns = map[string][2]string{
	"all":            {"forward_all_enabled", "forward_all_destination"},
	"busy":           {"forward_busy_enabled", "forward_busy_destination"},
	"no_answer":      {"forward_no_answer_enabled", "forward_no_answer_destination"},
	"not_registered": {"forward_user_not_registered_enabled", "forward_user_not_registered_destination"},
}

// forwardPoints are the points of a call each forward acts at.
var forwardPoints = map[string]models.RuleEvent{
	"all": models.RuleAnyCall, "busy": models.RuleOnPhone, "no_answer": models.RuleNoAnswer, "not_registered": models.RuleOffline,
}

// callChangeRefused plays "not authorised" when the extension's profile
// doesn't leave this part of its call handling to the user.
func callChangeRefused(ctx *ExecutionContext, ext *models.Extension, at models.RuleEvent) bool {
	why := models.CallLocksOf(ctx.DB, ext).Refuses(at)
	if why == "" {
		return false
	}
	models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Call handling not changed", why)
	ctx.Conn.Execute("playback", promptNotAuthorized, true)
	return true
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
	if callChangeRefused(ctx, ext, forwardPoints[kind]) {
		return
	}
	var current bool
	var saved string
	switch kind {
	case "busy":
		current, saved = models.EffectiveForward(ctx.DB, ext, models.RuleOnPhone) != "", ext.ForwardBusyDestination
	case "no_answer":
		current, saved = models.EffectiveForward(ctx.DB, ext, models.RuleNoAnswer) != "", ext.ForwardNoAnswerDestination
	case "not_registered":
		current, saved = models.EffectiveForward(ctx.DB, ext, models.RuleUnavailable) != "", ext.ForwardUserNotRegisteredDestination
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
	ctx.Service.clearDirectoryCache(ctx.Domain, ext.Extension)

	if kind == "all" {
		state := models.PresenceAvailable
		if enable {
			state = models.PresenceState("forwarded")
		}
		models.UpdatePresence(ctx.DB, ctx.TenantID, ext.Extension, state)
		if manager := ctx.Service.Manager(); manager != nil {
			manager.SendForwardPresence(ext.Extension, ctx.Domain, enable)
		}
	}
	log.WithFields(log.Fields{"ext": ext.Extension, "type": kind, "enabled": enable}).Info("Call forward set")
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
	was := ext.DoNotDisturb
	ext.DoNotDisturb = enable
	ext.DNDSetElsewhere(was)
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).
		Updates(map[string]interface{}{"do_not_disturb": enable, "user_status": ext.UserStatus})

	if enable {
		models.UpdatePresence(ctx.DB, ctx.TenantID, ext.Extension, models.PresenceDND)
	} else {
		models.UpdatePresence(ctx.DB, ctx.TenantID, ext.Extension, models.PresenceAvailable)
	}
	ctx.Service.clearDirectoryCache(ctx.Domain, ext.Extension)
	if manager := ctx.Service.Manager(); manager != nil {
		manager.SendDNDPresence(ext.Extension, ctx.Domain, enable)
	}
	if enable {
		ctx.Conn.Execute("playback", promptDNDOn, true)
	} else {
		ctx.Conn.Execute("playback", promptDNDOff, true)
	}
}

// handleFollowMe turns the caller's follow me on or off. It won't turn on
// with no numbers to ring.
func handleFollowMe(ctx *ExecutionContext) {
	ext, ok := callerExtension(ctx)
	if !ok {
		return
	}
	if callChangeRefused(ctx, ext, models.RuleAnyCall) {
		return
	}
	enable := setMode(ctx.Params["mode"], ext.FollowMeEnabled)
	if enable && len(ext.FollowMeList()) == 0 {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Follow me has no numbers", "set them on the extension first")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Update("follow_me_enabled", enable)
	if enable {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepForward, "Follow me turned on", "")
		ctx.Conn.Execute("playback", promptForwardOn, true)
	} else {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepForward, "Follow me turned off", "")
		ctx.Conn.Execute("playback", promptForwardOff, true)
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
		ctx.Service.Manager().CallFlowLamps(f, ctx.Domain)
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
	now := models.EffectivePermissionsOf(ctx.DB, ext)
	enable := setMode(ctx.Params["mode"], now.RecordInbound || now.RecordOutbound)
	if now.RecordingFixed && (enable != now.RecordInbound || enable != now.RecordOutbound) {
		// The plan, the system or its profile decides.
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	ctx.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Updates(map[string]interface{}{
		"record_inbound":  enable,
		"record_outbound": enable,
	})
	ctx.Service.clearDirectoryCache(ctx.Domain, ext.Extension)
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

// handleQueueToggle logs the caller in to their queues, or out if they're
// in (Available or On Break). Its mode can also force in or out.
func handleQueueToggle(ctx *ExecutionContext) {
	if ctx.AuthExt == "" {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	var agent models.QueueAgent
	if ctx.DB.Where("tenant_id = ? AND agent_name = ?", ctx.TenantID, ctx.AuthExt+"@"+ctx.Domain).
		Order("updated_at DESC").First(&agent).Error != nil {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Not an agent of any queue", "")
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	in := agent.Status != models.AgentStatusLoggedOut && agent.Status != ""
	if setMode(ctx.Params["mode"], in) {
		if setQueueAgentStatus(ctx, models.AgentStatusAvailable, promptLoggedIn) {
			models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepQueue, "Logged in to queues", "")
		}
	} else {
		if setQueueAgentStatus(ctx, models.AgentStatusLoggedOut, promptLoggedOut) {
			models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepQueue, "Logged out of queues", "")
		}
	}
}

// setQueueAgentStatus sets the calling extension's agent status in all
// their queues. The caller only hears prompt if it took effect.
func setQueueAgentStatus(ctx *ExecutionContext, status models.AgentStatus, prompt string) bool {
	// Only the agent's own phone or app may log them in or out.
	if ctx.AuthExt == "" {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return false
	}
	agentName := fmt.Sprintf("%s@%s", ctx.AuthExt, ctx.Domain)
	err := esl.SetAgentStatus(ctx.DB, ctx.Service.Manager(), ctx.TenantID, ctx.Domain, agentName, status)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return false
	}
	if err != nil {
		log.Errorf("FeatureCodes: %s couldn't be set to %q: %v", agentName, status, err)
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Couldn't change the queue login", "")
		ctx.Conn.Execute("playback", promptError, true)
		return false
	}
	ctx.Conn.Execute("playback", prompt, true)
	return true
}

// handleSpeedDial dials a fixed number, or the tenant's speed dial entry
// that was dialled (*0 + 1 → slot 1 of the "*0" list).
func handleSpeedDial(ctx *ExecutionContext) {
	dest := ""
	if ctx.Params["target"] == "fixed" {
		dest = ctx.Params["fixed_target"]
	} else {
		entry := ctx.SpeedDial
		if entry == nil { // a code that takes the slot its own way (*0 + 05)
			if slot := atoiOr(ctx.capture(), -1); slot >= 0 {
				entry = models.SpeedDialSlot(ctx.DB, ctx.TenantID, ctx.FeatureCode.Code, slot)
			}
		}
		if entry != nil {
			dest = entry.Destination
			models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepFeatureCode, "Speed dial", strings.TrimSpace(entry.Label+" "+dest))
		}
	}
	if dest == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.Conn.Execute("playback", promptConfirm, true)
	ctx.transferTo(dest)
}

// handleConference sends the caller to a conference room's extension,
// where the conference module handles PINs and moderators.
func handleConference(ctx *ExecutionContext) {
	room := ""
	switch ctx.Params["room"] {
	case "from_digits", "ask", "fixed":
		room = ctx.target("room", promptEnterExt, 10)
	default: // own: the room numbered like the caller's extension
		room = ctx.AuthExt
	}
	if room == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.transferTo(room)
}

// handleCallerIDBlock calls a number without showing the caller's number:
// *67 then the number, or the code alone and the number when asked. The
// number goes through the dialplan as if dialled, so translation, call
// permissions and routes all apply.
func handleCallerIDBlock(ctx *ExecutionContext) {
	number, ok := numberToCall(ctx)
	if !ok {
		return
	}
	// Carriers get the number in P-Asserted-Identity with "Privacy: id"
	// (RFC 3325), as billing and E911 need; the display name becomes
	// Anonymous (the dialplan's caller ID step, after the transfer).
	ctx.Conn.Execute("privacy", "full", true)
	ctx.Conn.Execute("set", "callsign_cid_hidden=true", true)
	ctx.Conn.Execute("set", models.HiddenFromVar+"="+models.HiddenFrom, true)
	// Exported: the outgoing leg builds the headers, and the route's
	// bridge runs after the transfer.
	ctx.Conn.Execute("export", "sip_cid_type=pid", true)
	ctx.transferTo(number)
}

// numberToCall is the number a caller ID code calls: dialled after the
// code, or asked for. ok is false once the call has been dealt with: no
// usable number, or an emergency number, which is called as if dialled
// without the code, so it always shows who is calling.
func numberToCall(ctx *ExecutionContext) (string, bool) {
	number := ""
	if ctx.Params["number"] != "ask" {
		number = ctx.capture()
	}
	if number == "" {
		number = ctx.ask(promptEnterNumber, 20)
	}
	if !dialableNumber.MatchString(number) {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return "", false
	}
	if models.ReachesEmergency(ctx.DB, ctx.TenantID, number) {
		ctx.transferTo(number)
		return "", false
	}
	return number, true
}

// handleCallerIDShow calls a number showing one of the tenant's numbers
// instead of the caller's usual one. As with *67, the number goes through
// the dialplan as if dialled.
func handleCallerIDShow(ctx *ExecutionContext) {
	// The number may have been released since the code was saved. The
	// caller chose not to show their usual one, so the call isn't made.
	show := ctx.Params["show"]
	if !models.TenantHasNumber(ctx.DB, ctx.TenantID, show) || !models.ValidCallerIDNumber(show) {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Can't show "+show, "it isn't one of this tenant's numbers any more")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	number, ok := numberToCall(ctx)
	if !ok {
		return
	}
	// The dialplan's caller ID step and call control present these on
	// calls to the outside; an extension still sees who is calling.
	ctx.Conn.Execute("set", "outbound_caller_id_number="+show, true)
	ctx.Conn.Execute("set", models.CIDChosenVar+"=true", true) // over a routing rule's
	if name := dialValue(ctx.Params["show_name"]); name != "" {
		ctx.Conn.Execute("set", "outbound_caller_id_name="+name, true)
	}
	models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepRoute, "Shows "+show+" if the call goes outside", "")
	ctx.transferTo(number)
}

// handleCallReturn calls whoever last called the caller's extension
// (models.LastCaller, recorded by call control). Callers who withheld
// their number can't be called back, and a caller ID that isn't a phone
// number (a spoofed "*72…", say) is never dialled: it would run as a
// feature code on this extension.
func handleCallReturn(ctx *ExecutionContext) {
	if ctx.AuthExt == "" {
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	lc, ok := models.LastCallerOf(ctx.DB, ctx.TenantID, ctx.AuthExt)
	if !ok || lc.Hidden || !dialableNumber.MatchString(lc.Number) {
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	ctx.transferTo(lc.Number)
}

// dialableNumber is a phone number or extension: digits, optionally
// after +.
var dialableNumber = regexp.MustCompile(`^\+?\d{2,15}$`)
