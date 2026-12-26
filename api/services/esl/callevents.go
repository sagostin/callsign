package esl

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/events"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Live call events (call.started, call.ringing, call.answered, call.held,
// call.resumed, call.ended) are raised from FreeSWITCH's channel events.
// A call is every leg that shares the first leg's id, which FreeSWITCH
// puts on each leg as Channel-Call-UUID, so receivers see one call_id and
// never reason about legs.
//
// The tenant isn't always known when a call starts: a call placed through
// a transfer or an API originate only gets its domain once the dialplan
// runs, which can be after the extensions start ringing. Events are held
// until the tenant is known and then raised in order; a call whose tenant
// never becomes known raises nothing.

// channelEvents are the FreeSWITCH events the tracker reads.
var channelEvents = []string{"CHANNEL_CREATE", "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA", "CHANNEL_ANSWER",
	"CHANNEL_HOLD", "CHANNEL_UNHOLD", "CHANNEL_HANGUP_COMPLETE"}

// legEvent is what the tracker needs from one channel event.
type legEvent struct {
	Name, CallID, LegID string
	Loopback            bool
	Domain              string
	TenantID            uint
	CallerNumber        string // Caller-Caller-Id-Number
	CallerName          string
	Destination         string // Caller-Destination-Number
	Extension           string // the extension this leg is: linked_extension, the registered user, or the dialled user
	DialedUser          string // set on a leg that rings an extension
	CallDirection       string // the call_direction variable, when the dialplan set it
	TransferTo          string // on a leg that transferred its call away: "blind:1002"
	ReplacedBy          string // on a leg that transferred its call to someone it had called: their leg
	ConsultLeg          string // on the same leg: the transferrer's own leg of that second call
	Disposition         string // the transfer_disposition variable
	HangupCause         string
	At                  time.Time
}

func legEventOf(ev *eventsocket.Event) legEvent {
	e := legEvent{
		Name:          ev.Get("Event-Name"),
		LegID:         ev.Get("Unique-Id"),
		CallID:        ev.Get("Channel-Call-Uuid"),
		Loopback:      strings.HasPrefix(ev.Get("Channel-Name"), "loopback/"),
		Domain:        ev.Get("Variable_domain_name"),
		CallerNumber:  ev.Get("Caller-Caller-Id-Number"),
		CallerName:    ev.Get("Caller-Caller-Id-Name"),
		Destination:   ev.Get("Caller-Destination-Number"),
		DialedUser:    ev.Get("Variable_dialed_user"),
		CallDirection: ev.Get("Variable_call_direction"),
		HangupCause:   ev.Get("Hangup-Cause"),
		TransferTo:    transferOf(ev),
		ConsultLeg:    ev.Get("Variable_refer_uuid"),
		Disposition:   ev.Get("Variable_transfer_disposition"),
		At:            parseEventTimestamp(ev),
	}
	if leg, ok := strings.CutPrefix(ev.Get("Variable_transfer_to"), "att:"); ok {
		e.ReplacedBy = leg
	}
	if e.CallID == "" {
		e.CallID = e.LegID
	}
	if e.Domain == "" {
		e.Domain = ev.Get("Variable_dialed_domain")
	}
	if id, err := strconv.ParseUint(ev.Get("Variable_tenant_id"), 10, 32); err == nil {
		e.TenantID = uint(id)
	}
	switch {
	case ev.Get("Variable_linked_extension") != "":
		e.Extension = ev.Get("Variable_linked_extension")
	case e.DialedUser != "":
		e.Extension = e.DialedUser
	case ev.Get("Variable_user_name") != "" && ev.Get("Variable_user_name") == ev.Get("Variable_sip_from_user"):
		e.Extension = ev.Get("Variable_user_name")
	}
	return e
}

// transferOf is where a leg sent its call: with the code that asks first
// (models.InCallTransferVar), else with the phone's own transfer key, the
// other code or the API.
func transferOf(ev *eventsocket.Event) string {
	if v := ev.Get("Variable_" + models.InCallTransferVar); v != "" {
		return v
	}
	return ev.Get("Variable_transfer_destination")
}

