package callcontrol

// The call handling engine as it was before models/call_list.go (up to
// December 2026), kept word for word but for the old… names.
// TestCallHandlingMatchesOld runs it beside the list, to show that settings
// made then still do the same.

import (
	"fmt"
	"strings"

	"callsign/models"
)

type oldExtRules struct {
	ext   *models.Extension
	rules models.ExtensionRules
	call  models.RuleCall
}

func (s *Service) oldLoadRules(ctx *callContext, ext *models.Extension) *oldExtRules {
	return &oldExtRules{
		ext:   ext,
		rules: models.LoadExtensionRules(ctx.db, ext),
		call: models.RuleCall{CallerNumber: ctx.callerID, CallerName: ctx.callerName,
			At: models.SwitchNow().In(models.TenantLocation(ctx.db, ext.TenantID))},
	}
}

// oldApplyRule runs the first of rules that applies at event. done means the
// rule dealt with the call; dial, for a ring_devices rule, is what to ring
// instead of every device. A rule that can't act (forwarding not allowed,
// voicemail off) leaves the call to whatever comes next.
func (s *Service) oldApplyRule(ctx *callContext, er *oldExtRules, rules []models.CallHandlingRule, event models.RuleEvent, whose string) (done bool, dial string) {
	r := oldFirstMatch(rules, event, er.call, models.DBHolidays(ctx.db))
	if r == nil {
		return false, ""
	}
	ctx.logger.Infof("Call rule %q (%s) matched at %s", r.Name, whose, event)
	ctx.step(models.StepRule, "Rule \""+r.Name+"\"", whose+": "+models.RuleSummary(r))
	ext := er.ext
	switch r.ActionType {
	case models.RuleActionForward:
		if r.ActionTarget == "" {
			return false, ""
		}
		return s.oldForwardOrVoicemail(ctx, ext, r.ActionTarget, r.ActionParams.RingTimeout), ""

	case models.RuleActionVoicemail:
		box := r.ActionTarget
		if box == "" {
			box = ext.Extension
		}
		if !vmModuleOn(ctx, ext.TenantID) || (box == ext.Extension && !ext.VoicemailEnabled) {
			ctx.step(models.StepBlocked, "Voicemail is off", "")
			return false, ""
		}
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, box)
		return true, ""

	case models.RuleActionReject:
		code := map[string]string{"busy": "486 Busy Here", "declined": "603 Decline"}[r.ActionParams.RejectReason]
		if code == "" {
			code = "480 Temporarily Unavailable"
		}
		ctx.conn.Execute("respond", code, false)
		return true, ""

	case models.RuleActionFindMe:
		return s.oldFindMe(ctx, er, r), ""

	case models.RuleActionRingDevices:
		d := s.oldDeviceDial(ctx, ext, r)
		if d == "" {
			ctx.step(models.StepBlocked, "None of the chosen devices", "ringing every device")
		}
		return false, d
	}
	return false, ""
}

// oldForwardOrVoicemail sends the call to dest for ext, and to ext's voicemail
// if nobody takes it there. It returns false, like forwardTo, if the call
// couldn't be sent to dest at all.
func (s *Service) oldForwardOrVoicemail(ctx *callContext, ext *models.Extension, dest string, timeout int) bool {
	// Without this FreeSWITCH hangs up on the caller when the forward fails.
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	if !s.forwardTo(ctx, ext, dest, timeout, 1) {
		return false
	}
	switch s.getBridgeResult(ctx) {
	case "SUCCESS", "PICKED_OFF":
		return true
	}
	if !ctx.conn.HungUp() && ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, ext.Extension)
	}
	return true
}

// oldForwardByDefault sends the call where the tenant's default says, for an
// extension with no forward of its own. It returns false if the call
// hasn't been sent on.
func (s *Service) oldForwardByDefault(ctx *callContext, ext *models.Extension, event models.RuleEvent, why string) bool {
	to := models.DefaultForward(ctx.db, ext, event)
	if to == "" || to == ctx.userName { // or back to whoever is calling
		return false
	}
	if ctx.defaultForward {
		ctx.step(models.StepBlocked, "Not forwarded to "+ctx.who(to), "the tenant's default has sent this call on already")
		return false
	}
	ctx.defaultForward = true
	ctx.logger.Infof("Tenant default: forward %s to %s", why, to)
	ctx.step(models.StepForward, "Forwarded to "+ctx.who(to), why+", the tenant's default")
	return s.oldForwardOrVoicemail(ctx, ext, to, 0)
}

