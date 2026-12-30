package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// An extension's call handling as one ordered list. Each row says when it
// applies, for which calls, and what to do, step by step. Call control runs
// this list and nothing else, and the call map draws it.
//
// Rules are rows as they are stored. Forwarding, follow me and the no-answer
// action are rows made from their own fields each time, so star codes, the
// portal and the API change the list by changing those.
//
// The order at each point of a call: the extension's rules, its own
// settings, its profile's rules, its no-answer action, the tenant's
// default, and what is built in. The first row that applies and can act
// decides. Where the profile has a lock, the extension's own rows are left
// out (call_locks.go).

// RuleActionSteps is a rule that runs its Steps. The other actions are kept
// for rules saved before there were steps.
const RuleActionSteps = "steps"

// What a step does.
const (
	StepDoRing      = "ring"      // the extension's own phones and apps
	StepDoNumbers   = "numbers"   // other numbers
	StepDoSend      = "send"      // on to another number: an extension, queue, menu…
	StepDoVoicemail = "voicemail" // To's mailbox, or the extension's own
	StepDoRefuse    = "refuse"    // the caller hears busy, declined or unavailable
	StepDoEnd       = "end"       // hang up
)

// Kinds of device a ring step can be limited to.
const (
	DeviceDesk      = "desk_phone"
	DeviceSoftphone = "softphone"
	DeviceMobile    = "mobile"
	// DeviceNone is an old rule with nothing chosen: it can't ring.
	DeviceNone = "none"
)

// HandlingStep is one thing a row does. If nobody takes the call there,
// the next step follows.
type HandlingStep struct {
	Do string `json:"do"`
	// To is where to send the call, or whose mailbox.
	To string `json:"to,omitempty"`
	// Timeout is how long to ring, in seconds. 0 means the usual time.
	Timeout int `json:"timeout,omitempty"`
	// Devices limits a ring step to kinds of device. Empty means all.
	Devices []string `json:"devices,omitempty"`
	// Numbers to ring: a numbers step's, or those a ring step adds.
	Numbers FollowMeTargets `json:"numbers,omitempty"`
	// InTurn rings Numbers one after another instead of together.
	InTurn bool `json:"in_turn,omitempty"`
	// Reason is what a refused caller hears: busy, declined or unavailable.
	Reason string `json:"reason,omitempty"`
	// Greeting is what callers hear before the beep, when it isn't the
	// mailbox's own (call_greeting.go).
	Greeting string `json:"greeting,omitempty"`
	// GreetingName is it in words. It's worked out, not stored.
	GreetingName string `json:"greeting_name,omitempty"`
}

// Last reports whether a step always ends the row.
func (s HandlingStep) Last() bool {
	return s.Do == StepDoVoicemail || s.Do == StepDoRefuse || s.Do == StepDoEnd
}

// HandlingSteps is a rule's steps, stored as JSON.
type HandlingSteps []HandlingStep

func (s HandlingSteps) Value() (driver.Value, error) {
	if s == nil {
		s = HandlingSteps{}
	}
	return json.Marshal(s)
}

func (s *HandlingSteps) Scan(value interface{}) error {
	*s = nil
	if value == nil {
		return nil
	}
	b, err := jsonBytes(value)
	if err != nil || len(b) == 0 {
		return err
	}
	return json.Unmarshal(b, s)
}

// handlingStepsMax is the most steps a row may have.
const handlingStepsMax = 10

