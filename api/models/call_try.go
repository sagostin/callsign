package models

import "gorm.io/gorm"

// "Try a call": which rows of an extension's call handling a call would
// take, and why. It follows the same list as call control and the same
// permissions, and TestTryMatchesCalls checks the two against each other.

// TriedStep is what became of one step of a row.
type TriedStep struct {
	HandlingStep
	Did bool   `json:"did"`
	Why string `json:"why,omitempty"` // why it couldn't be done
}

// TriedRow is a row that was looked at, up to the one that took the call.
type TriedRow struct {
	HandlingRow
	Runs  bool        `json:"runs"`
	Why   string      `json:"why,omitempty"` // why it didn't take the call
	Tried []TriedStep `json:"tried"`
}

// TriedStage is one point of the call.
type TriedStage struct {
	When RuleEvent  `json:"when"`
	Rows []TriedRow `json:"rows"`
}

// How a tried call goes at the extension's own phones.
const TryAnswered = "answered"

// TryCall follows a call through the list. goes is what happens when the
// extension's phones are rung: TryAnswered, or the event that follows.
// Elsewhere nobody answers, so every step shows. from is the caller's own
// extension, if they have one.
func TryCall(db *gorm.DB, ext *Extension, call RuleCall, from string, goes RuleEvent) []TriedStage {
	line := call.Line
	call.Line = func(e *Extension) (signedIn, onCall, ok bool) {
		if e.ID == ext.ID { // its own phones go as asked
			return goes != RuleOffline, goes == RuleOnPhone, true
		}
		if line == nil {
			return false, false, false
		}
		return line(e)
	}
	if goes == RuleDND && !ext.DoNotDisturb {
		on := *ext
		on.DoNotDisturb, ext = true, &on
	}
	t := &trier{db: db, ext: ext, call: call, from: from, goes: goes, list: LoadCallHandling(db, ext), holidays: DBHolidays(db)}
	if goes == RuleDND || ext.DoNotDisturb {
		s, _ := t.stage(RuleDND)
		return []TriedStage{s}
	}
	s, next := t.stage(RuleAnyCall)
	out := []TriedStage{s}
	if next != "" {
		s, _ = t.stage(next)
		out = append(out, s)
	}
	return out
}

type trier struct {
	db       *gorm.DB
	ext      *Extension
	call     RuleCall
	from     string
	goes     RuleEvent
	list     *CallHandling
	holidays HolidayLookup
}

func (t *trier) stage(when RuleEvent) (TriedStage, RuleEvent) {
	st := TriedStage{When: when, Rows: []TriedRow{}}
	skip := map[string]bool{}
	for _, row := range t.list.Rows(when) {
		r := TriedRow{HandlingRow: row, Tried: []TriedStep{}}
		var next RuleEvent
		switch why := row.WhyNot(t.call, t.holidays); {
		case row.Set() != "" && skip[row.Set()]:
			r.Why = "an earlier rule was for this call"
		case why != "":
			r.Why = "only if " + why
		case row.From == FromTenant && row.Steps.FirstTo() == t.from && t.from != "":
			r.Why = "it would send the call back to the caller"
		default:
			r.Runs, next = t.run(&r)
			if !r.Runs {
				r.Why = "it couldn't be done"
				if row.Set() != "" {
					skip[row.Set()] = true
				}
			}
		}
		st.Rows = append(st.Rows, r)
		if r.Runs {
			return st, next
		}
	}
	return st, ""
}

// run does a row's steps as call control's runRow does.
func (t *trier) run(r *TriedRow) (acted bool, next RuleEvent) {
	couldNot := false
	for _, step := range r.Steps {
		if step.Last() && couldNot && !acted {
			return false, ""
		}
		why := t.cannot(r.When, &step)
		if step.Do != StepDoEnd || !acted {
			r.Tried = append(r.Tried, TriedStep{HandlingStep: HandlingSteps{step}.NameGreetings(t.db, t.ext.TenantID, t.ext)[0], Did: why == "", Why: why})
		}
		if why != "" {
			couldNot = true
			continue
		}
		if step.Last() {
			return true, ""
		}
		acted, next = true, RuleNoAnswer
		if step.Do == StepDoRing {
			if next = t.goes; t.goes == TryAnswered {
				return true, ""
			}
		}
	}
	return acted, next
}