// trackedCall is what the tracker knows of a live call.
type trackedCall struct {
	id       string
	tenantID uint
	first    legEvent // the call's first leg, as first seen
	legs     map[string]bool
	started  time.Time
	answered *time.Time
	answers  map[string]bool // legs that have answered (a leg's "system" answer is "")
	ringing  map[string]bool
	callers  map[string]string // who's on a caller's leg; see apply
	cause    string            // the first leg's hangup cause
	pending  []legEvent
	raised   bool // call.started has been raised
	sos      bool // the emergency alert has been raised
	data     callData
	lastSeen time.Time
}

// callData is what every call event carries.
type callData struct {
	CallID    string `json:"call_id"`
	Direction string `json:"direction"` // inbound, outbound or internal
	From      string `json:"from"`
	FromName  string `json:"from_name,omitempty"`
	To        string `json:"to"`
	Extension string `json:"extension,omitempty"` // the tenant's extension the call is about
	DID       string `json:"did,omitempty"`       // the number dialled, for inbound calls
	internal  bool
}

// consult is the second call of an attended transfer, as the transfer
// reports it.
type consult struct {
	callID   string
	tenantID uint
	party    string // who the transferrer was talking to
	at       time.Time
}

// callTracker turns channel events into call events.
type callTracker struct {
	db      *gorm.DB
	publish func(tenantID uint, typ string, data interface{}, opt events.Options)
	// emergency is told of a call to an emergency number, once per call.
	emergency func(tenantID uint, callID, number, from string, at time.Time)
	in        chan legEvent
	mu        sync.Mutex
	calls     map[string]*trackedCall
	legs      map[string]string // the call each live leg belongs to
	// consults holds second calls whose transferrer has just left them, by
	// the transferrer's leg. The second call can end before the first one
	// reports the transfer.
	consults map[string]consult
	domains  map[string]uint // tenant ids by domain, for the tracker's life
}

func newCallTracker(db *gorm.DB) *callTracker {
	t := &callTracker{db: db, in: make(chan legEvent, 2048), calls: map[string]*trackedCall{}, legs: map[string]string{}, consults: map[string]consult{}, domains: map[string]uint{}}
	t.publish = func(tenantID uint, typ string, data interface{}, opt events.Options) {
		events.Publish(db, tenantID, typ, data, opt)
	}
	return t
}

// startCallEvents raises call events from this manager's channel events.
// Work is done off the event loop, which other modules share.
func (m *Manager) startCallEvents() {
	t := newCallTracker(m.DB)
	t.emergency = func(tenantID uint, callID, number, from string, at time.Time) {
		if m.OnEmergency != nil {
			go m.OnEmergency(tenantID, callID, number, from, at)
		}
	}
	for _, name := range channelEvents {
		m.Processor.On(name, func(ev *eventsocket.Event, _ *CallSession) {
			select {
			case t.in <- legEventOf(ev):
			default:
				log.Warn("Call events: too many channel events waiting; one was dropped")
			}
		})
	}
	go func() {
		sweep := time.NewTicker(10 * time.Minute)
		defer sweep.Stop()
		for {
			select {
			case e := <-t.in:
				t.handle(e)
			case now := <-sweep.C:
				t.sweep(now)
			}
		}
	}()
}