// Clean checks steps before they are saved, for a rule with these events.
func (s HandlingSteps) Clean(events CallHandlingEvents) (HandlingSteps, error) {
	if len(s) == 0 {
		return nil, fmt.Errorf("choose at least one thing to do")
	}
	if len(s) > handlingStepsMax {
		return nil, fmt.Errorf("a rule can have at most %d steps", handlingStepsMax)
	}
	out := make(HandlingSteps, 0, len(s))
	for i, x := range s {
		n := i + 1
		x.To = strings.TrimSpace(x.To)
		if x.Timeout != 0 && (x.Timeout < 5 || x.Timeout > 300) {
			return nil, fmt.Errorf("step %d: ring for 5–300 seconds", n)
		}
		if x.Do != StepDoRing && x.Do != StepDoNumbers && len(x.Numbers) > 0 {
			return nil, fmt.Errorf("step %d: only ringing takes a list of numbers", n)
		}
		x.Greeting, x.GreetingName = strings.TrimSpace(x.Greeting), ""
		if kind, _ := GreetingRef(x.Greeting); x.Greeting != "" && (x.Do != StepDoVoicemail || kind == "" && x.Greeting != GreetingStandard) {
			return nil, fmt.Errorf("step %d: that isn't a voicemail greeting", n)
		}
		var err error
		if x.Numbers, err = x.Numbers.Clean(); err != nil {
			return nil, fmt.Errorf("step %d: %w", n, err)
		}
		switch x.Do {
		case StepDoRing:
			if events.OnPhone || events.NoAnswer || events.Unavailable || events.Offline || events.DND {
				return nil, fmt.Errorf("step %d: the extension's own phones can only ring when a call comes in", n)
			}
			for _, d := range x.Devices {
				if d != DeviceDesk && d != DeviceSoftphone && d != DeviceMobile {
					return nil, fmt.Errorf("step %d: %q isn't a kind of device", n, d)
				}
			}
			if len(x.Devices) > 0 && len(x.Numbers) > 0 {
				return nil, fmt.Errorf("step %d: ring some devices, or every device with other numbers", n)
			}
		case StepDoNumbers:
			if len(x.Numbers) == 0 {
				return nil, fmt.Errorf("step %d: add a number to ring", n)
			}
		case StepDoSend:
			if !diallable.MatchString(x.To) {
				return nil, fmt.Errorf("step %d: choose where to send the call", n)
			}
		case StepDoVoicemail:
			if x.To != "" && !diallable.MatchString(x.To) {
				return nil, fmt.Errorf("step %d: %q isn't a mailbox", n, x.To)
			}
		case StepDoRefuse:
			if x.Reason != "" && x.Reason != "busy" && x.Reason != "declined" && x.Reason != "unavailable" {
				return nil, fmt.Errorf("step %d: a refused caller hears busy, declined or unavailable", n)
			}
		case StepDoEnd:
		default:
			return nil, fmt.Errorf("step %d: %q isn't something a rule can do", n, x.Do)
		}
		if x.Last() && x.Do != StepDoVoicemail && n < len(s) {
			return nil, fmt.Errorf("step %d ends the call, so nothing can follow it", n)
		}
		out = append(out, x)
	}
	return out, nil
}

