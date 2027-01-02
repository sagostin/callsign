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

// handling is what running an extension's call handling needs.
type handling struct {
	ext  *models.Extension
	list *models.CallHandling
	call models.RuleCall
}

func (s *Service) loadHandling(ctx *callContext, ext *models.Extension) *handling {
	return &handling{
		ext:  ext,
		list: models.LoadCallHandling(ctx.db, ext),
		call: models.RuleCall{CallerNumber: ctx.callerID, CallerName: ctx.callerName, Called: ctx.inboundNumber,
			At: models.SwitchNow().In(models.TenantLocation(ctx.db, ext.TenantID))},
	}
}

// runHandling runs the list at one point of a call: the first row that is
// for this call and can act. A row that can't (forwarding not allowed,
// voicemail off) leaves the call to the next. next is what happened if the
// row ran out of steps with nobody taking the call, or "".
func (s *Service) runHandling(ctx *callContext, h *handling, when models.RuleEvent) (next models.RuleEvent) {
	holidays := models.DBHolidays(ctx.db)
	h.call.Line = ctx.manager.LineState(ctx.domain) // asked afresh at each point
	rows := h.list.Rows(when)
	skip := map[string]bool{}
	for i := range rows {
		row := &rows[i]
		if (row.Set() != "" && skip[row.Set()]) || !row.Applies(h.call, holidays) || !s.announce(ctx, h.ext, row) {
			continue
		}
		acted, next := s.runRow(ctx, h.ext, row)
		if acted {
			return next
		}
		if row.Set() != "" {
			skip[row.Set()] = true
		}
	}
	return ""
}

// whyForwarded says when a forward applies, for the journey.
var whyForwarded = map[models.RuleEvent]string{
	models.RuleOnPhone:  "when busy",
	models.RuleNoAnswer: "on no answer",
	models.RuleOffline:  "when the phone is offline",
}

// announce logs that a row has been chosen. It returns false for a row that
// must be passed over: the tenant's default, if it has sent this call on
// already or would send it back to whoever is calling.
func (s *Service) announce(ctx *callContext, ext *models.Extension, row *models.HandlingRow) bool {
	to, why := row.Steps.FirstTo(), whyForwarded[row.When]
	switch {
	case row.Source == models.SourceRule:
		whose := "this extension's rule"
		if row.From == models.FromProfile {
			whose = "its profile's rule"
		}
		ctx.logger.Infof("Call rule %q (%s) matched at %s", row.Name, whose, row.When)
		ctx.step(models.StepRule, "Rule \""+row.Name+"\"", whose+": "+row.Summary)
	case row.Source == models.SourceForwardAll:
		ctx.logger.Infof("Forward all to %s", to)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(to), "forward all calls")
	case row.Source == models.SourceForward:
		ctx.logger.Infof("Forward %s to %s", why, to)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(to), why)
	case row.Source == models.SourceNoAnswer:
		if to == "" {
			ctx.step(models.StepBlocked, "Call ended", "the extension's no-answer action")
			break
		}
		ctx.step(models.StepForward, "Sent to "+ctx.who(to), "the extension's no-answer action")
	case row.From == models.FromTenant:
		if to == ctx.userName {
			return false
		}
		if ctx.defaultForward {
			ctx.step(models.StepBlocked, "Not forwarded to "+ctx.who(to), "the tenant's default has sent this call on already")
			return false
		}
		ctx.defaultForward = true
		ctx.logger.Infof("Tenant default: forward %s to %s", why, to)
		ctx.step(models.StepForward, "Forwarded to "+ctx.who(to), why+", the tenant's default")
	case row.When == models.RuleDND && row.Steps[0].Do == models.StepDoRefuse:
		ctx.step(models.StepBlocked, "Caller hears busy", "do not disturb")
	}
	return true
}