// oldFindMe rings a rule's numbers, together or one after another, then
// sends an unanswered call to voicemail.
func (s *Service) oldFindMe(ctx *callContext, er *oldExtRules, r *models.CallHandlingRule) bool {
	delay := r.ActionParams.FindMeDelay
	if delay <= 0 {
		delay = 15
	}
	sequential := r.ActionParams.FindMeMode == "sequential"
	var legs []string
	for _, n := range r.ActionParams.FindMeNumbers {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		var leg string
		switch {
		case models.ExtensionDisplayName(ctx.db, ctx.tenantID, n) != "":
			leg = fmt.Sprintf("user/%s@%s", n, ctx.domain)
		case outsideNumber.MatchString(n):
			if _, ok := s.outsideAllowed(ctx, er.ext, n); !ok {
				continue
			}
			// Press 1 to take it, so an outside voicemail can't answer.
			leg = fmt.Sprintf("[group_confirm_key=1,group_confirm_file=ivr/ivr-to_accept_press_one.wav,confirm_timeout=5]loopback/%s/%s", n, ctx.domain)
		default:
			leg = fmt.Sprintf("loopback/%s/%s", n, ctx.domain)
		}
		if sequential {
			leg = fmt.Sprintf("[leg_timeout=%d]", delay) + leg
		}
		legs = append(legs, leg)
	}
	if len(legs) == 0 {
		return false
	}
	sep := ","
	if sequential {
		sep = "|"
	} else {
		ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", models.RingTimeout(ctx.db, er.ext)), true)
	}
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	s.recordIfNeeded(ctx, er.ext, er.ext.Extension)
	if res := s.bridge(ctx, strings.Join(legs, sep)); res != "SUCCESS" && res != "PICKED_OFF" && !ctx.conn.HungUp() {
		if er.ext.VoicemailEnabled && vmModuleOn(ctx, er.ext.TenantID) {
			ctx.conn.Execute("answer", "", true)
			s.toVoicemail(ctx, er.ext.Extension)
		}
	}
	return true
}

// oldDeviceDial rings only the kinds of device a ring_devices rule picks.
// The extension's own SIP login counts as a desk phone.
func (s *Service) oldDeviceDial(ctx *callContext, ext *models.Extension, r *models.CallHandlingRule) string {
	want := r.ActionParams.RingDevices
	var users []string
	if want.DeskPhone {
		users = append(users, ext.Extension)
	}
	eps, _ := models.ExtensionEndpoints(ctx.db, ext)
	for _, e := range eps {
		if e.RegistrationUser == "" {
			continue
		}
		switch {
		case e.Kind == models.EndpointKindDesk && want.DeskPhone,
			e.Kind == models.EndpointKindSoftphone && want.Softphone,
			e.Kind == models.EndpointKindMobile && want.Mobile:
			users = append(users, e.RegistrationUser)
		}
	}
	if len(users) == 0 {
		return ""
	}
	return models.UsersDialString(ext.Extension, ctx.domain, users, models.InCallVars(ctx.db, ext, ctx.domain))
}

