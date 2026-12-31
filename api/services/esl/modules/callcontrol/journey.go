package callcontrol

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

// step logs a step of this call's journey (models.CallEvent).
func (ctx *callContext) step(kind, label, detail string) {
	models.LogCallStep(ctx.db, ctx.tenantID, ctx.uuid, kind, label, detail)
}

// who names an extension or number for a journey: "Alice (1001)", or the
// number itself.
func (ctx *callContext) who(number string) string {
	if number == "" {
		return "someone"
	}
	if ext := models.ExtensionDisplayName(ctx.db, ctx.tenantID, number); ext != "" {
		return ext
	}
	if ep := models.EndpointDisplayName(ctx.db, ctx.tenantID, number); ep != "" {
		return ep // a phone or app signed in under its own name
	}
	return number
}

// legVars are the [..] / {..} variable blocks in front of a dial leg.
var legVars = regexp.MustCompile(`^(\[[^\]]*\]|\{[^}]*\}|<[^>]*>)+`)

// dialTargets names who a dial string rings: "Alice (1001), 1002",
// "+14155550100 via carrier".
func (ctx *callContext) dialTargets(dial string) string {
	dial = strings.NewReplacer(":_:", ",", "|", ",").Replace(dial)
	var names []string
	for _, leg := range splitLegs(dial) {
		leg = legVars.ReplaceAllString(strings.TrimSpace(leg), "")
		parts := strings.Split(leg, "/")
		switch {
		case leg == "", strings.HasPrefix(leg, models.WakeLeg): // a closed app, named already
			continue
		case strings.HasPrefix(leg, "${sofia_contact(") && strings.HasSuffix(leg, ")}"):
			// One registration: an extension's own login, a device, an app.
			names = append(names, ctx.who(strings.SplitN(strings.TrimSuffix(strings.TrimPrefix(leg, "${sofia_contact("), ")}"), "@", 2)[0]))
		case parts[0] == "user" && len(parts) > 1:
			names = append(names, ctx.who(strings.SplitN(parts[1], "@", 2)[0]))
		case parts[0] == "loopback" && len(parts) > 1:
			names = append(names, parts[1])
		case len(parts) > 3 && parts[0] == "sofia" && parts[1] == "gateway":
			names = append(names, parts[3]+" via "+parts[2])
		default:
			names = append(names, leg)
		}
	}
	return strings.Join(names, ", ")
}

// splitLegs splits a dial string on the commas between legs, leaving the
// commas inside [..] and {..} leg settings alone.
func splitLegs(dial string) []string {
	var legs []string
	depth, start := 0, 0
	for i, r := range dial {
		switch r {
		case '[', '{', '(':
			depth++
		case ']', '}', ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				legs = append(legs, dial[start:i])
				start = i + 1
			}
		}
	}
	return append(legs, dial[start:])
}

var (
	dialedExtension = regexp.MustCompile(`(?:\buser/|\bpresence_id=)([^@,\]}]+)@`)
	numberish       = regexp.MustCompile(`^\+?[0-9*#]+$`)
)

// answeredExtension is the extension that answered a bridge to dial, "" if
// that isn't clear. dialed is who FreeSWITCH says it rang, which may be left
// over from an earlier bridge of the call.
func answeredExtension(dial, dialed string) string {
	rung := map[string]bool{}
	for _, m := range dialedExtension.FindAllStringSubmatch(dial, -1) {
		rung[m[1]] = true
	}
	if rung[dialed] {
		return dialed
	}
	if len(rung) == 1 {
		for ext := range rung {
			return ext
		}
	}
	return ""
}

// answerer names who answered at the address who. A browser phone's address
// is a random code, so the extension it was rung for says more.
func (ctx *callContext) answerer(dial, dialed, who string) string {
	name := ctx.who(who)
	if who != "" && (name != who || numberish.MatchString(who)) {
		return name
	}
	if ext := answeredExtension(dial, dialed); ext != "" {
		return ctx.who(ext)
	}
	return name
}

// bridgeSteps logs how a ring attempt (a bridge) ended: who answered and
// when, or why nobody did. A caller hanging up is left to the call
// record's last step.
func (ctx *callContext) bridgeSteps(dial string, ev *eventsocket.Event, result string, rangFor time.Duration) {
	switch result {
	case "SUCCESS":
		who, dialed := "", ""
		at := time.Time{}
		if ev != nil {
			who = firstNonEmpty(ev.Get("Other-Leg-Destination-Number"), ev.Get("Other-Leg-Callee-Id-Number"), ev.Get("Variable_callee_id_number"))
			dialed = ev.Get("Variable_dialed_user")
			at = microsTime(firstNonEmpty(ev.Get("Other-Leg-Channel-Answered-Time"), ev.Get("Caller-Channel-Bridged-Time")))
		}
		s := models.NewCallStep(ctx.tenantID, ctx.uuid, models.StepAnswered, "Answered by "+ctx.answerer(dial, dialed, who), "")
		if !at.IsZero() {
			s.At = at
		}
		models.SaveCallSteps(ctx.db, s)
	case "PICKED_OFF":
		ctx.step(models.StepAnswered, "Picked up by another phone", "")
	case "ORIGINATOR_CANCEL":
	default:
		what := models.HangupCauseText(result)
		if what == "" {
			what = "not answered"
		}
		ctx.step(models.StepNoAnswer, strings.ToUpper(what[:1])+what[1:], "after "+humanDuration(rangFor))
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" && s != "0" {
			return s
		}
	}
	return ""
}

// microsTime reads FreeSWITCH's microsecond timestamps.
func microsTime(us string) time.Time {
	n, err := strconv.ParseInt(us, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.UnixMicro(n)
}

func humanDuration(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}