// handle takes one channel event.
func (t *callTracker) handle(e legEvent) {
	if e.CallID == "" || e.LegID == "" {
		return
	}
	log.WithFields(log.Fields{"event": e.Name, "call": e.CallID, "leg": e.LegID, "domain": e.Domain, "transfer": e.TransferTo}).Debug("Call events: channel event")
	t.mu.Lock()
	defer t.mu.Unlock()
	// A leg stays in the call it was first seen in. FreeSWITCH can give a
	// leg a call id of its own later: a phone that transfers its call
	// away hangs up under its own id, sometimes.
	if id, ok := t.legs[e.LegID]; ok {
		e.CallID = id
	} else if id, ok := t.legs[e.CallID]; ok && t.calls[e.CallID] == nil {
		// So a leg placed under such an id belongs to that call too.
		e.CallID = id
	}
	c := t.calls[e.CallID]
	if c == nil {
		if e.Name == "CHANNEL_HANGUP_COMPLETE" {
			return // a leg of a call that started before the tracker did
		}
		c = &trackedCall{id: e.CallID, legs: map[string]bool{}, answers: map[string]bool{}, ringing: map[string]bool{}, callers: map[string]string{}, started: e.At}
		t.calls[e.CallID] = c
	}
	c.lastSeen = time.Now()
	if e.LegID == e.CallID && c.first.LegID == "" {
		c.first = e
	}
	if e.Name != "CHANNEL_HANGUP_COMPLETE" {
		c.legs[e.LegID] = true
		t.legs[e.LegID] = c.id
	}
	if c.tenantID == 0 {
		c.tenantID = t.tenantOf(e)
	}
	if c.tenantID == 0 {
		// Hold it until the tenant is known.
		c.pending = append(c.pending, e)
	} else {
		if !c.raised {
			t.raiseStarted(c, e)
		}
		for _, p := range c.pending {
			t.apply(c, p)
		}
		c.pending = nil
		t.apply(c, e)
	}
	if e.Name == "CHANNEL_HANGUP_COMPLETE" {
		if e.Disposition == "replaced" && c.raised {
			t.consults[e.LegID] = c.consultOf(e.LegID)
		}
		if e.LegID == c.id {
			c.cause = e.HangupCause
		}
		delete(c.legs, e.LegID)
		delete(t.legs, e.LegID)
		if len(c.legs) == 0 {
			if c.raised {
				t.raiseEnded(c, e.At)
			}
			delete(t.calls, c.id)
		}
	}
}

// tenantOf finds the tenant a channel event belongs to.
func (t *callTracker) tenantOf(e legEvent) uint {
	if e.TenantID != 0 {
		return e.TenantID
	}
	d := strings.ToLower(strings.TrimSpace(e.Domain))
	if d == "" {
		return 0
	}
	if id, ok := t.domains[d]; ok {
		return id
	}
	var tenant models.Tenant
	if t.db.Select("id").Where("LOWER(domain) = ?", d).First(&tenant).Error != nil {
		return 0
	}
	t.domains[d] = tenant.ID
	return tenant.ID
}

// isExtension reports whether n is one of the tenant's extensions.
func (t *callTracker) isExtension(tenantID uint, n string) bool {
	if n == "" {
		return false
	}
	var count int64
	t.db.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, n).Count(&count)
	return count > 0
}

// raiseStarted works out who's calling whom and raises call.started.
func (t *callTracker) raiseStarted(c *trackedCall, e legEvent) {
	// The call's first leg, as first seen; the dialplan may set the call's
	// direction on a later event than that.
	first := c.first
	if first.LegID == "" {
		first = e
		if len(c.pending) > 0 {
			first = c.pending[0]
		}
	}
	direction := first.CallDirection
	for _, p := range append(append([]legEvent{}, c.pending...), e) {
		if direction == "" {
			direction = p.CallDirection
		}
	}
	d := callData{CallID: c.id, From: first.CallerNumber, FromName: first.CallerName, To: first.Destination}
	if first.Extension != "" && first.DialedUser == "" {
		// A phone or app signed in as an extension: its caller ID is its
		// login (web_1001_...), so name it as its extension.
		d.From = first.Extension
		var ext models.Extension
		if t.db.Select("effective_caller_id_name").Where("tenant_id = ? AND extension = ?", c.tenantID, d.From).First(&ext).Error == nil &&
			ext.EffectiveCallerIDName != "" {
			d.FromName = ext.EffectiveCallerIDName
		} else if d.FromName == first.CallerNumber {
			d.FromName = ""
		}
	}
	if d.FromName == d.From {
		d.FromName = ""
	}
	fromExt := t.isExtension(c.tenantID, d.From)
	switch {
	case direction == "inbound":
		d.Direction = "inbound"
	case direction == "outbound":
		d.Direction = "outbound"
	case fromExt && t.isExtension(c.tenantID, d.To):
		d.Direction = "internal"
	case fromExt:
		d.Direction = "outbound"
	default:
		d.Direction = "inbound"
	}
	switch d.Direction {
	case "inbound":
		d.DID = d.To
		if t.isExtension(c.tenantID, d.To) {
			d.Extension, d.DID = d.To, ""
		}
	default:
		d.Extension = d.From
	}
	d.internal = d.Direction == "internal"
	c.data = d
	c.callers[c.id] = d.From
	if first.DialedUser != "" {
		// A queue rings its agent as a call of its own: that leg is the
		// agent's, not the caller's.
		c.callers[c.id] = first.DialedUser
	}
	c.raised = true
	t.raise(c, events.CallStarted, nil)
}

