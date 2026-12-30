package models

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// A profile can lock points of a call, so its extensions follow it there:
// their own rules, forwarding, follow me and no-answer action are passed
// over, and what follows (the profile's rules, the tenant's default, what is
// built in) decides. It can lock the ring time, and it can stop users
// changing their call handling themselves. Do not disturb stays the user's;
// what it does can be locked.

// CallLocks is what an extension's profile decides for it.
type CallLocks struct {
	// Profile is the profile's name, "" without one.
	Profile   string `json:"profile"`
	ProfileID uint   `json:"profile_id"`
	// Events are the points of a call that are locked.
	Events map[RuleEvent]bool `json:"events"`
	// RingTime: its own ring time doesn't count.
	RingTime bool `json:"ring_time"`
	// UsersEdit: users may change their call handling, in the portal and
	// with star codes.
	UsersEdit bool `json:"users_edit"`
}

// CallLocksOf loads what an extension's profile locks.
func CallLocksOf(db *gorm.DB, ext *Extension) CallLocks {
	l := CallLocks{Events: map[RuleEvent]bool{}, UsersEdit: true}
	if ext.ProfileID == nil {
		return l
	}
	var p ExtensionProfile
	if db.Select("id", "name", "call_handling").Where("id = ? AND tenant_id = ?", *ext.ProfileID, ext.TenantID).Limit(1).Find(&p).Error != nil || p.ID == 0 {
		return l
	}
	l.Profile, l.ProfileID, l.RingTime = p.Name, p.ID, p.CallHandling.LockRingTime
	l.UsersEdit = p.CallHandling.UsersEdit == nil || *p.CallHandling.UsersEdit
	for _, ev := range p.CallHandling.Locked {
		l.Events[ev] = true
	}
	return l
}

// lockPoint is the point of a call an event belongs to: forwarding calls
// "nothing signed in" unavailable.
func lockPoint(ev RuleEvent) RuleEvent {
	if ev == RuleUnavailable {
		return RuleOffline
	}
	return ev
}

// WithLocks is an extension without the settings of its own that its
// profile's locks overrule. Whatever acts on an extension's forwarding,
// follow me or ring time reads them from this.
func WithLocks(db *gorm.DB, ext *Extension) *Extension {
	if ext.ProfileID == nil || !(ext.OwnForwards() || ext.FollowMeEnabled || ext.CallTimeout != nil || ownNoAnswer(ext) ||
		ext.ForwardBusyEnabled != nil || ext.ForwardNoAnswerEnabled != nil || ext.ForwardUserNotRegisteredEnabled != nil) {
		return ext
	}
	return CallLocksOf(db, ext).apply(ext)
}

func ownNoAnswer(e *Extension) bool {
	return e.NoAnswerAction != "" && e.NoAnswerAction != "voicemail"
}

func (l CallLocks) apply(ext *Extension) *Extension {
	if len(l.Events) == 0 && !l.RingTime {
		return ext
	}
	e := *ext
	if l.Events[RuleAnyCall] {
		e.ForwardAllEnabled, e.FollowMeEnabled = false, false
	}
	for ev := range forwardSettings {
		if l.Events[lockPoint(ev)] {
			e.SetForward(ev, nil)
		}
	}
	if l.Events[RuleNoAnswer] {
		e.NoAnswerAction, e.NoAnswerForwardTo = "voicemail", ""
	}
	if l.RingTime {
		e.CallTimeout = nil
	}
	return &e
}

// Refuses says why a star code or the portal may not change what a user's
// extension does at a point of a call, or "".
func (l CallLocks) Refuses(ev RuleEvent) string {
	switch {
	case !l.UsersEdit:
		return "Your administrator decides your call handling"
	case l.Events[lockPoint(ev)]:
		return "The profile “" + l.Profile + "” decides this"
	}
	return ""
}

// RefusesRule says why an extension's own rule would never run, because
// every point of a call it is for is locked, or "". A rule that is off may
// be kept.
func (l CallLocks) RefusesRule(r *CallHandlingRule) string {
	if !r.Enabled || len(l.Events) == 0 {
		return ""
	}
	for _, ev := range HandlingEvents {
		if r.Events.Has(ev) && !l.Events[ev] {
			return ""
		}
	}
	return "The profile “" + l.Profile + "” decides this, so the rule wouldn't run"
}

// eventWords says when a point of a call is.
var eventWords = map[RuleEvent]string{
	RuleAnyCall: "a call comes in", RuleOnPhone: "it's on another call", RuleNoAnswer: "nobody answers",
	RuleOffline: "nothing is signed in", RuleDND: "do not disturb is on",
}

// CheckChange says why changing an extension's own call settings from before
// to after isn't allowed, or "". A user may be barred from any change;
// nobody may turn on what a lock would pass over.
func (l CallLocks) CheckChange(before, after *Extension, byUser bool) string {
	type part struct {
		ev  RuleEvent // "" for the ring time
		of  func(e *Extension) []any
		set func(e *Extension) bool
	}
	parts := []part{
		{RuleAnyCall, func(e *Extension) []any {
			return []any{e.ForwardAllEnabled, e.ForwardAllDestination, e.FollowMeEnabled, e.FollowMeList()}
		}, func(e *Extension) bool { return e.ForwardAllEnabled || e.FollowMeEnabled }},
		{RuleNoAnswer, func(e *Extension) []any { return []any{e.NoAnswerAction, e.NoAnswerForwardTo} }, ownNoAnswer},
		{"", func(e *Extension) []any { return []any{e.CallTimeout} }, func(e *Extension) bool { return e.CallTimeout != nil }},
	}
	for _, ev := range []RuleEvent{RuleOnPhone, RuleNoAnswer, RuleUnavailable} {
		parts = append(parts, part{ev, func(e *Extension) []any {
			to, own := e.OwnForward(ev)
			return []any{to, own, e.SavedForward(ev)}
		}, func(e *Extension) bool { _, own := e.OwnForward(ev); return own }})
	}
	for _, p := range parts {
		if reflect.DeepEqual(p.of(before), p.of(after)) {
			continue
		}
		switch {
		case byUser && !l.UsersEdit:
			return l.Refuses(RuleAnyCall)
		case !p.set(after):
		case p.ev == "" && l.RingTime:
			return "The profile “" + l.Profile + "” decides how long it rings"
		case p.ev != "" && l.Events[lockPoint(p.ev)]:
			return "The profile “" + l.Profile + "” decides what happens when " + eventWords[lockPoint(p.ev)]
		}
	}
	return ""
}

// Clean checks a profile's call handling before it's saved.
func (c *CallHandlingOverride) Clean() error {
	if c.RingTimeout != nil && (*c.RingTimeout < 5 || *c.RingTimeout > 300) {
		return fmt.Errorf("ring for 5 to 300 seconds")
	}
	var out []RuleEvent
	for _, ev := range HandlingEvents { // in the list's order, once each
		if slices.Contains(c.Locked, ev) {
			out = append(out, ev)
		}
	}
	for _, ev := range c.Locked {
		if !slices.Contains(HandlingEvents, ev) {
			return fmt.Errorf("%q isn't a point of a call: use %s", ev, strings.Join(eventNames(), ", "))
		}
	}
	c.Locked = out
	return nil
}

func eventNames() []string {
	var out []string
	for _, ev := range HandlingEvents {
		out = append(out, string(ev))
	}
	return out
}