// runRow does a row's steps until someone takes the call or a step ends it.
// acted is false if none of them could do anything with the call. A last
// step (voicemail, refuse, end) is for a call nobody took: when the steps
// before it couldn't even try, the row hasn't acted.
func (s *Service) runRow(ctx *callContext, ext *models.Extension, row *models.HandlingRow) (acted bool, next models.RuleEvent) {
	couldNot := false
	for i := range row.Steps {
		st := &row.Steps[i]
		if st.Last() && couldNot && !acted {
			return false, ""
		}
		if acted && ctx.conn.HungUp() {
			return true, ""
		}
		tried := true
		switch st.Do {
		case models.StepDoRing:
			tried = row.When == models.RuleAnyCall && s.ringExtension(ctx, ext, st)
			if tried {
				if ctx.conn.HungUp() {
					return true, ""
				}
				if next = ringResult(s.getBridgeResult(ctx)); next == "" {
					return true, "" // answered, picked up, or refused by the callee
				}
			}
		case models.StepDoNumbers, models.StepDoSend:
			if st.Do == models.StepDoNumbers {
				tried = s.ringNumbers(ctx, ext, st)
			} else if tried = st.To != ""; tried {
				// Without this FreeSWITCH hangs up on the caller when it fails.
				ctx.conn.Execute("set", "continue_on_fail=true", true)
				tried = s.forwardTo(ctx, ext, st.To, st.Timeout, 1)
			}
			if tried {
				res := s.getBridgeResult(ctx)
				if res == "SUCCESS" || res == "PICKED_OFF" {
					return true, ""
				}
				if next = ringResult(res); next == "" {
					next = models.RuleNoAnswer
				}
			}
		case models.StepDoVoicemail:
			box := st.To
			if box == "" {
				box = ext.Extension
			}
			on := box != ext.Extension
			if !on {
				on, _ = models.VoicemailOn(ctx.db, ext)
			}
			if on && vmModuleOn(ctx, ext.TenantID) {
				ctx.conn.Execute("answer", "", true)
				greeting, name := "", ""
				if g := models.FindGreeting(ctx.db, ext.TenantID, ext, st.Greeting); g != nil {
					greeting, name = g.Path(), "“"+g.Name+"”"
				} else if st.Greeting == models.GreetingStandard {
					greeting, name = models.GreetingStandard, "the standard one"
				}
				s.toVoicemailWith(ctx, box, greeting, name)
				return true, ""
			}
			tried = false
			if row.Source == models.SourceRule && !acted {
				ctx.step(models.StepBlocked, "Voicemail is off", "")
			}
		case models.StepDoRefuse:
			code := map[string]string{"busy": "486 Busy Here", "declined": "603 Decline"}[st.Reason]
			if code == "" {
				code = "480 Temporarily Unavailable"
			}
			ctx.conn.Execute("respond", code, false)
			return true, ""
		case models.StepDoEnd:
			if !acted {
				ctx.conn.Execute("hangup", "NO_ANSWER", false)
			}
			// Otherwise the last attempt is why the call ends.
			return true, ""
		}
		if tried {
			acted = true
		} else {
			couldNot = true
		}
	}
	return acted, next
}

// ringResult is where a ring attempt leaves the call, or "" if it is over.
func ringResult(result string) models.RuleEvent {
	switch result {
	case "USER_BUSY":
		return models.RuleOnPhone
	case "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE":
		return models.RuleNoAnswer
	case "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT":
		return models.RuleOffline
	}
	return ""
}

