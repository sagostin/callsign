package callcontrol

import (
	"fmt"
	"regexp"
	"strings"

	"callsign/models"
)

// outsideNumber: a forward target that leaves the PBX, the same test call
// records use for "outbound".
var outsideNumber = regexp.MustCompile(`^\+?\d{7,}$`)

// extRules is what the rules need about the extension being called.
type extRules struct {
	ext   *models.Extension
	perms models.EffectivePermissions
	rules models.ExtensionRules
	call  models.RuleCall
}

func (s *Service) loadRules(ctx *callContext, ext *models.Extension) *extRules {
	return &extRules{
		ext:   ext,
		perms: models.EffectivePermissionsOf(ctx.db, ext),
		rules: models.LoadExtensionRules(ctx.db, ext),
		call: models.RuleCall{CallerNumber: ctx.callerID, CallerName: ctx.callerName,
			At: models.SwitchNow().In(models.TenantLocation(ctx.db, ext.TenantID))},
	}
}

// applyRule runs the first of rules that applies at event. done means the
// rule dealt with the call; dial, for a ring_devices rule, is what to ring
// instead of every device. A rule that can't act (forwarding not allowed,
// voicemail off) leaves the call to whatever comes next.
func (s *Service) applyRule(ctx *callContext, er *extRules, rules []models.CallHandlingRule, event models.RuleEvent, whose string) (done bool, dial string) {
	r := models.FirstMatch(rules, event, er.call, models.DBHolidays(ctx.db))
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
		return s.forwardOrVoicemail(ctx, ext, r.ActionTarget, r.ActionParams.RingTimeout), ""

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
		return s.findMe(ctx, er, r), ""

	case models.RuleActionRingDevices:
		d := s.deviceDial(ctx, ext, r)
		if d == "" {
			ctx.step(models.StepBlocked, "None of the chosen devices", "ringing every device")
		}
		return false, d
	}
	return false, ""
}

// outsideAllowed reports whether owner may send a call to number outside
// the PBX: its profile must allow forwarding outside, and its call classes
// must allow the number.
func (s *Service) outsideAllowed(ctx *callContext, owner *models.Extension, number string) (models.EffectivePermissions, bool) {
	p := models.EffectivePermissionsOf(ctx.db, owner)
	if !p.ForwardOutside {
		ctx.step(models.StepBlocked, "Can't forward outside the PBX", ctx.who(owner.Extension)+"'s profile doesn't allow it")
		return p, false
	}
	if models.NumberBarred(p.TollAllow, number, models.TenantCountry(ctx.db, ctx.tenantID)) {
		ctx.step(models.StepBlocked, "Not allowed to forward to "+number, ctx.who(owner.Extension)+"'s call permissions")
		return p, false
	}
	return p, true
}

// forwardTo sends the call on to dest for owner (whose forward or rule it
// is): an extension (following its forward-all, up to 3 hops), a number
// outside the PBX (if owner may), or any other internal number through
// the dialplan. It returns false if it couldn't send the call anywhere,
// so the caller can try what comes next.
func (s *Service) forwardTo(ctx *callContext, owner *models.Extension, dest string, timeout, depth int) bool {
	if depth > 3 {
		ctx.logger.Warn("Forward chain too deep, stopping")
		ctx.step(models.StepBlocked, "Too many forwards", "stopped after 3")
		return false
	}
	if timeout <= 0 {
		timeout = 30
	}
	var fwdExt models.Extension
	if ctx.db.Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
		Where("tenants.domain = ? AND extensions.extension = ? AND extensions.enabled = ?", ctx.domain, dest, true).
		First(&fwdExt).Error == nil {
		if fwdExt.ForwardAllEnabled && fwdExt.ForwardAllDestination != "" && fwdExt.ID != owner.ID {
			ctx.logger.Infof("Following forward chain: %s -> %s", dest, fwdExt.ForwardAllDestination)
			ctx.step(models.StepForward, ctx.who(dest)+" forwards to "+ctx.who(fwdExt.ForwardAllDestination), "forward all calls")
			return s.forwardTo(ctx, &fwdExt, fwdExt.ForwardAllDestination, timeout, depth+1)
		}
		ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
		s.recordIfNeeded(ctx, &fwdExt, dest)
		s.bridge(ctx, fmt.Sprintf("user/%s@%s", dest, ctx.domain))
		return true
	}

	if outsideNumber.MatchString(dest) {
		p, ok := s.outsideAllowed(ctx, owner, dest)
		if !ok {
			return false
		}
		s.recordIfNeeded(ctx, nil, dest)
		return s.routeOutside(ctx, dest, p.TollAllow, p.Tags, ctx.who(owner.Extension)+"'s call permissions", timeout) == outsideRouted
	}

	// A ring group, queue, IVR and so on: the dialplan routes it.
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", timeout), true)
	leg := fmt.Sprintf("loopback/%s/%s", dest, ctx.domain)
	if ctx.defaultForward {
		// The far side only gets the variables named in loopback_export.
		leg = fmt.Sprintf("{^^;%s=true;loopback_export=%s}", defaultForwardVar, defaultForwardVar) + leg
	}
	s.bridge(ctx, leg)
	return true
}

// forwardOrVoicemail sends the call to dest for ext, and to ext's voicemail
// if nobody takes it there. It returns false, like forwardTo, if the call
// couldn't be sent to dest at all.
func (s *Service) forwardOrVoicemail(ctx *callContext, ext *models.Extension, dest string, timeout int) bool {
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

// defaultForwardVar marks a call a tenant's forwarding default has sent on.
const defaultForwardVar = "callsign_default_forward"

// forwardByDefault sends the call where the tenant's default says, for an
// extension with no forward of its own. It returns false if the call
// hasn't been sent on.
func (s *Service) forwardByDefault(ctx *callContext, ext *models.Extension, event models.RuleEvent, why string) bool {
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
	return s.forwardOrVoicemail(ctx, ext, to, 0)
}

// findMe rings a rule's numbers, together or one after another, then
// sends an unanswered call to voicemail.
func (s *Service) findMe(ctx *callContext, er *extRules, r *models.CallHandlingRule) bool {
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

// deviceDial rings only the kinds of device a ring_devices rule picks.
// The extension's own SIP login counts as a desk phone.
func (s *Service) deviceDial(ctx *callContext, ext *models.Extension, r *models.CallHandlingRule) string {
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
