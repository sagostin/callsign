package models

import (
	"slices"
	"strings"
)

// Call classes on a call record, besides the outbound route classes.
const (
	CallClassInternal  = "internal"
	CallClassInbound   = "inbound"
	CallClassEmergency = "emergency"
	CallClassTollFree  = "toll_free"
)

// tollFreeNANP are the North American toll-free area codes.
var tollFreeNANP = []string{"800", "833", "844", "855", "866", "877", "888"}

// CallClassOf classifies a call for billing. CallSign classifies and
// reports; it doesn't rate. An outside call is emergency or toll-free by
// its number; a route's own class (premium, say: routeClass, the route's
// TollAllow) comes next; else it's international or domestic by the
// number and the tenant's country, as the call class guard decides it.
func CallClassOf(country Country, direction CallDirection, routeClass, dest string) string {
	switch direction {
	case CallDirectionLocal:
		return CallClassInternal
	case CallDirectionInbound:
		return CallClassInbound
	}
	if slices.Contains(EmergencyNumbers, strings.TrimPrefix(dest, "+")) {
		return CallClassEmergency
	}
	intl := country.IsInternational(dest)
	if d := strings.TrimPrefix(dest, "+"); !intl && country.CallingCode == "1" && len(d) == 11 && d[0] == '1' && slices.Contains(tollFreeNANP, d[1:4]) {
		return CallClassTollFree
	}
	if c := RouteOwnClass(routeClass); c != "" && !strings.Contains(c, ",") {
		return c
	}
	if intl {
		return TollInternational
	}
	return "domestic"
}

// Call outcomes on a call record.
const (
	CallAnswered  = "answered"
	CallBusy      = "busy"
	CallNoAnswer  = "no_answer"
	CallCancelled = "cancelled" // the caller hung up before an answer
	CallFailed    = "failed"
)

// CallOutcomeOf says how a call ended: answered if anything answered it
// (a person, voicemail, an IVR), else by its hangup cause.
func CallOutcomeOf(r *CallRecord) string {
	if r.AnswerTime != nil {
		return CallAnswered
	}
	switch r.HangupCause {
	case "USER_BUSY":
		return CallBusy
	case "NO_ANSWER", "NO_USER_RESPONSE", "ALLOTTED_TIMEOUT":
		return CallNoAnswer
	case "ORIGINATOR_CANCEL", "NORMAL_CLEARING":
		return CallCancelled
	}
	return CallFailed
}
