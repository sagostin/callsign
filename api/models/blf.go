package models

import (
	"fmt"
	"strconv"
	"strings"
)

// BLF lamps for PBX features. A phone key watches "<kind>+<target>@domain";
// the kind is also the presence proto FreeSWITCH files the subscription
// under, so a lamp update must carry the same one. Plain extension lamps
// ("1001@domain") are FreeSWITCH's own call presence and need nothing here.
const (
	LampDND     = "dnd"     // dnd+<extension>: lit while do-not-disturb is on
	LampForward = "forward" // forward+<extension>: lit while forward-all is on
	LampFlow    = "flow"    // flow+<feature code or extension>: lit in any mode but the first
	LampPark    = "park"    // park+*57NN: lit while a call is parked in slot NN
)

// LampUser is the presence identity a key for this lamp subscribes to.
func LampUser(kind, target, domain string) string {
	return kind + "+" + target + "@" + domain
}

// ParkLampTarget names a parking slot's lamp: the code that retrieves it.
func ParkLampTarget(slot int) string { return fmt.Sprintf("*57%02d", slot) }

// ParkLampSlot reads the slot number back from a park lamp target.
func ParkLampSlot(target string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(target, "*57"))
	if err != nil || !strings.HasPrefix(target, "*57") || n < 0 {
		return 0, false
	}
	return n, true
}

// CallFlowLampTargets are the names a key may use for a call flow's lamp:
// its feature code and its extension.
func CallFlowLampTargets(f *CallFlow) []string {
	var out []string
	for _, t := range []string{f.FeatureCode, f.Extension} {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// SplitLamp splits a feature lamp's key value ("park+*5701", or with the
// domain after it) into its kind and target.
func SplitLamp(value string) (kind, target string, ok bool) {
	value, _, _ = strings.Cut(value, "@")
	kind, target, ok = strings.Cut(value, "+")
	switch kind {
	case LampDND, LampForward, LampFlow, LampPark:
		return kind, target, ok
	}
	return "", "", false
}

// LampKeyExpression matches what a phone dials when a feature lamp's key is
// pressed: the lamp's own name.
const LampKeyExpression = `^(?:dnd|forward|flow|park)\+.+$`