// ringExtension rings the extension's own phones and apps: all of them,
// some kinds, or all of them with other numbers (follow me). It returns
// false if the step names devices or numbers and none of them can ring.
func (s *Service) ringExtension(ctx *callContext, ext *models.Extension, st *models.HandlingStep) bool {
	dial := fmt.Sprintf("user/%s@%s", ext.Extension, ctx.domain)
	ringTime := st.Timeout
	if ringTime <= 0 {
		ringTime = models.RingTimeout(ctx.db, ext)
	}
	switch {
	case len(st.Devices) > 0:
		if dial = s.deviceDial(ctx, ext, st.Devices); dial == "" {
			ctx.step(models.StepBlocked, "None of the chosen devices", "ringing every device")
			return false
		}
	case len(st.Numbers) > 0:
		if dial, ringTime = s.followMeDial(ctx, ext, st.Numbers, ringTime); dial == "" {
			return false
		}
	}
	ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", ringTime), true)
	ctx.conn.Execute("set", fmt.Sprintf("hangup_after_bridge=%t", !ctx.keepCaller), true)
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	ctx.conn.Execute("set", "ringback="+models.TenantCountry(ctx.db, ctx.tenantID).Ring, true)

	// Set diversion header for call routing visibility
	ctx.conn.Execute("set", fmt.Sprintf("sip_h_Diversion=<sip:%s@%s>", ext.Extension, ctx.domain), true)
	// The extension's own ring, unless the number or ring group sent one.
	if tone := models.AlertInfoHeader(models.WithProfile(ctx.db, ext).RingTone); tone != "" && !ctx.alertSet {
		ctx.conn.Execute("set", "sip_h_Alert-Info="+tone, true)
		defer func() {
			if !ctx.conn.HungUp() { // it isn't for wherever the call goes next
				ctx.conn.Execute("unset", "sip_h_Alert-Info", true)
			}
		}()
	}
	s.bridge(ctx, dial)
	return true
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
		if models.WithLocks(ctx.db, &fwdExt).ForwardAllEnabled && fwdExt.ForwardAllDestination != "" && fwdExt.ID != owner.ID {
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
		return s.routeOutside(ctx, dest, owner.Extension, p.TollAllow, p.Tags, ctx.who(owner.Extension)+"'s call permissions", timeout) == outsideRouted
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

// defaultForwardVar marks a call a tenant's forwarding default has sent on.
const defaultForwardVar = "callsign_default_forward"

// ringNumbers rings a step's numbers, together or one after another. It
// returns false if none of them can ring.
func (s *Service) ringNumbers(ctx *callContext, ext *models.Extension, st *models.HandlingStep) bool {
	var legs []string
	for _, t := range st.Numbers {
		n := t.Number
		var vars []string
		if st.InTurn {
			each := t.Timeout
			if each <= 0 {
				each = 15
			}
			vars = append(vars, fmt.Sprintf("leg_timeout=%d", each))
		} else {
			if t.Timeout > 0 {
				vars = append(vars, fmt.Sprintf("leg_timeout=%d", t.Timeout))
			}
			if t.Delay > 0 {
				vars = append(vars, fmt.Sprintf("leg_delay_start=%d", t.Delay))
			}
		}
		leg, outside := fmt.Sprintf("loopback/%s/%s", n, ctx.domain), false
		switch {
		case models.ExtensionDisplayName(ctx.db, ctx.tenantID, n) != "":
			leg = fmt.Sprintf("user/%s@%s", n, ctx.domain)
		case outsideNumber.MatchString(n):
			if _, ok := s.outsideAllowed(ctx, ext, n); !ok {
				continue
			}
			outside = true
		}
		if t.Confirms(outside) {
			// Press 1 to take it, so an outside voicemail can't answer.
			vars = append(vars, "group_confirm_key=1", "group_confirm_file=ivr/ivr-to_accept_press_one.wav", "confirm_timeout=5")
		}
		if len(vars) > 0 {
			leg = "[" + strings.Join(vars, ",") + "]" + leg
		}
		legs = append(legs, leg)
	}
	if len(legs) == 0 {
		return false
	}
	sep := ","
	if st.InTurn {
		sep = "|"
	} else {
		ringTime := st.Timeout
		if ringTime <= 0 {
			ringTime = models.RingTimeout(ctx.db, ext)
			for _, t := range st.Numbers {
				ringTime = max(ringTime, t.Delay+t.Timeout)
			}
		}
		ctx.conn.Execute("set", fmt.Sprintf("call_timeout=%d", ringTime), true)
	}
	ctx.conn.Execute("set", "continue_on_fail=true", true)
	s.recordIfNeeded(ctx, ext, ext.Extension)
	s.bridge(ctx, strings.Join(legs, sep))
	return true
}

// deviceDial rings only some kinds of device.
func (s *Service) deviceDial(ctx *callContext, ext *models.Extension, kinds []string) string {
	users, wakes := models.DeviceUsers(ctx.db, ext, kinds)
	if len(users) == 0 {
		return ""
	}
	return models.UsersDialString(ext.Extension, ctx.domain, users, models.LegVars(ctx.db, ext, ctx.domain), wakes...)
}
