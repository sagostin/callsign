package models

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// The call map is a tenant's inbound routing as a graph, worked out from its
// configuration: each number, the items its calls can reach, and what sends
// them there. It follows the same rules as the dialplan
// (handlers/freeswitch), call control and the IVR engine, so it shows where
// calls really go: a destination resolves to a number, and the item that
// answers that number first gets the call, even when it isn't the one chosen.

// Node types besides the destination types (destinations.go).
const (
	CallMapNumber      = "number"     // an inbound number
	CallMapRoute       = "route"      // a raw dialplan in the public context
	CallMapPageGroup   = "page_group" //
	CallMapBridge      = "bridge"
	CallMapFeatureCode = "feature_code" // a feature or speed dial code
	CallMapPhone       = "phone"        // an extension's phones only, without its own handling
	CallMapDialed      = "dialed"       // any extension the caller dials in a menu
	CallMapPlayback    = "playback"
	CallMapMissing     = "missing" // a destination that doesn't exist or can't answer
)

// CallMapMember is a phone a ring group or queue rings.
type CallMapMember struct {
	Label string `json:"label"`
	Type  string `json:"type"`
	RefID uint   `json:"ref_id,omitempty"`
}

// CallMapNode is one step a call can reach.
type CallMapNode struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"`
	RefID    uint            `json:"ref_id,omitempty"` // the record's id, 0 when there is none
	Label    string          `json:"label"`
	Number   string          `json:"number,omitempty"`
	Details  []string        `json:"details,omitempty"`
	Members  []CallMapMember `json:"members,omitempty"`
	Disabled bool            `json:"disabled,omitempty"`
	Problems []string        `json:"problems,omitempty"`
}

