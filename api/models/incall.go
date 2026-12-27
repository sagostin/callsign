package models

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// In-call codes are pressed on the keypad while two people are talking, such
// as *1 and a number to send the other person there, or *3 to record. FreeSWITCH only
// listens for them on legs that are one of the tenant's extensions, and only
// while the leg is connected to someone: the directory puts InCallVars on
// every call an extension places and on every leg that rings it. An outside
// caller's leg never has them, so the codes do nothing for them.
//
// When a code is pressed, the leg runs that code's dialplan extension, like
// a dialled one, which hands it to the feature code module.

// InCallExtVar is the channel variable naming the extension a leg is, with
// its domain ("1001@pbx.test"): the leg of a call from outside has no
// domain_name of its own.
const InCallExtVar = "callsign_incall_ext"

// InCallTransferVar is on an extension's leg while it asks someone before
// transferring its call to them: "attended:1002". If the leg hangs up with it,
// the other two were joined, and the call tracker raises call.transferred. If
// the extension goes back to its call, it is cleared (InCallForget).
const InCallTransferVar = "callsign_transfer"

// InCallConsultVar is the dial string for the second call of an attended
// transfer, which the code's dialplan extension places once the feature code
// module has asked for the number.
const InCallConsultVar = "callsign_consult"

// InCallForget, run with execute_extension, clears both when the extension
// is back with its call. Plain "unset" would also run on a leg that has hung
// up, where they still count.
const InCallForget = "unset:" + InCallTransferVar + ",unset:" + InCallConsultVar + " inline"

// InCallRealm keeps the codes apart from other key bindings on the leg.
const InCallRealm = "callsign"

// keypadCode is what can be pressed during a call and matched literally.
var keypadCode = regexp.MustCompile(`^[*#][0-9*#]{1,7}$`)

// IsInCallFunction reports whether a function runs during a call instead of
// being dialled.
func IsInCallFunction(key string) bool {
	return slices.Contains(inCallFunctions, key)
}

var inCallFunctions = []string{FnTransferBlind, FnTransferAttended, FnRecordingCall}

func (fc *FeatureCode) checkInCall() error {
	if fc.CodeRegex != "" {
		return errors.New("a code pressed during a call can't have a pattern: the number is asked for after the code")
	}
	if !keypadCode.MatchString(fc.Code) {
		return errors.New("a code pressed during a call is * or # and up to 7 more keys (0-9, * and #)")
	}
	return nil
}

// InCallVars are the channel variables that let an extension's leg use the
// tenant's in-call codes, in a fixed order; none when it has no codes.
func InCallVars(db *gorm.DB, ext *Extension, domain string) [][2]string {
	if db == nil || ext == nil || domain == "" {
		return nil
	}
	var codes []FeatureCode
	db.Where("tenant_id = ? AND enabled = ? AND function IN ?", ext.TenantID, true,
		inCallFunctions).Order(`"order" ASC, id ASC`).Find(&codes)
	off := map[uint]bool{}
	if len(codes) > 0 {
		for _, id := range EffectivePermissionsOf(db, ext).DisabledFeatureCodes {
			off[id] = true
		}
	}
	var out [][2]string
	for _, fc := range codes {
		if off[fc.ID] || fc.checkInCall() != nil {
			continue
		}
		if fn, ok := LookupFeatureFunction(fc.Function); ok && fn.Module != "" && !ModuleEnabled(db, ext.TenantID, fn.Module) {
			continue
		}
		out = append(out, [2]string{fmt.Sprintf("execute_on_pre_bridge_code_%d", fc.ID),
			fmt.Sprintf("bind_digit_action %s,%s,exec:execute_extension,%s XML %s", InCallRealm, fc.Code, fc.Code, domain)})
	}
	if len(out) == 0 {
		return nil
	}
	// These run each time the leg stops talking to someone but is still up.
	return append(out,
		[2]string{"execute_on_post_bridge_codes", "clear_digit_action " + InCallRealm},
		[2]string{"execute_on_post_bridge_transfer", "execute_extension " + InCallForget},
		[2]string{InCallExtVar, ext.Extension + "@" + domain})
}

// dialVars writes channel variables for the front of a dial string. The
// values contain commas, so the pairs are separated by ";".
func dialVars(vars [][2]string) string {
	parts := make([]string, len(vars))
	for i, v := range vars {
		parts[i] = v[0] + "=" + v[1]
	}
	return "{^^;" + strings.Join(parts, ";") + "}"
}
