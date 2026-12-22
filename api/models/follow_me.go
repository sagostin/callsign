package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
)

// FollowMeTarget is one number follow me rings: it starts Delay seconds
// after the call arrives and rings for Timeout seconds. Several targets
// with the same delay ring together; rising delays ring one after another.
type FollowMeTarget struct {
	Number  string `json:"number"`
	Delay   int    `json:"delay"`
	Timeout int    `json:"timeout"`
	// Confirm asks whoever answers to press 1 to take the call, so a mobile's
	// own voicemail can't answer it. Nil means on for numbers outside the PBX.
	Confirm *bool `json:"confirm,omitempty"`
}

// FollowMeTargets is an extension's follow me list, stored as JSON.
type FollowMeTargets []FollowMeTarget

// FollowMeMax is the most numbers a follow me list may hold.
const FollowMeMax = 10

func (t FollowMeTargets) Value() (driver.Value, error) {
	if t == nil {
		t = FollowMeTargets{}
	}
	return json.Marshal(t)
}

func (t *FollowMeTargets) Scan(value interface{}) error {
	if value == nil {
		*t = nil
		return nil
	}
	b, err := jsonBytes(value)
	if err != nil {
		return err
	}
	if len(b) == 0 {
		*t = nil
		return nil
	}
	return json.Unmarshal(b, t)
}

// Clean checks a list before it is saved: numbers must be dialable, blank
// rows and repeats are dropped, delays run 0–300 s and ring times 5–300 s
// (30 when left out).
func (t FollowMeTargets) Clean() (FollowMeTargets, error) {
	out := FollowMeTargets{}
	seen := map[string]bool{}
	for _, x := range t {
		x.Number = strings.TrimSpace(x.Number)
		if x.Number == "" {
			continue
		}
		if !dialableDigits.MatchString(x.Number) {
			return nil, fmt.Errorf("%q isn't a number that can be dialled", x.Number)
		}
		if seen[x.Number] {
			continue
		}
		seen[x.Number] = true
		if x.Delay < 0 || x.Delay > 300 {
			return nil, fmt.Errorf("delay for %s must be 0–300 seconds", x.Number)
		}
		if x.Timeout == 0 {
			x.Timeout = 30
		}
		if x.Timeout < 5 || x.Timeout > 300 {
			return nil, fmt.Errorf("ring time for %s must be 5–300 seconds", x.Number)
		}
		out = append(out, x)
	}
	if len(out) > FollowMeMax {
		return nil, fmt.Errorf("follow me can ring at most %d numbers", FollowMeMax)
	}
	return out, nil
}

// Confirms reports whether this leg asks for a key press before it is
// connected. outside says whether the number is outside the PBX.
func (x FollowMeTarget) Confirms(outside bool) bool {
	if x.Confirm != nil {
		return *x.Confirm
	}
	return outside
}

// FollowMeList is the extension's follow me numbers. Extensions saved
// before the list existed have a single number, rung with the extension.
func (e *Extension) FollowMeList() FollowMeTargets {
	if len(e.FollowMeDestinations) > 0 {
		return e.FollowMeDestinations
	}
	if n := strings.TrimSpace(e.FollowMeDestination); n != "" {
		return FollowMeTargets{{Number: n, Timeout: 30}}
	}
	return nil
}

// SetFollowMe stores a cleaned list, keeping the old single-number column
// in step with its first number.
func (e *Extension) SetFollowMe(list FollowMeTargets) {
	e.FollowMeDestinations = list
	e.FollowMeDestination = ""
	if len(list) > 0 {
		e.FollowMeDestination = list[0].Number
	}
}