// apply raises what one channel event means for a call that's been
// started.
func (t *callTracker) apply(c *trackedCall, e legEvent) {
	t.checkEmergency(c, e)
	bLeg := e.LegID != c.id
	// Once a call connects, FreeSWITCH copies dialed_user (who was called)
	// onto the caller's leg, so that leg goes by who placed the call.
	who := c.callers[e.LegID]
	if who == "" {
		who = e.Extension
	}
	if who == "" {
		who = e.CallerNumber
	}
	switch e.Name {
	case "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA":
		// The first leg's own progress is ringback played to the caller.
		if !bLeg || e.Loopback || c.ringing[e.LegID] {
			return
		}
		c.ringing[e.LegID] = true
		extra := map[string]interface{}{}
		if e.DialedUser != "" {
			extra["ringing_extension"] = e.DialedUser
		} else {
			extra["ringing_number"] = e.Destination
		}
		t.raise(c, events.CallRinging, extra)
	case "CHANNEL_ANSWER":
		if bLeg && e.Loopback {
			return
		}
		at := e.At
		if bLeg {
			if c.answers[e.LegID] {
				return
			}
			c.answers[e.LegID] = true
			if c.answered == nil {
				c.answered = &at
			}
			extra := map[string]interface{}{}
			if e.DialedUser != "" {
				extra["answered_by"], extra["answered_extension"] = "extension", e.DialedUser
			} else {
				extra["answered_by"], extra["answered_number"] = "external", e.Destination
			}
			t.raise(c, events.CallAnswered, extra)
			return
		}
		// The first leg answering before anyone it rang did: the phone
		// system answered (voicemail, an IVR, a queue). When an extension
		// answers, its leg answers first, then FreeSWITCH answers the
		// caller's.
		if c.answered != nil {
			return
		}
		c.answered = &at
		t.raise(c, events.CallAnswered, map[string]interface{}{"answered_by": "system"})
	case "CHANNEL_HANGUP_COMPLETE":
		// A phone that transfers its call (a SIP REFER) leaves it, with
		// where it sent the call. The rest of the call carries on: the
		// target ringing and answering are the call's next events.
		if e.TransferTo == "" {
			if e.ReplacedBy != "" || (e.ConsultLeg != "" && e.Disposition == "recv_replace") {
				t.attendedTransfer(c, e, who)
			}
			return
		}
		kind, to, ok := strings.Cut(e.TransferTo, ":")
		if !ok {
			kind, to = "blind", e.TransferTo
		}
		t.raise(c, events.CallTransferred, map[string]interface{}{"transferred_by": who, "transfer_to": transferTarget(to), "transfer_type": kind})
	case "CHANNEL_HOLD", "CHANNEL_UNHOLD":
		typ := events.CallHeld
		if e.Name == "CHANNEL_UNHOLD" {
			typ = events.CallResumed
		}
		t.raise(c, typ, map[string]interface{}{"held_by": who})
	}
}

// consultOf describes c as the second call of an attended transfer made by
// the phone on leg.
func (c *trackedCall) consultOf(leg string) consult {
	k := consult{callID: c.id, tenantID: c.tenantID, party: c.data.To, at: time.Now()}
	if leg != c.id { // the other person had called the transferrer
		k.party = c.data.From
	}
	return k
}