// cannot says why a step can't be done, or "".
func (t *trier) cannot(when RuleEvent, s *HandlingStep) string {
	switch s.Do {
	case StepDoRing:
		switch {
		case when != RuleAnyCall:
			return "the extension's own phones only ring when a call comes in"
		case len(s.Devices) > 0:
			if users, _ := DeviceUsers(t.db, t.ext, s.Devices); len(users) == 0 {
				return "the extension has none of these devices"
			}
		case len(s.Numbers) > 0:
			return t.noneRing(s.Numbers, true)
		}
	case StepDoNumbers:
		return t.noneRing(s.Numbers, false)
	case StepDoSend:
		return t.cannotSend(t.ext, s.To, 1)
	case StepDoVoicemail:
		if !ModuleEnabled(t.db, t.ext.TenantID, ModuleVoicemail) {
			return "voicemail is turned off for this tenant"
		}
		if s.To == "" || s.To == t.ext.Extension {
			if on, _ := VoicemailOn(t.db, t.ext); !on {
				return "this extension's voicemail is off"
			}
		}
	}
	return ""
}

// noneRing says why none of a step's numbers can ring, "" if one can. Follow
// me picks its routes itself, so one without a route is left out.
func (t *trier) noneRing(list FollowMeTargets, followMe bool) string {
	why := "there are no numbers to ring"
	for _, n := range list {
		if followMe && n.Number == t.ext.Extension {
			continue
		}
		w := ""
		if ExtensionDisplayName(t.db, t.ext.TenantID, n.Number) == "" && outsideNumberRE.MatchString(n.Number) {
			w = t.cannotCall(t.ext, n.Number, followMe)
		}
		if w == "" {
			return ""
		}
		why = w
	}
	return why
}

func (t *trier) cannotSend(owner *Extension, to string, depth int) string {
	if to == "" {
		return "it doesn't say where to send the call"
	}
	if depth > 3 {
		return "there are more than 3 forwards in a row"
	}
	var e Extension
	t.db.Where("tenant_id = ? AND extension = ? AND enabled = ?", t.ext.TenantID, to, true).Limit(1).Find(&e)
	switch {
	case e.ID != 0 && WithLocks(t.db, &e).ForwardAllEnabled && e.ForwardAllDestination != "" && e.ID != owner.ID:
		return t.cannotSend(&e, e.ForwardAllDestination, depth+1)
	case e.ID == 0 && outsideNumberRE.MatchString(to):
		return t.cannotCall(owner, to, true)
	}
	return ""
}

// cannotCall says why owner can't send a call outside to number, or "".
func (t *trier) cannotCall(owner *Extension, number string, route bool) string {
	p := EffectivePermissionsOf(t.db, owner)
	if !p.ForwardOutside {
		return "extension " + owner.Extension + "'s profile doesn't let calls be forwarded outside"
	}
	if NumberBarred(p.TollAllow, number, TenantCountry(t.db, owner.TenantID)) {
		return "extension " + owner.Extension + " isn't allowed to call " + number
	}
	if route {
		if _, err := PickRoute(t.db, owner.TenantID, RouteCall{Number: number, TollAllow: p.TollAllow, Tags: p.Tags, At: t.call.At}); err != nil {
			return "no route takes extension " + owner.Extension + "'s calls to " + number
		}
	}
	return ""
}

// DeviceUsers are the sign-ins of an extension's devices of some kinds, and
// WakeLegs for those kinds.
func DeviceUsers(db *gorm.DB, ext *Extension, kinds []string) (users, wakes []string) {
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	if want[DeviceDesk] {
		users = append(users, ext.Extension)
	}
	eps, _ := ExtensionEndpoints(db, ext)
	for _, e := range eps {
		if e.RegistrationUser == "" {
			continue
		}
		switch {
		case e.Kind == EndpointKindDesk && want[DeviceDesk],
			e.Kind == EndpointKindSoftphone && want[DeviceSoftphone],
			e.Kind == EndpointKindMobile && want[DeviceMobile]:
			users = append(users, e.RegistrationUser)
			wakes = append(wakes, WakeLegs([]Endpoint{e})...)
		}
	}
	return users, wakes
}