// CallMapEdge is a way from one step to another. Several reasons for the
// same way share one edge.
type CallMapEdge struct {
	ID     string   `json:"id"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Labels []string `json:"labels,omitempty"`
	// Live is set on the branches of time conditions and call flows: true
	// for the one calls take now, false for the others.
	Live *bool `json:"live,omitempty"`
	// Personal: an extension's own forwarding, rules and voicemail.
	Personal bool `json:"personal,omitempty"`
}

// CallMap is a tenant's routing graph.
type CallMap struct {
	Nodes []*CallMapNode `json:"nodes"`
	Edges []*CallMapEdge `json:"edges"`
	// Entries are the ids of the nodes calls come in on.
	Entries []string `json:"entries"`
	// Unreached are the ids of items no inbound number leads to.
	Unreached []string  `json:"unreached"`
	At        time.Time `json:"at"`
}

type callMapBuilder struct {
	db       *gorm.DB
	tenantID uint
	domain   string
	now      time.Time
	owners   []numberOwner
	out      CallMap
	nodes    map[string]*CallMapNode
	edges    map[string]*CallMapEdge
	modules  map[ModuleKey]bool
	pending  []func()
}

// callMapOrder is the order a tenant's dialplan tries its items in
// (buildMultiDialplan); the first with the dialled number gets the call.
var callMapOrder = []string{NumberKindFeatureCode, NumberKindSpeedDialGroup, NumberKindTimeCondition, NumberKindCallFlow,
	NumberKindRingGroup, NumberKindPageGroup, NumberKindConference, NumberKindBridge, NumberKindQueue, NumberKindIVR, NumberKindExtension}

var destinationTypeSet = func() map[string]bool {
	out := map[string]bool{}
	for _, t := range destinationTypes {
		out[t.Type] = true
	}
	return out
}()

// BuildCallMap works out a tenant's call map as of now.
func BuildCallMap(db *gorm.DB, tenantID uint, now time.Time) (*CallMap, error) {
	var tenant Tenant
	if err := db.Select("id", "domain").First(&tenant, tenantID).Error; err != nil {
		return nil, err
	}
	owners, err := loadNumberOwners(db, tenantID)
	if err != nil {
		return nil, err
	}
	rank := map[string]int{}
	for i, k := range callMapOrder {
		rank[k] = i
	}
	sort.SliceStable(owners, func(i, j int) bool {
		if owners[i].kind != owners[j].kind {
			return rank[owners[i].kind] < rank[owners[j].kind]
		}
		return owners[i].id < owners[j].id
	})
	b := &callMapBuilder{db: db, tenantID: tenantID, domain: tenant.Domain, now: now, owners: owners,
		nodes: map[string]*CallMapNode{}, edges: map[string]*CallMapEdge{}, modules: map[ModuleKey]bool{}}
	b.out = CallMap{Nodes: []*CallMapNode{}, Edges: []*CallMapEdge{}, Entries: []string{}, Unreached: []string{}, At: now}

	var numbers []Destination
	if err := db.Where("tenant_id = ?", tenantID).Order("destination_number, id").Find(&numbers).Error; err != nil {
		return nil, err
	}
	for i := range numbers {
		b.number(&numbers[i])
	}
	// Calls from outside use a stored route only if it is written as XML.
	var routes []Dialplan
	if err := db.Where("tenant_id = ? AND dialplan_context = ? AND dialplan_xml <> ''", tenantID, "public").Preload("Details", func(q *gorm.DB) *gorm.DB {
		return q.Order("detail_order")
	}).Order("dialplan_order, id").Find(&routes).Error; err != nil {
		return nil, err
	}
	for i := range routes {
		b.inboundRoute(&routes[i])
	}
	b.drain()

	// What no number leads to: still reachable by dialling it, so it is
	// drawn, but kept apart.
	reached := len(b.out.Nodes)
	for _, o := range b.owners {
		switch o.kind {
		case NumberKindTimeCondition, NumberKindCallFlow, NumberKindRingGroup, NumberKindQueue, NumberKindIVR:
			b.item(o.kind, o.id)
		}
	}
	b.drain()
	for _, n := range b.out.Nodes {
		if !destinationTypeSet[n.Type] || n.Number == "" || n.Type == DestVoicemail || n.Type == DestExternal {
			continue
		}
		if o := b.answers(n.Number); o != nil && (o.kind != n.Type || o.id != n.RefID) {
			n.problem("%s has the same number (%s) and answers first, so calls don't get here.", o.label(), n.Number)
		}
	}
	for _, n := range b.out.Nodes[reached:] {
		b.out.Unreached = append(b.out.Unreached, n.ID)
	}
	return &b.out, nil
}

// drain expands nodes until none are left, so a loop in the configuration
// (or a long chain) can't recurse.
func (b *callMapBuilder) drain() {
	for len(b.pending) > 0 {
		next := b.pending[0]
		b.pending = b.pending[1:]
		next()
	}
}

// =====================
// Nodes and edges
// =====================

// node adds a node once; expand (may be nil) adds what follows it.
func (b *callMapBuilder) node(n CallMapNode, expand func(n *CallMapNode)) *CallMapNode {
	if have := b.nodes[n.ID]; have != nil {
		return have
	}
	p := &n
	b.nodes[n.ID] = p
	b.out.Nodes = append(b.out.Nodes, p)
	if expand != nil {
		b.pending = append(b.pending, func() { expand(p) })
	}
	return p
}

func (b *callMapBuilder) edge(from *CallMapNode, to, label string, live *bool) {
	state := ""
	if live != nil {
		state = strconv.FormatBool(*live)
	}
	id := from.ID + ">" + to + ":" + state
	e := b.edges[id]
	if e == nil {
		e = &CallMapEdge{ID: id, From: from.ID, To: to, Live: live, Personal: from.Type == DestExtension}
		b.edges[id] = e
		b.out.Edges = append(b.out.Edges, e)
	}
	if label != "" && !containsStr(e.Labels, label) {
		e.Labels = append(e.Labels, label)
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (n *CallMapNode) problem(format string, args ...interface{}) {
	if p := fmt.Sprintf(format, args...); !containsStr(n.Problems, p) {
		n.Problems = append(n.Problems, p)
	}
}

func (n *CallMapNode) detail(format string, args ...interface{}) {
	n.Details = append(n.Details, fmt.Sprintf(format, args...))
}

func (b *callMapBuilder) hasVoicemail(e *Extension) bool {
	on, _ := VoicemailOn(b.db, e)
	return on
}

func (b *callMapBuilder) moduleOn(k ModuleKey) bool {
	on, seen := b.modules[k]
	if !seen {
		on = ModuleEnabled(b.db, b.tenantID, k)
		b.modules[k] = on
	}
	return on
}

// Ends are drawn once per source: one shared "Hang up" would pull lines
// from all over the map.
func (b *callMapBuilder) hangup(from *CallMapNode, label string, live *bool) {
	b.edge(from, b.node(CallMapNode{ID: "hangup@" + from.ID, Type: DestHangup, Label: "Call ends"}, nil).ID, label, live)
}

func (b *callMapBuilder) missing(from *CallMapNode, what, problem, label string, live *bool) {
	id := "missing:" + what + "@" + from.ID
	b.node(CallMapNode{ID: id, Type: CallMapMissing, Label: what, Details: []string{problem}}, nil)
	b.edge(from, id, label, live)
	// An extension's own fallbacks often share one target: say it once.
	if label != "" && from.Type != DestExtension {
		problem = label + ": " + what + ". " + problem
	} else {
		problem = what + ". " + problem
	}
	from.problem("%s", problem)
}

// =====================
// Destinations
// =====================

// send adds the way from a node to a destination (type and target), as
// ResolveDestination routes it.
func (b *callMapBuilder) send(from *CallMapNode, destType, target, label string, live *bool) {
	target = strings.TrimSpace(target)
	what := DestinationLabel(b.db, b.tenantID, destType, target)
	switch destType {
	case DestHangup:
		b.hangup(from, label, live)
		return
	case CallMapPlayback:
		id := "playback@" + from.ID + ":" + target
		b.node(CallMapNode{ID: id, Type: CallMapPlayback, Label: "Play a sound", Details: []string{target}}, nil)
		b.edge(from, id, label, live)
		return
	case DestVoicemail:
		b.voicemail(from, strings.SplitN(target, "@", 2)[0], label, live)
		return
	case DestFaxBox:
		box, ok := faxBoxByRef(b.db, b.tenantID, target)
		if !ok {
			b.missing(from, what, "The fax box doesn't exist or is turned off, so calls fail.", label, live)
			return
		}
		b.edge(from, b.faxBox(box).ID, label, live)
		return
	}
	num, ok := ResolveDestinationExtension(b.db, b.tenantID, destType, target)
	if !ok {
		// An extension, an outside number and older types without a
		// record are dialled as they are.
		if t, known := LookupDestinationType(destType); !dialableDest.MatchString(target) ||
			(known && t.Type != DestExtension && t.Type != DestExternal) {
			if target == "" {
				what = "No destination"
			}
			b.missing(from, what, "Nothing to send the call to, so it fails.", label, live)
			return
		}
		b.dial(from, target, label, live, destType == DestExternal)
		return
	}
	o := b.answers(num)
	if o == nil {
		b.missing(from, what, "It's turned off, so calls sent here don't connect.", label, live)
		return
	}
	id, _ := parseUintStrict(target)
	if o.kind != destType || (target != num && id != 0 && uint(id) != o.id) {
		p := fmt.Sprintf("Set to %s, but %s has the same number and answers first.", what, b.ownerLabel(o))
		if label != "" {
			p = label + ": " + p
		}
		from.problem("%s", p)
	}
	b.edge(from, b.owner(o).ID, label, live)
}

// dial adds the way to whatever answers number in the tenant's context.
func (b *callMapBuilder) dial(from *CallMapNode, number, label string, live *bool, outside bool) {
	if o := b.answers(number); o != nil {
		b.edge(from, b.owner(o).ID, label, live)
		return
	}
	if !outside && !callMapOutside.MatchString(number) {
		b.missing(from, "Extension "+number, "No item in this tenant has this number.", label, live)
		return
	}
	n := b.node(CallMapNode{ID: "external:" + number, Type: DestExternal, Label: "Outside number", Number: number}, nil)
	b.edge(from, n.ID, label, live)
}

// callMapOutside: a number that leaves the PBX, as call control tests it.
var callMapOutside = regexp.MustCompile(`^\+?\d{7,}$`)

// answers finds what gets a call to number: the first match in dialplan
// order.
func (b *callMapBuilder) answers(number string) *numberOwner {
	for i := range b.owners {
		o := &b.owners[i]
		if o.regex != nil && o.regex.MatchString(number) {
			return o
		}
		// Extensions and call flows list their number first; their other
		// code (alias, toggle code) isn't one the dialplan sends calls to.
		lits := o.literals
		if (o.kind == NumberKindExtension || o.kind == NumberKindCallFlow) && len(lits) > 1 {
			lits = lits[:1]
		}
		if containsStr(lits, number) {
			return o
		}
	}
	return nil
}

func (b *callMapBuilder) ownerLabel(o *numberOwner) string {
	l := o.label()
	return strings.ToLower(l[:1]) + l[1:]
}

func (b *callMapBuilder) owner(o *numberOwner) *CallMapNode {
	switch o.kind {
	case NumberKindFeatureCode, NumberKindSpeedDialGroup:
		return b.node(CallMapNode{ID: fmt.Sprintf("%s:%d", o.kind, o.id), Type: CallMapFeatureCode, RefID: o.id,
			Label: o.name, Number: o.code}, nil)
	}
	return b.item(o.kind, o.id)
}

func (b *callMapBuilder) voicemail(from *CallMapNode, box, label string, live *bool) {
	if box == "" {
		b.missing(from, "Voicemail", "No mailbox is chosen, so calls fail.", label, live)
		return
	}
	if !b.moduleOn(ModuleVoicemail) {
		b.missing(from, "Voicemail "+box, "Voicemail is turned off, so callers hear it's not available.", label, live)
		return
	}
	var vm VoicemailBox
	b.db.Where("tenant_id = ? AND extension = ?", b.tenantID, box).Limit(1).Find(&vm)
	if vm.ID == 0 || !vm.Enabled {
		b.missing(from, "Voicemail "+box, "There's no such mailbox, or it's turned off.", label, live)
		return
	}
	n := b.node(CallMapNode{ID: "voicemail:" + box, Type: DestVoicemail, RefID: vm.ID, Label: b.extName(box), Number: box}, nil)
	b.edge(from, n.ID, label, live)
}

func (b *callMapBuilder) faxBox(box FaxBox) *CallMapNode {
	return b.node(CallMapNode{ID: fmt.Sprintf("fax_box:%d", box.ID), Type: DestFaxBox, RefID: box.ID, Label: box.Name}, func(n *CallMapNode) {
		if !b.moduleOn(ModuleFax) {
			n.problem("Fax is turned off for this tenant, so calls here are refused.")
			return
		}
		if box.InboundMode == FaxInboundRingExtension {
			n.detail("Passes calls to the fax machine on extension %s", box.Extension)
			return
		}
		n.detail("Receives faxes into the inbox")
	})
}

// =====================
// Ways in
// =====================

func (b *callMapBuilder) number(d *Destination) {
	n := b.node(CallMapNode{ID: fmt.Sprintf("number:%d", d.ID), Type: CallMapNumber, RefID: d.ID,
		Label: d.Description, Number: d.DestinationNumber, Disabled: !d.Enabled}, nil)
	b.out.Entries = append(b.out.Entries, n.ID)
	if !d.Enabled {
		n.detail("Turned off: calls aren't answered")
	}
	if d.RecordEnabled {
		n.detail("Calls are recorded")
	}
	if d.CallerIDNamePrefix != "" {
		n.detail("Caller name starts with “%s”", d.CallerIDNamePrefix)
	}
	if d.AlertInfo != "" {
		n.detail("Phones ring with “%s”", d.AlertInfo)
	}
	if d.FaxDetectBoxID != nil && d.DestinationType != DestFaxBox && b.moduleOn(ModuleFax) {
		if box, ok := FaxBoxByID(b.db, b.tenantID, *d.FaxDetectBoxID); ok {
			b.edge(n, b.faxBox(box).ID, "Fax tones heard", nil)
		}
	}
	if d.ReturnHours > 0 {
		n.detail("Returning callers ring who they last dealt with first")
	}
	usual := ""
	for _, r := range d.CallerRules {
		n.detail("%s: %s", r.Name, r.describe())
		b.send(n, r.DestinationType, r.DestinationTarget, r.Name, nil)
		usual = "Other callers"
	}
	if d.DestinationType == DestCustom {
		b.custom(n, d.DestinationAction)
		return
	}
	typ, target := d.DestinationType, d.DestinationTarget
	if target == "" && d.DestinationAction != "" {
		typ, target = ParseLegacyDestinationAction(typ, d.DestinationAction)
	}
	b.send(n, typ, target, usual, nil)
}

// custom draws a raw action. A transfer into the tenant's context is
// followed; anything else is shown as it is.
func (b *callMapBuilder) custom(from *CallMapNode, action string) {
	action = strings.TrimSpace(action)
	f := strings.Fields(action)
	switch {
	case action == "":
		b.missing(from, "No destination", "Nothing to send the call to, so it fails.", "", nil)
	case f[0] == "hangup":
		b.hangup(from, "", nil)
	case f[0] == "transfer" && len(f) == 4 && f[2] == "XML" && f[3] == b.domain:
		if box, ok := strings.CutPrefix(f[1], "vmdeposit-"); ok {
			b.voicemail(from, box, "", nil)
			return
		}
		b.dial(from, f[1], "", nil, false)
	default:
		id := "custom@" + from.ID + ":" + action
		b.node(CallMapNode{ID: id, Type: DestCustom, Label: "Custom action", Details: []string{action}}, nil)
		b.edge(from, id, "", nil)
	}
}

// inboundRoute is a raw dialplan in the public context, tried for numbers
// that aren't in the tenant's list.
func (b *callMapBuilder) inboundRoute(d *Dialplan) {
	n := b.node(CallMapNode{ID: fmt.Sprintf("route:%d", d.ID), Type: CallMapRoute, RefID: d.ID,
		Label: d.DialplanName, Disabled: !d.Enabled}, nil)
	b.out.Entries = append(b.out.Entries, n.ID)
	n.detail("Inbound route for numbers not in the list")
	if !d.Enabled {
		n.detail("Turned off")
	}
	found := false
	for _, x := range d.Details {
		if !x.Enabled {
			continue
		}
		if x.DetailType == "condition" && x.ConditionField == "destination_number" && n.Number == "" {
			n.Number = x.ConditionExpression
		}
		if x.DetailType == "action" {
			switch x.ActionApplication {
			case "transfer", "bridge", "hangup":
				b.custom(n, x.ActionApplication+" "+x.ActionData)
				found = true
			}
		}
	}
	if !found {
		b.custom(n, "dialplan XML")
	}
}

// =====================
// Items
// =====================

// item adds a tenant's item by kind and id, with everything it leads to.
func (b *callMapBuilder) item(kind string, id uint) *CallMapNode {
	nodeID := fmt.Sprintf("%s:%d", kind, id)
	if n := b.nodes[nodeID]; n != nil {
		return n
	}
	base := CallMapNode{ID: nodeID, Type: kind, RefID: id}
	scope := func() *gorm.DB { return b.db.Where("tenant_id = ? AND id = ?", b.tenantID, id) }
	switch kind {
	case NumberKindTimeCondition:
		var tc TimeCondition
		scope().Find(&tc)
		base.Label, base.Number = tc.Name, tc.Extension
		return b.node(base, func(n *CallMapNode) { b.timeCondition(n, &tc) })
	case NumberKindCallFlow:
		var cf CallFlow
		scope().Find(&cf)
		base.Label, base.Number = cf.Name, cf.Extension
		return b.node(base, func(n *CallMapNode) { b.callFlow(n, &cf) })
	case NumberKindRingGroup:
		var rg RingGroup
		scope().Preload("Destinations", func(q *gorm.DB) *gorm.DB { return q.Order("priority, id") }).Find(&rg)
		base.Label, base.Number = rg.Name, rg.Extension
		return b.node(base, func(n *CallMapNode) { b.ringGroup(n, &rg) })
	case NumberKindQueue:
		var q Queue
		scope().Preload("Agents", func(q *gorm.DB) *gorm.DB { return q.Order("tier_level, tier_position, id") }).Find(&q)
		base.Label, base.Number = q.Name, q.Extension
		return b.node(base, func(n *CallMapNode) { b.queue(n, &q) })
	case NumberKindIVR:
		var m IVRMenu
		scope().Preload("Options", func(q *gorm.DB) *gorm.DB { return q.Order(`"order", id`) }).Find(&m)
		base.Label, base.Number = m.Name, m.Extension
		return b.node(base, func(n *CallMapNode) { b.ivr(n, &m) })
	case NumberKindConference:
		var c Conference
		scope().Find(&c)
		base.Label, base.Number = c.Name, c.Extension
		return b.node(base, func(n *CallMapNode) {
			if !b.moduleOn(ModuleConference) {
				n.problem("Conferencing is turned off for this tenant, so callers hear that the call can't be completed.")
			}
		})
	case NumberKindBridge:
		var br Bridge
		scope().Find(&br)
		base.Label, base.Number = br.Name, br.Extension
		return b.node(base, func(n *CallMapNode) {
			n.detail("Rings %s", br.Address)
			if br.BackupAddress != "" {
				n.detail("Then %s", br.BackupAddress)
			}
		})
	case NumberKindPageGroup:
		var p PageGroup
		scope().Find(&p)
		base.Label, base.Number = p.Name, p.Extension
		return b.node(base, nil)
	default:
		var e Extension
		scope().Find(&e)
		base.Number = e.Extension
		base.Label = b.extName(e.Extension)
		return b.node(base, func(n *CallMapNode) { b.extension(n, &e) })
	}
}

func (b *callMapBuilder) timeCondition(n *CallMapNode, tc *TimeCondition) {
	holidays := TimeConditionHolidayDates(b.db, tc)
	state := tc.StateAt(holidays, b.now)
	live := func(s string) *bool { v := state == s; return &v }
	rules := tc.EffectiveRules()
	for _, r := range rules {
		n.Details = append(n.Details, describeTimeRule(r))
	}
	if len(rules) > 0 && tc.Timezone != "" {
		n.detail("%s time", strings.ReplaceAll(tc.Timezone, "_", " "))
	}
	if len(rules) == 0 {
		n.detail("No schedule: always matched")
	}
	b.send(n, tc.MatchDestType, tc.MatchDestValue, "When matched", live(TimeStateMatch))
	if len(rules) > 0 {
		b.send(n, tc.NoMatchDestType, tc.NoMatchDestValue, "When not matched", live(TimeStateNoMatch))
	}
	if len(holidays) > 0 {
		typ, val := tc.HolidayDestType, tc.HolidayDestValue
		if typ == "" {
			typ, val = tc.NoMatchDestType, tc.NoMatchDestValue
		}
		b.send(n, typ, val, "On holidays", live(TimeStateHoliday))
	}
}

// describeTimeRule: "Mon–Fri 09:00–17:00".
func describeTimeRule(r TimeRule) string {
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	on := [7]bool{}
	count := 0
	for _, d := range r.Weekdays {
		if d >= 0 && d < 7 && !on[d] {
			on[d] = true
			count++
		}
	}
	days := "Every day"
	if count > 0 && count < 7 {
		var parts []string
		for i := 1; i <= 7; { // Monday first
			if !on[i%7] {
				i++
				continue
			}
			j := i
			for j < 7 && on[(j+1)%7] {
				j++
			}
			switch j - i {
			case 0:
				parts = append(parts, names[i%7])
			case 1:
				parts = append(parts, names[i%7], names[j%7])
			default:
				parts = append(parts, names[i%7]+"–"+names[j%7])
			}
			i = j + 1
		}
		days = strings.Join(parts, ", ")
	}
	if !hhmmClock.MatchString(r.StartTime) || !hhmmClock.MatchString(r.EndTime) || r.StartTime == r.EndTime {
		return days + ", all day"
	}
	return days + " " + r.StartTime + "–" + r.EndTime
}

func (b *callMapBuilder) callFlow(n *CallMapNode, cf *CallFlow) {
	if cf.FeatureCode != "" {
		n.detail("Switched with %s", cf.FeatureCode)
	}
	if cf.CurrentState < 0 || cf.CurrentState >= len(cf.Destinations) {
		n.problem("It isn't in any of its states, so calls fail until it is switched.")
	}
	for i, d := range cf.Destinations {
		label := strings.TrimSpace(d.Label)
		if label == "" {
			label = fmt.Sprintf("State %d", i+1)
		}
		live := i == cf.CurrentState
		b.send(n, d.DestType, d.DestValue, label, &live)
	}
}

// extName is the name of the person at an extension, "" when it has none.
func (b *callMapBuilder) extName(number string) string {
	name := strings.TrimSuffix(ExtensionDisplayName(b.db, b.tenantID, number), " ("+number+")")
	if name == number {
		return ""
	}
	return name
}

func (b *callMapBuilder) member(number string) CallMapMember {
	var e Extension
	b.db.Select("id", "extension").Where("tenant_id = ? AND extension = ?", b.tenantID, number).Limit(1).Find(&e)
	if e.ID == 0 {
		return CallMapMember{Label: number, Type: DestExternal}
	}
	label := number
	if name := b.extName(number); name != "" {
		label += " " + name
	}
	return CallMapMember{Label: label, Type: DestExtension, RefID: e.ID}
}

func (b *callMapBuilder) ringGroup(n *CallMapNode, rg *RingGroup) {
	if rg.ForwardEnabled && rg.ForwardDestination != "" {
		var e Extension
		b.db.Where("tenant_id = ? AND extension = ? AND enabled = ?", b.tenantID, rg.ForwardDestination, true).Limit(1).Find(&e)
		if e.ID == 0 {
			b.missing(n, "Extension "+rg.ForwardDestination, "A ring group can only forward to an extension, so calls don't connect.", "All calls forwarded", nil)
			return
		}
		b.phone(n, &e, "All calls forwarded")
		return
	}
	n.detail("%s ring", humanStrategy(string(rg.Strategy)))
	if rg.CallerIDNamePrefix != "" {
		n.detail("Caller name starts with “%s”", rg.CallerIDNamePrefix)
	}
	if rg.AlertInfo != "" {
		n.detail("Phones ring with “%s”", rg.AlertInfo)
	}
	for _, d := range rg.Destinations {
		n.Members = append(n.Members, b.member(d.Destination))
	}
	if len(rg.Destinations) == 0 {
		n.problem("It has no members, so calls fail.")
		b.hangup(n, "No members", nil)
		return
	}
	if rg.TimeoutDestination == "" {
		b.hangup(n, "No answer", nil)
		return
	}
	b.send(n, rg.TimeoutDestinationType, rg.TimeoutDestination, "No answer", nil)
}

func humanStrategy(s string) string {
	s = strings.NewReplacer("_", " ", "-", " ").Replace(s)
	if s == "" {
		s = "simultaneous"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (b *callMapBuilder) queue(n *CallMapNode, q *Queue) {
	if !b.moduleOn(ModuleCallCenter) {
		n.problem("Queues are turned off for this tenant, so callers hear that the call can't be completed.")
		return
	}
	n.detail("%s", humanStrategy(string(q.Strategy)))
	for _, a := range q.Agents {
		n.Members = append(n.Members, b.member(strings.SplitN(a.AgentName, "@", 2)[0]))
	}
	if len(q.Agents) == 0 {
		n.problem("It has no agents, so nobody is rung.")
	}
	typ := q.ExitAction
	if typ == "" {
		typ = DestHangup
	}
	if q.MaxWaitTime > 0 {
		b.send(n, typ, q.ExitDestination, fmt.Sprintf("Waited %d s", q.MaxWaitTime), nil)
	}
	if q.MaxWaitTimeNoAgent > 0 {
		b.send(n, typ, q.ExitDestination, fmt.Sprintf("No agents for %d s", q.MaxWaitTimeNoAgent), nil)
	}
}

// =====================
// Extensions
// =====================

// phone adds the way to an extension's phones alone: a forward rings them
// directly, so the extension's own rules and voicemail don't apply.
func (b *callMapBuilder) phone(from *CallMapNode, e *Extension, label string) {
	n := b.node(CallMapNode{ID: fmt.Sprintf("phone:%d", e.ID), Type: CallMapPhone, RefID: e.ID, Label: b.extName(e.Extension), Number: e.Extension,
		Details: []string{"Rings the phone only, without its voicemail or forwarding"}}, nil)
	b.edge(from, n.ID, label, nil)
}

// forward adds the way a forward from an extension takes (call control's
// forwardTo). It reports whether the call can go there; if not, whatever
// comes next is tried.
func (b *callMapBuilder) forward(from *CallMapNode, owner *Extension, dest, label string, depth int) bool {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return false
	}
	if depth > 3 {
		from.problem("%s: more than 3 forwards in a row, so the call isn't forwarded.", label)
		return false
	}
	var e Extension
	b.db.Where("tenant_id = ? AND extension = ? AND enabled = ?", b.tenantID, dest, true).Limit(1).Find(&e)
	if e.ID != 0 {
		if WithLocks(b.db, &e).ForwardAllEnabled && e.ForwardAllDestination != "" && e.ID != owner.ID {
			return b.forward(from, &e, e.ForwardAllDestination, label+", via "+dest, depth+1)
		}
		b.phone(from, &e, label)
		return true
	}
	if callMapOutside.MatchString(dest) {
		p := EffectivePermissionsOf(b.db, owner)
		if !p.ForwardOutside || NumberBarred(p.TollAllow, dest, TenantCountry(b.db, b.tenantID)) {
			from.problem("%s: extension %s isn't allowed to forward to %s, so the forward is skipped.", label, owner.Extension, dest)
			return false
		}
	}
	b.dial(from, dest, label, nil, false)
	return true
}

// extension draws an extension's call handling (call_list.go).
func (b *callMapBuilder) extension(n *CallMapNode, e *Extension) {
	list := LoadCallHandling(b.db, e)
	if e.DoNotDisturb {
		n.detail("Do not disturb is on")
		b.handling(n, e, list.Rows(RuleDND), "Do not disturb")
		return
	}
	if b.handling(n, e, list.Rows(RuleAnyCall), "All calls") {
		return
	}
	b.handling(n, e, list.Rows(RuleNoAnswer), "No answer")
	b.handling(n, e, list.Rows(RuleOnPhone), "Busy")
	b.handling(n, e, list.Rows(RuleOffline), "Phone offline")
}

// handling draws the rows for one point of a call, up to the first that
// takes every call. It reports whether the call always ends there.
func (b *callMapBuilder) handling(n *CallMapNode, e *Extension, rows []HandlingRow, when string) (ends bool) {
	skip := map[string]bool{}
	for i := range rows {
		row := &rows[i]
		if row.Set() != "" && skip[row.Set()] {
			continue
		}
		acts, ends := b.handlingRow(n, e, row, when)
		switch {
		case len(row.Conditions) > 0:
		case acts:
			return ends
		case row.Set() != "":
			skip[row.Set()] = true
		}
	}
	b.hangup(n, when, nil)
	return true
}

func (b *callMapBuilder) handlingRow(n *CallMapNode, e *Extension, row *HandlingRow, when string) (acts, ends bool) {
	// How the row, and what follows if nobody answers, is labelled.
	label, who := when, ""
	then := when + " forward"
	switch {
	case row.Source == SourceRule:
		who = "Rule “" + row.Name + "”"
		label = when + ", rule “" + row.Name + "”"
		then = label
	case row.Source == SourceForwardAll:
		label = "All calls forwarded"
		then = label
	case row.From == FromTenant:
		label = when + ", tenant default"
		then = label + " forward"
	}
	couldNot := false
	for _, st := range row.Steps {
		if st.Last() && couldNot && !acts {
			return false, false // nothing before it could act
		}
		var nums []string
		for _, t := range st.Numbers {
			nums = append(nums, t.Number)
		}
		switch st.Do {
		case StepDoRing:
			if row.When != RuleAnyCall || (len(st.Devices) > 0 && st.Devices[0] == DeviceNone) {
				couldNot = true
				continue
			}
			if who == "" {
				who = "Follow me"
			}
			if len(st.Devices) > 0 {
				n.detail("%s rings only some devices", who)
			}
			if len(nums) > 0 {
				n.detail("%s also rings %s", who, strings.Join(nums, ", "))
			}
			acts = true
		case StepDoNumbers:
			if len(nums) == 0 {
				couldNot = true
				continue
			}
			n.detail("%s rings %s", who, strings.Join(nums, ", "))
			acts, label = true, then+", no answer"
		case StepDoSend:
			if !b.forward(n, e, st.To, label, 1) {
				couldNot = true
				continue
			}
			acts, label = true, then+", not answered"
		case StepDoVoicemail:
			box := st.To
			if box == "" {
				box = e.Extension
			}
			if !b.moduleOn(ModuleVoicemail) || (box == e.Extension && !b.hasVoicemail(e)) {
				couldNot = true
				continue
			}
			if g := (HandlingSteps{st}).NameGreetings(b.db, e.TenantID, e)[0].GreetingName; g != "" {
				n.detail("%s: voicemail plays %s", label, g)
			}
			b.voicemail(n, box, label, nil)
			return true, true
		case StepDoRefuse:
			if row.Source == SourceDefault {
				label += ", busy"
			}
			b.hangup(n, label, nil)
			return true, true
		case StepDoEnd:
			if !acts {
				b.hangup(n, label, nil)
			}
			return true, true
		}
	}
	return acts, false
}

// =====================
// IVR menus
// =====================

// ivrMaxPaths stops a menu with very many branches from being walked
// for ever.
const ivrMaxPaths = 2000

// IVROutputFallbacks is where an output goes when its own port isn't
// connected: a menu key without a connection follows "match", a holiday
// follows "nomatch". The IVR engine and the call map both use it.
func IVROutputFallbacks(output string) []string {
	out := []string{output}
	switch {
	case strings.HasPrefix(output, IVROptionPortPrefix):
		out = append(out, "match")
	case output == TimeStateHoliday:
		out = append(out, TimeStateNoMatch)
	}
	return append(out, "next", "")
}

// ivr walks a menu's flow from its start and draws each way out of it,
// labelled with the keys and branches that lead there ("Key 1 Sales").
func (b *callMapBuilder) ivr(n *CallMapNode, m *IVRMenu) {
	flow := EffectiveIVRFlow(m)
	nodes := map[string]*IVRFlowNode{}
	var start *IVRFlowNode
	for i := range flow.Nodes {
		f := &flow.Nodes[i]
		nodes[f.ID] = f
		if f.Type == IVRNodeStart && start == nil {
			start = f
		}
	}
	if start == nil && len(flow.Nodes) > 0 {
		start = &flow.Nodes[0]
	}
	if start == nil {
		n.problem("The menu has no steps, so calls end at once.")
		b.hangup(n, "", nil)
		return
	}
	next := map[string]string{}
	for _, c := range flow.Connections {
		next[c.SourceID+":"+c.SourceOutput] = c.TargetID
	}

	paths := 0
	var walk func(f *IVRFlowNode, path []string, seen map[string]bool)
	follow := func(f *IVRFlowNode, output, step string, path []string, seen map[string]bool) {
		p := append([]string(nil), path...)
		if step != "" {
			p = append(p, step)
		}
		for _, o := range IVROutputFallbacks(output) {
			id, ok := next[f.ID+":"+o]
			if !ok {
				continue
			}
			if nodes[id] == nil { // the step was deleted: the call ends
				break
			}
			if !seen[id] { // back to a step already passed: the menu repeats
				walk(nodes[id], p, seen)
			}
			return
		}
		b.hangup(n, strings.Join(p, " › "), nil)
	}
	walk = func(f *IVRFlowNode, path []string, passed map[string]bool) {
		if paths++; paths > ivrMaxPaths {
			return
		}
		seen := map[string]bool{f.ID: true}
		for k := range passed {
			seen[k] = true
		}
		exit := func(destType, target, step string) {
			p := path
			if step != "" {
				p = append(append([]string(nil), path...), step)
			}
			label := strings.Join(p, " › ")
			if destType == DestExtension && ivrVarRefRe.MatchString(target) {
				b.edge(n, b.dialedExtension(n).ID, label, nil)
				return
			}
			b.send(n, destType, target, label, nil)
		}
		if t, target, ok := IVRNodeDestination(f); ok {
			if t == DestVoicemail && target == "" {
				target = m.Extension // older nodes: the called number's mailbox
			}
			exit(t, target, "")
			return
		}
		switch f.Type {
		case IVRNodeGather:
			opts := IVRGatherOptions(f.Config)
			for _, o := range opts {
				step := "Key " + o.Digits
				if l := strings.TrimSpace(o.Label); l != "" {
					step += " " + l
				}
				if o.DestType != "" {
					exit(o.DestType, o.DestTarget, step)
				} else {
					follow(f, IVROptionPortPrefix+o.Digits, step, path, seen)
				}
			}
			if IVRConfigBool(f.Config, "directDial", false) {
				b.edge(n, b.dialedExtension(n).ID, strings.Join(append(append([]string(nil), path...), "Dials an extension"), " › "), nil)
			}
			if len(opts) == 0 {
				follow(f, "match", "Digits entered", path, seen)
			}
			follow(f, "timeout", "No key pressed", path, seen)
			follow(f, "invalid", "Invalid key", path, seen)
		case IVRNodeTimeCondition:
			name := ivrNodeName(f)
			var tc TimeCondition
			b.db.Where("tenant_id = ? AND id = ?", b.tenantID, IVRConfigInt(f.Config, "timeConditionId", 0)).Limit(1).Find(&tc)
			if tc.ID == 0 {
				n.problem("The menu checks a time condition that doesn't exist (%s).", name)
				follow(f, TimeStateNoMatch, "", path, seen)
				return
			}
			follow(f, TimeStateMatch, tc.Name+" matched", path, seen)
			follow(f, TimeStateNoMatch, tc.Name+" not matched", path, seen)
			if len(TimeConditionHolidayDates(b.db, &tc)) > 0 {
				follow(f, TimeStateHoliday, tc.Name+" holiday", path, seen)
			}
		case IVRNodeCondition:
			follow(f, "true", ivrNodeName(f)+" is true", path, seen)
			follow(f, "false", ivrNodeName(f)+" is false", path, seen)
		case IVRNodeWebRequest:
			follow(f, "success", "", path, seen)
			follow(f, "error", ivrNodeName(f)+" fails", path, seen)
		case IVRNodeSendSMS:
			follow(f, "sent", "", path, seen)
			follow(f, "error", ivrNodeName(f)+" fails", path, seen)
		case IVRNodeSpeech:
			follow(f, "recognized", "Speech recognized", path, seen)
			follow(f, "timeout", "Nothing said", path, seen)
			follow(f, "error", "Speech fails", path, seen)
		default:
			follow(f, "next", "", path, seen)
		}
	}
	walk(start, nil, nil)
	if paths > ivrMaxPaths {
		n.detail("Too many branches to show; open the menu to see them all")
	}
}

func (b *callMapBuilder) dialedExtension(from *CallMapNode) *CallMapNode {
	return b.node(CallMapNode{ID: "dialed@" + from.ID, Type: CallMapDialed, Label: "The extension they dial"}, nil)
}
