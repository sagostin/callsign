package freeswitch

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl/route"
)

// recordCallJourney adds to a call's journey (models.CallEvent) what
// FreeSWITCH saw: how it started, its transfers (a number, a time
// condition, a call flow, number translation), a carrier call's gateway
// and answer, and how it ended. Steps a module logged better are left out
// when the journey is read (models.CallJourney): they may not be saved yet.
func (h *FSHandler) recordCallJourney(rec *models.CallRecord, x *XMLCDRData) {
	if rec.TenantID == 0 {
		return
	}
	name := func(number string) string { return models.DialTargetLabel(h.DB, rec.TenantID, number) }
	steps := cdrJourneySteps(rec, x, name)
	if ref := x.Variables.CallBlock; ref != "" && len(steps) > 0 {
		label := "a rule since deleted"
		if block := models.CallBlockByRef(h.DB, rec.TenantID, ref); block != nil {
			label = block.Label()
		}
		s := models.NewCallStep(rec.TenantID, rec.UUID.String(), models.StepBlocked, "Stopped by call block", label)
		s.FromSwitch = true
		s.At = steps[len(steps)-1].At // just before the end
		steps = slices.Insert(steps, len(steps)-1, s)
	}
	if s, ok := h.noLineStep(rec, x); ok && len(steps) > 0 {
		s.At = steps[len(steps)-1].At
		steps = slices.Insert(steps, len(steps)-1, s)
	}
	models.SaveCallSteps(h.DB, steps...)
}

// noLineStep is the step for a call that found no outside line free, or
// whose caller was on as many calls as it may be.
func (h *FSHandler) noLineStep(rec *models.CallRecord, x *XMLCDRData) (models.CallEvent, bool) {
	if x.Variables.CallsFull == "true" {
		s := models.NewCallStep(rec.TenantID, rec.UUID.String(), models.StepBlocked, "The extension was on all the calls it may have", "its limit is "+x.Variables.MaxCalls+" at once")
		s.FromSwitch = true
		return s, true
	}
	label := ""
	if x.Variables.LinesFull == "true" {
		label = "All outside lines were in use"
	} else if rec.HangupCause == models.LineCause && x.Variables.RouteName != "" && models.MaxLines(h.DB, rec.TenantID) > 0 {
		label = "No outside line was free" // or the carrier had none: it says so the same way
	}
	if label == "" {
		return models.CallEvent{}, false
	}
	s := models.NewCallStep(rec.TenantID, rec.UUID.String(), models.StepBlocked, label, fmt.Sprintf("the limit is %d at once", models.MaxLines(h.DB, rec.TenantID)))
	s.FromSwitch = true
	return s, true
}

// cdrJourneySteps builds those steps. name names a dialled number ("" if
// it is none of the tenant's items).
func cdrJourneySteps(rec *models.CallRecord, x *XMLCDRData, name func(string) string) []models.CallEvent {
	id := rec.UUID.String()
	var steps []models.CallEvent
	add := func(at time.Time, kind, label, detail string) *models.CallEvent {
		s := models.NewCallStep(rec.TenantID, id, kind, label, detail)
		s.FromSwitch = true
		if !at.IsZero() {
			s.At = at
		}
		steps = append(steps, s)
		return &steps[len(steps)-1]
	}

	caller := rec.CallerIDNumber
	if rec.CallerIDName != "" && rec.CallerIDName != rec.CallerIDNumber {
		caller = rec.CallerIDName + " (" + rec.CallerIDNumber + ")"
	}

	// Callflows are listed newest first; walk them as they happened.
	flows := x.Callflow
	prev := ""
	for i := len(flows) - 1; i >= 0; i-- {
		p := flows[i].CallerProfile
		at := microsTime(flows[i].Times.ProfileCreatedTime)
		if i == len(flows)-1 {
			if at.IsZero() {
				at = rec.StartTime
			}
			if c := urlDecode(x.Variables.OriginationCallerIDNumber); c != "" && p.CallerIDNumber == p.DestinationNumber {
				// Placed by the PBX itself (a fax being sent).
				add(at, models.StepCall, "Called "+p.DestinationNumber+" as "+c, "")
			} else if p.Context == "public" {
				detail := ""
				if r := urlDecode(x.Variables.CallerRule); r != "" {
					detail = "caller rule: " + r
				}
				add(at, models.StepNumber, caller+" called "+p.DestinationNumber, detail)
			} else {
				add(at, models.StepCall, caller+" dialled "+p.DestinationNumber, "")
			}
			prev = p.DestinationNumber
			continue
		}
		dest := p.DestinationNumber
		if dest == "" || dest == prev || dest == route.QueueSurvey {
			continue
		}
		switch {
		case translated(prev, dest):
			add(at, models.StepRoute, "Number translated to "+dest, "from "+prev).Number = dest
		case name(dest) != "":
			add(at, models.StepTransfer, "Sent to "+name(dest), "").Number = dest
		default:
			add(at, models.StepTransfer, "Sent on to "+dest, "").Number = dest
		}
		prev = dest
	}

	// A carrier call's route and gateway, and its answer.
	if rec.GatewayName != "" {
		at := rec.StartTime
		if len(steps) > 0 {
			at = steps[len(steps)-1].At.Add(time.Millisecond)
		}
		// After a code was entered the dialplan started again for the same
		// number: that's when the route was taken.
		if urlDecode(x.Variables.CodeAsked) == "true" && len(flows) > 0 {
			if t := microsTime(flows[0].Times.ProfileCreatedTime); t.After(at) {
				at = t
			}
		}
		label := "Sent out via " + rec.GatewayName
		if r := urlDecode(x.Variables.RouteName); r != "" {
			label = "Route " + r + " via " + rec.GatewayName
		}
		detail := ""
		if d := urlDecode(x.Variables.RouteSentAs); d != "" {
			detail = "sent as " + d
		}
		add(at, models.StepRoute, label, detail)
	}
	if rec.BridgeTime != nil {
		add(*rec.BridgeTime, models.StepAnswered, "Answered", "")
	}

	end := rec.StartTime.Add(time.Duration(rec.Duration) * time.Second)
	if rec.EndTime != nil {
		end = *rec.EndTime
	}
	label := "Call ended"
	connected := rec.BridgeTime != nil
	switch urlDecode(x.Variables.HangupDisposition) {
	case "recv_bye":
		label = caller + " hung up"
	case "send_bye":
		if connected {
			label = "The other side hung up"
		} else {
			label = "The PBX ended the call"
		}
	case "recv_cancel":
		label = caller + " hung up before an answer"
	case "send_refuse":
		label = "Call refused"
	case "send_cancel":
		label = "Call cancelled"
	}
	detail := fmt.Sprintf("after %s", humanSeconds(rec.Duration))
	if why := models.HangupCauseText(rec.HangupCause); why != "" && why != "caller hung up" {
		detail = why + ", " + detail
	}
	add(end, models.StepHangup, label, detail)
	return steps
}

// translated: dest is prev in E.164 (the dialplan's number translation):
// same subscriber number, now with a +.
func translated(prev, dest string) bool {
	digits := strings.TrimLeft(prev, "+0")
	if !strings.HasPrefix(dest, "+") || len(digits) < 7 || strings.HasPrefix(prev, "+") {
		return false
	}
	return strings.HasSuffix(dest, digits[len(digits)-7:])
}

func microsTime(us string) time.Time {
	n, err := strconv.ParseInt(us, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMicro(n)
}

func humanSeconds(s int) string {
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}