// attendedTransfer handles a phone that spoke to someone on a second call
// and then joined them to c. c keeps its call_id and takes over the second
// call's remaining legs; the second call ends.
func (t *callTracker) attendedTransfer(c *trackedCall, e legEvent, who string) {
	second := t.calls[t.legs[e.ReplacedBy]]
	if second == nil {
		second = t.calls[t.legs[e.ConsultLeg]]
	}
	if second != nil && (second == c || second.tenantID != c.tenantID || !second.raised) {
		second = nil
	}
	k, known := t.consults[e.ConsultLeg]
	delete(t.consults, e.ConsultLeg)
	if !known && second != nil {
		k, known = second.consultOf(e.ConsultLeg), true
	}
	extra := map[string]interface{}{"transferred_by": who, "transfer_type": "attended"}
	if known && k.tenantID == c.tenantID {
		extra["transfer_to"], extra["consult_call_id"] = k.party, k.callID
	}
	t.raise(c, events.CallTransferred, extra)
	if second == nil {
		return
	}
	for leg := range second.legs {
		c.legs[leg] = true
		t.legs[leg] = c.id
		c.ringing[leg] = c.ringing[leg] || second.ringing[leg]
		c.answers[leg] = c.answers[leg] || second.answers[leg]
		if who := second.callers[leg]; who != "" {
			c.callers[leg] = who
		}
	}
	if second.cause == "" {
		second.cause = "ATTENDED_TRANSFER"
	}
	t.raiseEnded(second, e.At)
	delete(t.calls, second.id)
}

// transferTarget is the number or extension a transfer went to, from
// what FreeSWITCH records: "1002", "sip:1002@pbx.test" or "1002@pbx.test".
func transferTarget(to string) string {
	to = strings.TrimPrefix(strings.TrimPrefix(strings.Trim(to, "<> "), "sip:"), "sips:")
	if user, _, ok := strings.Cut(to, "@"); ok {
		return user
	}
	return to
}

// raiseEnded raises call.ended once the call's last leg has gone.
func (t *callTracker) raiseEnded(c *trackedCall, at time.Time) {
	rec := models.CallRecord{AnswerTime: c.answered, HangupCause: c.cause}
	extra := map[string]interface{}{
		"hangup_cause": c.cause,
		"duration":     seconds(at.Sub(c.started)),
		"billsec":      0,
		"disposition":  models.CallOutcomeOf(&rec),
	}
	if c.answered != nil {
		extra["billsec"] = seconds(at.Sub(*c.answered))
	}
	t.raise(c, events.CallEnded, extra)
}

func seconds(d time.Duration) int {
	if d < 0 {
		return 0
	}
	return int(d.Round(time.Second) / time.Second)
}

// checkEmergency raises the alert when any leg of a call goes to an
// emergency number: dialled directly, after a prefix, by a transfer or by
// a forward. Numbers that are the tenant's own (an extension 110) aren't.
func (t *callTracker) checkEmergency(c *trackedCall, e legEvent) {
	if c.sos || t.emergency == nil || e.DialedUser != "" || !models.ReachesEmergency(t.db, c.tenantID, e.Destination) {
		return
	}
	c.sos = true
	from := c.data.Extension
	if from == "" {
		from = c.data.From
	}
	t.emergency(c.tenantID, c.id, e.Destination, from, e.At)
}

// raise publishes one call event: the call's details, plus extra.
func (t *callTracker) raise(c *trackedCall, typ string, extra map[string]interface{}) {
	d := c.data
	data := map[string]interface{}{"call_id": d.CallID, "direction": d.Direction, "from": d.From, "to": d.To}
	if d.FromName != "" {
		data["from_name"] = d.FromName
	}
	if d.Extension != "" {
		data["extension"] = d.Extension
	}
	if d.DID != "" {
		data["did"] = d.DID
	}
	for k, v := range extra {
		data[k] = v
	}
	t.publish(c.tenantID, typ, data, events.Options{OrderKey: "call:" + c.id, Internal: d.internal})
}

// sweep forgets calls not heard of for a day (a hangup missed while
// FreeSWITCH was unreachable).
func (t *callTracker) sweep(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, c := range t.calls {
		if now.Sub(c.lastSeen) > 24*time.Hour {
			for leg := range c.legs {
				delete(t.legs, leg)
			}
			delete(t.calls, id)
		}
	}
	for leg, k := range t.consults {
		if now.Sub(k.at) > time.Minute {
			delete(t.consults, leg)
		}
	}
}