// oldHandleExtensionCall routes a call to an internal extension with DND,
// forwarding, and voicemail fallback.
func (s *Service) oldHandleExtensionCall(ctx *callContext) {
	var ext models.Extension
	err := ctx.db.
		Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
		Where("tenants.domain = ? AND extensions.extension = ? AND extensions.enabled = ?",
			ctx.domain, ctx.dest, true).
		First(&ext).Error

	if err != nil {
		// Not an internal extension — try outbound routing
		s.handleOutboundCall(ctx)
		return
	}

	ctx.step(models.StepExtension, "Extension "+ctx.who(ext.Extension), "")

	// Call return (*69) dials whoever called last, even if DND sent them
	// elsewhere.
	if err := models.RecordLastCaller(ctx.db, ext.TenantID, ext.Extension, ctx.callerID, ctx.callerName, ctx.callerHidden); err != nil {
		ctx.logger.Warnf("Last caller not recorded: %v", err)
	}

	// Call rules: the extension's own, then its settings, then its
	// profile's, then the default (see models/call_rules.go).
	er := s.oldLoadRules(ctx, &ext)
	own, prof := er.rules.Own, er.rules.Profile
	const ownRule, profileRule = "this extension's rule", "its profile's rule"

	// --- DND ---
	if ext.DoNotDisturb {
		ctx.logger.Info("DND active")
		ctx.step(models.StepDND, "Do not disturb is on", "")
		if done, _ := s.oldApplyRule(ctx, er, own, models.RuleUnavailable, ownRule); done {
			return
		}
		if done, _ := s.oldApplyRule(ctx, er, prof, models.RuleUnavailable, profileRule); done {
			return
		}
		if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
			ctx.conn.Execute("answer", "", true)
			s.toVoicemail(ctx, ctx.dest)
		} else {
			ctx.step(models.StepBlocked, "Caller hears busy", "do not disturb")
			ctx.conn.Execute("respond", "486 Busy Here", false)
		}
		return
	}

	// Record a call to this extension wherever it rings (forwarded,
	// follow-me or the extension itself). Forwarding targets may start a
	// recording of their own in forwardTo.
	s.recordIfNeeded(ctx, &ext, ctx.dest)

	// --- Any call: own rules, forward all, follow me, profile rules ---
	dialString := fmt.Sprintf("user/%s@%s", ctx.dest, ctx.domain)
	ringTime := models.RingTimeout(ctx.db, &ext)
	done, devices := s.oldApplyRule(ctx, er, own, models.RuleAnyCall, ownRule)
	if done {
		return
	}
	if devices == "" {
		if ext.ForwardAllEnabled && ext.ForwardAllDestination != "" {
			ctx.logger.Infof("Forward all to %s", ext.ForwardAllDestination)
			ctx.step(models.StepForward, "Forwarded to "+ctx.who(ext.ForwardAllDestination), "forward all calls")
			if s.oldForwardOrVoicemail(ctx, &ext, ext.ForwardAllDestination, 0) {
				return
			}
		}
		followMe := ""
		if ext.FollowMeEnabled {
			followMe, ringTime = s.oldFollowMeDial(ctx, &ext)
		}
		if followMe != "" {
			dialString = followMe
		} else {
			ringTime = models.RingTimeout(ctx.db, &ext)
			if done, devices = s.oldApplyRule(ctx, er, prof, models.RuleAnyCall, profileRule); done {
				return
			}
		}
	}
	if devices != "" {
		dialString = devices
	}

	// --- Ring the extension ---
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", ringTime), true)
	ctx.conn.Execute("set", "hangup_after_bridge=true", true)
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	// It was the US ring everywhere; now it's the tenant's country's, here the UK.
	ctx.conn.Execute("set", "ringback=${uk-ring}", true)

	// Set diversion header for call routing visibility
	ctx.conn.Execute("set", fmt.Sprintf("sip_h_Diversion=<sip:%s@%s>", ctx.dest, ctx.domain), true)

	s.bridge(ctx, dialString)
	if ctx.conn.HungUp() {
		return
	}

	// --- What happened: own rules, the extension's forward, profile
	// rules, the no-answer action, the tenant's default forward, voicemail ---
	var event models.RuleEvent
	var why string
	switch s.getBridgeResult(ctx) {
	case "USER_BUSY":
		event, why = models.RuleOnPhone, "when busy"
	case "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE":
		event, why = models.RuleNoAnswer, "on no answer"
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		event, why = models.RuleUnavailable, "when the phone is offline"
	default:
		return // answered, picked up, or refused by the callee
	}
	if done, _ := s.oldApplyRule(ctx, er, own, event, ownRule); done {
		return
	}
	if fwdTo, _ := ext.OwnForward(event); fwdTo != "" {
		ctx.logger.Infof("Forward %s to %s", why, fwdTo)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(fwdTo), why)
		if s.oldForwardOrVoicemail(ctx, &ext, fwdTo, 0) {
			return
		}
	}
	if done, _ := s.oldApplyRule(ctx, er, prof, event, profileRule); done {
		return
	}
	// The extension's no-answer action: voicemail unless it says otherwise.
	if event == models.RuleNoAnswer {
		switch ext.NoAnswerAction {
		case "hangup":
			ctx.step(models.StepBlocked, "Call ended", "the extension's no-answer action")
			ctx.conn.Execute("hangup", "NO_ANSWER", false)
			return
		case "forward", "queue":
			if ext.NoAnswerForwardTo != "" {
				ctx.step(models.StepForward, "Sent to "+ctx.who(ext.NoAnswerForwardTo), "the extension's no-answer action")
				if s.oldForwardOrVoicemail(ctx, &ext, ext.NoAnswerForwardTo, 0) {
					return
				}
			}
		}
	}
	if s.oldForwardByDefault(ctx, &ext, event, why) {
		return
	}
	if ext.VoicemailEnabled && vmModuleOn(ctx, ext.TenantID) {
		ctx.conn.Execute("answer", "", true)
		s.toVoicemail(ctx, ctx.dest)
	}
}