// Summary describes steps: "ring 1002, then voicemail".
func (s HandlingSteps) Summary() string {
	var parts []string
	for _, x := range s {
		p := ""
		var nums []string
		for _, t := range x.Numbers {
			nums = append(nums, t.Number)
		}
		list := strings.Join(nums, ", ")
		switch x.Do {
		case StepDoRing:
			p = "ring the phones and apps"
			if len(x.Devices) > 0 {
				p = "ring only some devices"
			}
			if list != "" {
				p += " and " + list
			}
		case StepDoNumbers:
			p = "ring " + list
		case StepDoSend:
			p = "send to " + x.To
		case StepDoVoicemail:
			if p = "voicemail"; x.To != "" {
				p += " of " + x.To
			}
		case StepDoRefuse:
			p = "refuse"
		case StepDoEnd:
			if len(parts) > 0 {
				continue
			}
			p = "end the call"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", then ")
}

// FirstTo is where the first step sends the call, or "".
func (s HandlingSteps) FirstTo() string {
	if len(s) == 0 {
		return ""
	}
	return s[0].To
}

// StepsOf is what a rule does, as steps. A rule saved before there were
// steps goes to voicemail, then ends, once it has sent the call somewhere.
func (r *CallHandlingRule) StepsOf() HandlingSteps {
	p := r.ActionParams
	switch r.ActionType {
	case RuleActionSteps:
		return r.Steps
	case RuleActionForward:
		return sendThenVoicemail(r.ActionTarget, p.RingTimeout)
	case RuleActionVoicemail:
		return HandlingSteps{{Do: StepDoVoicemail, To: r.ActionTarget}}
	case RuleActionReject:
		return HandlingSteps{{Do: StepDoRefuse, Reason: p.RejectReason}}
	case RuleActionFindMe:
		step := HandlingStep{Do: StepDoNumbers, InTurn: p.FindMeMode == "sequential"}
		for _, n := range p.FindMeNumbers {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			t := FollowMeTarget{Number: n}
			if step.InTurn && p.FindMeDelay > 0 {
				t.Timeout = p.FindMeDelay
			}
			step.Numbers = append(step.Numbers, t)
		}
		return HandlingSteps{step, {Do: StepDoVoicemail}, {Do: StepDoEnd}}
	case RuleActionRingDevices:
		step := HandlingStep{Do: StepDoRing}
		if p.RingDevices.DeskPhone {
			step.Devices = append(step.Devices, DeviceDesk)
		}
		if p.RingDevices.Softphone {
			step.Devices = append(step.Devices, DeviceSoftphone)
		}
		if p.RingDevices.Mobile {
			step.Devices = append(step.Devices, DeviceMobile)
		}
		if step.Devices == nil {
			step.Devices = []string{DeviceNone}
		}
		return HandlingSteps{step}
	}
	return HandlingSteps{}
}

func sendThenVoicemail(to string, timeout int) HandlingSteps {
	return HandlingSteps{{Do: StepDoSend, To: to, Timeout: timeout}, {Do: StepDoVoicemail}, {Do: StepDoEnd}}
}

// Where a row comes from.
const (
	FromExtension = "extension"
	FromProfile   = "profile"
	FromTenant    = "tenant"
	FromBuiltIn   = "built_in"
)

// What a row is made from.
const (
	SourceRule       = "rule"
	SourceForwardAll = "forward_all"
	SourceFollowMe   = "follow_me"
	SourceForward    = "forward" // busy, no answer or offline
	SourceNoAnswer   = "no_answer_action"
	SourceDefault    = "default"
)

// HandlingRow is one row of an extension's call handling.
type HandlingRow struct {
	When       RuleEvent              `json:"when"`
	From       string                 `json:"from"`
	Source     string                 `json:"source"`
	RuleID     uint                   `json:"rule_id,omitempty"`
	Name       string                 `json:"name,omitempty"`
	Conditions CallHandlingConditions `json:"conditions,omitempty"`
	Steps      HandlingSteps          `json:"steps"`
	// Summary says what the steps do, in words.
	Summary string `json:"summary"`

	db       *gorm.DB
	tenantID uint
	ext      *Extension
	// set joins rules without steps: once one of them applies but can't
	// act, the others aren't tried. That is how they have always worked.
	set string
}

// Applies reports whether the row is for this call.
func (r *HandlingRow) Applies(call RuleCall, holidays HolidayLookup) bool {
	return r.unmet(call, holidays) == nil
}

// WhyNot is the first condition the call doesn't meet, in words, or "".
func (r *HandlingRow) WhyNot(call RuleCall, holidays HolidayLookup) string {
	if c := r.unmet(call, holidays); c != nil {
		return c.Describe(r.db, r.tenantID)
	}
	return ""
}

func (r *HandlingRow) unmet(call RuleCall, holidays HolidayLookup) *CallHandlingCondition {
	for i := range r.Conditions {
		c := &r.Conditions[i]
		ok := false
		switch c.Type {
		case CondTimeCondition, CondNumberList:
			ok = c.matchesSaved(r.db, call, r.tenantID)
		case CondContact, CondAvailability:
			ok = c.matchesPerson(r.db, call, r.tenantID, r.ext)
		default:
			ok = c.Matches(call, r.tenantID, holidays)
		}
		if !ok {
			return c
		}
	}
	return nil
}

// Set names the rows that are skipped once this one can't act, or "".
func (r *HandlingRow) Set() string { return r.set }

// HandlingEvents are the points of a call, in the order a list shows them.
var HandlingEvents = []RuleEvent{RuleAnyCall, RuleOnPhone, RuleNoAnswer, RuleOffline, RuleDND}

// CallHandling is an extension's list.
type CallHandling struct {
	db    *gorm.DB
	ext   *Extension
	rules ExtensionRules
	locks CallLocks
}

// LoadCallHandling loads what an extension's list is made from.
func LoadCallHandling(db *gorm.DB, ext *Extension) *CallHandling {
	l := CallLocksOf(db, ext)
	return &CallHandling{db: db, ext: l.apply(ext), rules: LoadExtensionRules(db, ext), locks: l}
}

// Locks is what the extension's profile decides for it.
func (h *CallHandling) Locks() CallLocks { return h.locks }

// Rows are the list's rows at one point of a call, in order.
func (h *CallHandling) Rows(when RuleEvent) []HandlingRow {
	e := h.ext
	var rows []HandlingRow
	add := func(from, source string, steps HandlingSteps) {
		rows = append(rows, HandlingRow{When: when, From: from, Source: source, Steps: steps, Summary: steps.Summary(), db: h.db, tenantID: e.TenantID, ext: h.ext})
	}
	rules := func(from string, list []CallHandlingRule) {
		for i := range list {
			r := &list[i]
			if !r.Enabled || !r.Events.Has(when) || (r.ActionType == RuleActionRingDevices && when != RuleAnyCall) {
				continue
			}
			row := HandlingRow{When: when, From: from, Source: SourceRule, RuleID: r.ID, Name: r.Name,
				Conditions: r.Conditions, Steps: r.StepsOf(), Summary: RuleSummary(r), db: h.db, tenantID: r.TenantID, ext: h.ext}
			if r.ActionType != RuleActionSteps {
				row.set = from
			}
			rows = append(rows, row)
		}
	}

	if !h.locks.Events[when] {
		rules(FromExtension, h.rules.Own)
	}
	switch when {
	case RuleAnyCall:
		if e.ForwardAllEnabled && e.ForwardAllDestination != "" {
			add(FromExtension, SourceForwardAll, sendThenVoicemail(e.ForwardAllDestination, 0))
		}
		if list := e.FollowMeList(); e.FollowMeEnabled && len(list) > 0 {
			add(FromExtension, SourceFollowMe, HandlingSteps{{Do: StepDoRing, Numbers: list}})
		}
		rules(FromProfile, h.rules.Profile)
		add(FromBuiltIn, SourceDefault, HandlingSteps{{Do: StepDoRing}})

	case RuleDND:
		rules(FromProfile, h.rules.Profile)
		add(FromBuiltIn, SourceDefault, HandlingSteps{{Do: StepDoVoicemail}})
		add(FromBuiltIn, SourceDefault, HandlingSteps{{Do: StepDoRefuse, Reason: "busy"}})

	default:
		fwd := when
		if fwd == RuleOffline {
			fwd = RuleUnavailable // what forwarding calls it
		}
		if to, _ := e.OwnForward(fwd); to != "" {
			add(FromExtension, SourceForward, sendThenVoicemail(to, 0))
		}
		rules(FromProfile, h.rules.Profile)
		if when == RuleNoAnswer {
			switch e.NoAnswerAction {
			case "hangup":
				add(FromExtension, SourceNoAnswer, HandlingSteps{{Do: StepDoEnd}})
			case "forward", "queue":
				if e.NoAnswerForwardTo != "" {
					add(FromExtension, SourceNoAnswer, sendThenVoicemail(e.NoAnswerForwardTo, 0))
				}
			}
		}
		if to := DefaultForward(h.db, e, fwd); to != "" {
			add(FromTenant, SourceDefault, sendThenVoicemail(to, 0))
		}
		add(FromBuiltIn, SourceDefault, HandlingSteps{{Do: StepDoVoicemail}})
	}
	return rows
}
