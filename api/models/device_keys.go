package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// MaxProfileKeys is more keys than any phone has, side panels included.
const MaxProfileKeys = 200

// DeviceKey is a key a device profile puts on all its phones: a busy lamp
// or a speed dial. The names are DeviceLine's.
type DeviceKey struct {
	LineType     string `json:"line_type"`               // blf, speed_dial
	BLFExtension string `json:"blf_extension,omitempty"` // what the lamp watches; "dnd+" and "forward+" alone mean the phone's own extension
	SpeedDial    string `json:"speed_dial,omitempty"`    // number to dial
	Label        string `json:"label,omitempty"`
}

// CleanDeviceKeys tidies a profile's keys, or says what is wrong with one.
func CleanDeviceKeys(keys []DeviceKey) ([]DeviceKey, error) {
	if len(keys) > MaxProfileKeys {
		return nil, fmt.Errorf("A profile can have %d keys at most", MaxProfileKeys)
	}
	out := make([]DeviceKey, 0, len(keys))
	for i, k := range keys {
		k.Label, k.BLFExtension, k.SpeedDial = strings.TrimSpace(k.Label), strings.TrimSpace(k.BLFExtension), strings.TrimSpace(k.SpeedDial)
		wrong := func(what string) ([]DeviceKey, error) { return nil, fmt.Errorf("Key %d: %s", i+1, what) }
		// One line each in the phone's settings file.
		if strings.ContainsFunc(k.Label+k.BLFExtension+k.SpeedDial, unicode.IsControl) {
			return wrong("remove the line break")
		}
		switch k.LineType {
		case "blf":
			k.SpeedDial = ""
			kind, target, lamp := SplitLamp(k.BLFExtension)
			own := kind == LampDND || kind == LampForward
			if k.BLFExtension == "" || lamp && target == "" && !own {
				return wrong("say what the lamp watches")
			}
			if _, ok := ParkLampSlot(target); kind == LampPark && !ok {
				return wrong("that isn't a parking slot")
			}
		case "speed_dial":
			k.BLFExtension = ""
			if k.SpeedDial == "" {
				return wrong("enter a number to dial")
			}
		default:
			return wrong("only busy lamps and speed dials can be shared")
		}
		out = append(out, k)
	}
	return out, nil
}

// DeviceKeysColumn is keys as the column stores them, for updates by map.
func DeviceKeysColumn(keys []DeviceKey) (string, error) {
	if keys == nil {
		keys = []DeviceKey{}
	}
	b, err := json.Marshal(keys)
	return string(b), err
}

// linesWithProfileKeys are the phone's own enabled lines and keys, then its
// profile's keys, which take the numbers after them. That way nothing a
// phone already has moves, and someone logging in to hot desk shifts them
// all alike. A key the phone has itself isn't added again.
func linesWithProfileKeys(d *Device) []DeviceLine {
	var out []DeviceLine
	last, own, ownAt, has := 0, "", 0, map[string]bool{}
	id := func(l DeviceLine) string { return l.LineType + " " + l.BLFExtension + l.SpeedDial }
	for _, l := range d.Lines {
		if !l.Enabled || d.Ports > 0 && l.LineNumber > d.Ports {
			continue
		}
		out = append(out, l)
		last = max(last, l.LineNumber)
		if l.LineType == "blf" || l.LineType == "speed_dial" {
			has[id(l)] = true
		} else if l.Extension != nil && (own == "" || l.LineNumber < ownAt) {
			own, ownAt = l.Extension.Extension, l.LineNumber
		}
	}
	if d.Profile == nil || d.Ports > 0 {
		return out // a gateway's ports have no keys
	}
	for _, k := range d.Profile.Keys {
		l := DeviceLine{LineType: k.LineType, BLFExtension: k.BLFExtension, SpeedDial: k.SpeedDial, Label: k.Label, Enabled: true}
		if _, target, lamp := SplitLamp(k.BLFExtension); lamp && target == "" {
			if own == "" {
				continue // no extension on this phone yet
			}
			l.BLFExtension += own
		}
		if has[id(l)] {
			continue
		}
		has[id(l)] = true
		last++
		l.LineNumber = last
		out = append(out, l)
	}
	return out
}

// phoneKey is a key the way the maker's phones are told of it. n counts the
// keys of the same kind so far, this one included. The templates pass the
// type and value on as they are, so these are the phones' own codes; phones
// of other makers get the plain names.
func phoneKey(maker, domain string, l DeviceLine, n int) KeyVariables {
	dial := l.LineType == "speed_dial"
	k := KeyVariables{ID: l.LineNumber, Category: "line", Type: "blf", Line: "1", Value: l.BLFExtension, Label: l.Label}
	if dial {
		k.Type, k.Value = "speed dial", l.SpeedDial
	}
	pick := func(speed, lamp string) string {
		if dial {
			return speed
		}
		return lamp
	}
	switch phoneMaker(maker) {
	case "yealink":
		k.Type = pick("13", "16")
	case "grandstream":
		k.Type, k.Line = pick("10", "11"), "0" // accounts count from 0
	case "fanvil":
		k.Type = pick("f", "bc")
	case "snom":
		k.Type, k.Line = pick("speed", "blf"), "" // whichever line is active
		if !dial {
			k.Value = "sip:" + k.Value + "@" + domain
		}
	case "cisco":
		// The key's own line is off; what it does is one string.
		at := k.Value + "@" + domain
		k.Type, k.Value = "disabled", pick("fnc=sd;ext="+at, "fnc=blf+sd+cp;sub="+at+";ext="+at)
		if name := strings.ReplaceAll(k.Label, ";", ","); name != "" {
			k.Value += ";nme=" + name
		}
	case "poly":
		// Lamps and speed dials are two lists, each numbered from 1.
		k.ID = n
		if kind, _, _ := SplitLamp(k.Value); !dial && kind == LampPark {
			k.Type = "automata" // also parks the call you're on
		} else if !dial {
			k.Type = "normal"
		}
		if k.Label == "" {
			k.Label = k.Value
		}
	}
	return k
}