// oldFollowMeDial builds one dial string for follow me: the extension's own
// phones ring at once for its ring time, and each follow me number joins
// after its delay for its own ring time. Numbers outside the PBX go out
// through the outbound routes, only if the extension may call them, and ask
// for a key press first unless that is turned off. It returns the dial
// string and how long the whole attempt lasts, or "" if nothing can ring.
func (s *Service) oldFollowMeDial(ctx *callContext, ext *models.Extension) (string, int) {
	own := models.RingTimeout(ctx.db, ext)
	legs := []string{fmt.Sprintf("[leg_timeout=%d]user/%s@%s", own, ext.Extension, ctx.domain)}
	total := own
	var rung []string
	for _, t := range ext.FollowMeList() {
		n := t.Number
		if n == ext.Extension {
			continue
		}
		timeout := t.Timeout
		if timeout <= 0 {
			timeout = 30
		}
		vars := []string{fmt.Sprintf("leg_timeout=%d", timeout)}
		if t.Delay > 0 {
			vars = append(vars, fmt.Sprintf("leg_delay_start=%d", t.Delay))
		}
		var leg string
		outside := false
		switch {
		case models.ExtensionDisplayName(ctx.db, ctx.tenantID, n) != "":
			leg = fmt.Sprintf("user/%s@%s", n, ctx.domain)
		case outsideNumber.MatchString(n):
			p, ok := s.outsideAllowed(ctx, ext, n)
			if !ok {
				continue
			}
			pick, res := s.pickRoute(ctx, n, ext.Extension, p.TollAllow, p.Tags, ctx.who(ext.Extension)+"'s call permissions")
			if res != outsideRouted {
				continue
			}
			leg, outside = pick.dial, true
		default:
			leg = fmt.Sprintf("loopback/%s/%s", n, ctx.domain)
		}
		if t.Confirms(outside) {
			vars = append(vars, "group_confirm_key=1", "group_confirm_file=ivr/ivr-to_accept_press_one.wav")
		}
		legs = append(legs, models.WithLegVars(strings.Join(vars, ","), leg))
		rung = append(rung, followMeLabel(ctx, t))
		if t.Delay+timeout > total {
			total = t.Delay + timeout
		}
	}
	if len(rung) == 0 {
		return "", 0
	}
	ctx.step(models.StepForward, "Follow me is on", "also rings "+strings.Join(rung, ", "))
	return strings.Join(legs, ","), total
}

// oldFirstMatch returns the first rule that applies at event, or nil.
// holidays looks up whether a date is in a holiday list.
func oldFirstMatch(rules []models.CallHandlingRule, event models.RuleEvent, call models.RuleCall, holidays models.HolidayLookup) *models.CallHandlingRule {
	for i := range rules {
		if oldApplies(&rules[i], event, call, holidays) {
			return &rules[i]
		}
	}
	return nil
}

// oldApplies reports whether the rule handles event for call.
func oldApplies(r *models.CallHandlingRule, event models.RuleEvent, call models.RuleCall, holidays models.HolidayLookup) bool {
	if !r.Enabled || !r.Events.Has(event) {
		return false
	}
	// Ringing only some devices is a way of ringing; it means nothing once
	// the extension has already rung.
	if r.ActionType == models.RuleActionRingDevices && event != models.RuleAnyCall {
		return false
	}
	for _, c := range r.Conditions {
		if !c.Matches(call, r.TenantID, holidays) {
			return false
		}
	}
	return true
}
