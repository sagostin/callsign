package models

import (
	"callsign/services/esl/route"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// Every "send the call to…" field (inbound numbers, IVR options and flow
// nodes, time conditions, call flows, ring group timeouts, queue exits)
// stores a destination type and a target. This file is the one list of
// types, the one place a pair becomes a FreeSWITCH action, and the one
// check that a target exists.

// Destination target kinds: what the target of a type is.
const (
	DestTargetEntity  = "entity"  // an item of the tenant, by extension number
	DestTargetMailbox = "mailbox" // a voicemail box number
	DestTargetNumber  = "number"  // any dialable number
	DestTargetNone    = "none"
	DestTargetFaxBox  = "fax_box" // a fax box, by id
)

// DestinationType is one kind of destination.
type DestinationType struct {
	Type   string    `json:"type"`
	Label  string    `json:"label"`
	Module ModuleKey `json:"module,omitempty"` // "" = always available
	Target string    `json:"target"`
}

var destinationTypes = []DestinationType{
	{Type: DestExtension, Label: "Extension", Target: DestTargetEntity},
	{Type: DestRingGroup, Label: "Ring group", Target: DestTargetEntity},
	{Type: DestQueue, Label: "Queue", Module: ModuleCallCenter, Target: DestTargetEntity},
	{Type: DestIVR, Label: "IVR menu", Target: DestTargetEntity},
	{Type: DestTimeCondition, Label: "Time condition", Target: DestTargetEntity},
	{Type: DestCallFlow, Label: "Call flow", Target: DestTargetEntity},
	{Type: DestConference, Label: "Conference", Module: ModuleConference, Target: DestTargetEntity},
	{Type: DestBridge, Label: "Bridge", Target: DestTargetEntity},
	{Type: DestVoicemail, Label: "Voicemail", Module: ModuleVoicemail, Target: DestTargetMailbox},
	{Type: DestFaxBox, Label: "Fax box", Module: ModuleFax, Target: DestTargetFaxBox},
	{Type: DestExternal, Label: "Outside number", Target: DestTargetNumber},
	{Type: DestHangup, Label: "Hang up", Target: DestTargetNone},
}

// DestinationTypes returns the registry.
func DestinationTypes() []DestinationType { return destinationTypes }

// LookupDestinationType returns a type by key.
func LookupDestinationType(t string) (DestinationType, bool) {
	for _, d := range destinationTypes {
		if d.Type == t {
			return d, true
		}
	}
	return DestinationType{}, false
}

// DestinationOption is one item a picker offers.
type DestinationOption struct {
	Value  string `json:"value"` // what is stored: the extension / mailbox number
	ID     uint   `json:"id"`    // older data may store this instead
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	// Aliases are other ways older data refers to the item (an IVR's uuid).
	Aliases []string `json:"aliases,omitempty"`
}

// DestinationChoice is a type with the tenant's items of that type.
type DestinationChoice struct {
	DestinationType
	Options []DestinationOption `json:"options"`
}

// destinationTable is the table and display column of an entity type.
func destinationTable(t string) (table, nameCol string, ok bool) {
	switch t {
	case DestExtension:
		return "extensions", "COALESCE(NULLIF(effective_caller_id_name, ''), TRIM(COALESCE(directory_first_name, '') || ' ' || COALESCE(directory_last_name, '')))", true
	case DestRingGroup:
		return "ring_groups", "name", true
	case DestQueue:
		return "queues", "name", true
	case DestIVR:
		return "ivr_menus", "name", true
	case DestTimeCondition:
		return "time_conditions", "name", true
	case DestCallFlow:
		return "call_flows", "name", true
	case DestConference:
		return "conferences", "name", true
	case DestBridge:
		return "bridges", "name", true
	case DestVoicemail:
		return "voicemail_boxes", "", true
	}
	return "", "", false
}

type destRow struct {
	ID        uint
	Extension string
	Name      string
}

func loadDestRows(db *gorm.DB, tenantID uint, t string) []destRow {
	table, nameCol, ok := destinationTable(t)
	if !ok {
		return nil
	}
	cols := "id, extension, '' AS name"
	if nameCol != "" {
		cols = "id, extension, " + nameCol + " AS name"
	}
	var rows []destRow
	db.Table(table).Select(cols).
		Where("tenant_id = ? AND enabled = ? AND deleted_at IS NULL AND extension <> ''", tenantID, true).
		Order("extension").Scan(&rows)
	return rows
}

// DestinationChoices lists the types a tenant can route to now (types of
// modules that are off are left out) with their items.
func DestinationChoices(db *gorm.DB, tenantID uint) []DestinationChoice {
	var out []DestinationChoice
	for _, t := range destinationTypes {
		if t.Module != "" && !ModuleEnabled(db, tenantID, t.Module) {
			continue
		}
		c := DestinationChoice{DestinationType: t, Options: []DestinationOption{}}
		if t.Target == DestTargetFaxBox {
			var boxes []FaxBox
			db.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("name").Find(&boxes)
			for _, b := range boxes {
				label := b.Name
				if b.DID != "" {
					label += " · " + b.DID
				}
				c.Options = append(c.Options, DestinationOption{Value: strconv.Itoa(int(b.ID)), ID: b.ID, Label: label})
			}
		}
		if t.Target == DestTargetEntity || t.Target == DestTargetMailbox {
			names := map[string]string{}
			uuids := map[uint]string{}
			if t.Type == DestIVR {
				var rows []struct {
					ID   uint
					UUID string
				}
				db.Table("ivr_menus").Select("id, CAST(uuid AS TEXT) AS uuid").Where("tenant_id = ?", tenantID).Scan(&rows)
				for _, r := range rows {
					uuids[r.ID] = r.UUID
				}
			}
			if t.Type == DestVoicemail {
				// A mailbox is labelled with its extension's name.
				for _, r := range loadDestRows(db, tenantID, DestExtension) {
					names[r.Extension] = r.Name
				}
			}
			for _, r := range loadDestRows(db, tenantID, t.Type) {
				name := r.Name
				if t.Type == DestVoicemail {
					name = names[r.Extension]
				}
				label := r.Extension
				if name != "" {
					label += " · " + name
				}
				opt := DestinationOption{Value: r.Extension, ID: r.ID, Label: label}
				if u := uuids[r.ID]; u != "" {
					opt.Aliases = []string{u}
				}
				c.Options = append(c.Options, opt)
			}
		}
		out = append(out, c)
	}
	return out
}

// DestinationAction is a dialplan application and its data.
type DestinationAction struct {
	App  string
	Data string
}

var dialableDest = regexp.MustCompile(`^\+?[0-9*#]+$`)

// ResolveDestination turns a type and target into an action in the
// tenant's own context. ok is false when the target doesn't exist; the
// action is then a hangup with UNALLOCATED_NUMBER, so a broken reference
// never falls through to something else. Items resolve to their extension,
// which the tenant's context routes (and which answers "unavailable" when
// its module is off).
func ResolveDestination(db *gorm.DB, tenantID uint, domain, destType, target string) (DestinationAction, bool) {
	target = strings.TrimSpace(target)
	transfer := func(ext string) DestinationAction {
		return DestinationAction{App: "transfer", Data: ext + " XML " + domain}
	}
	unallocated := DestinationAction{App: "hangup", Data: "UNALLOCATED_NUMBER"}
	switch destType {
	case DestExtension, DestRingGroup, DestQueue, DestIVR, DestTimeCondition, DestConference, DestCallFlow, DestBridge:
		if ext, ok := ResolveDestinationExtension(db, tenantID, destType, target); ok {
			return transfer(ext), true
		}
		if destType == DestExtension && dialableDest.MatchString(target) {
			return transfer(target), true // anything the tenant's context can route
		}
		return unallocated, false
	case DestVoicemail:
		box := strings.SplitN(target, "@", 2)[0]
		if box == "" {
			return unallocated, false
		}
		// vmdeposit-<mailbox> hands the call to CallSign's voicemail module.
		return transfer(route.VoicemailDepositExtension(box)), true
	case DestFaxBox:
		// faxbox-<id> hands the call to CallSign's fax module.
		if box, ok := faxBoxByRef(db, tenantID, target); ok {
			return transfer(route.FaxReceiveExtension(box.ID)), true
		}
		return unallocated, false
	case DestExternal:
		// The tenant's outbound routes pick the gateway and apply its
		// calling permissions.
		if dialableDest.MatchString(target) {
			return transfer(target), true
		}
		return unallocated, false
	case DestHangup:
		return DestinationAction{App: "hangup", Data: "NORMAL_CLEARING"}, true
	}
	if dialableDest.MatchString(target) {
		return transfer(target), true
	}
	return unallocated, false
}

// ValidateDestination checks a destination before it is saved. An empty
// type is allowed (no destination); custom is checked by the dialplan
// guard, not here.
func ValidateDestination(db *gorm.DB, tenantID uint, destType, target string) error {
	target = strings.TrimSpace(target)
	// custom is checked by the dialplan guard; playback (play a sound and
	// end) is an older type some time conditions still use.
	if destType == "" || destType == DestCustom || destType == "playback" {
		return nil
	}
	t, ok := LookupDestinationType(destType)
	if !ok {
		return fmt.Errorf("unknown destination type %q", destType)
	}
	switch t.Target {
	case DestTargetNone:
		return nil
	case DestTargetNumber:
		if !dialableDest.MatchString(target) {
			return fmt.Errorf("%s: %q is not a phone number", t.Label, target)
		}
		return nil
	case DestTargetFaxBox:
		if _, ok := faxBoxByRef(db, tenantID, target); !ok {
			return fmt.Errorf("Fax box %s doesn't exist in this tenant", target)
		}
		return nil
	case DestTargetMailbox:
		if target == "" {
			return fmt.Errorf("%s: choose a mailbox", t.Label)
		}
		var n int64
		db.Model(&VoicemailBox{}).Where("tenant_id = ? AND extension = ?", tenantID, strings.SplitN(target, "@", 2)[0]).Count(&n)
		if n == 0 {
			return fmt.Errorf("Voicemail box %s doesn't exist in this tenant", target)
		}
		return nil
	}
	if target == "" {
		return fmt.Errorf("%s: choose one", t.Label)
	}
	if _, ok := ResolveDestinationExtension(db, tenantID, destType, target); !ok {
		return fmt.Errorf("%s %s doesn't exist in this tenant", t.Label, target)
	}
	return nil
}

// DestinationUse is something that sends calls to a destination.
type DestinationUse struct {
	Kind  string `json:"kind"`
	ID    uint   `json:"id"`
	Name  string `json:"name"`
	Field string `json:"field"`
}

// DestinationUsage lists what in a tenant routes to the item of type and
// target (its extension number or id). Stored references may name the item
// by id or extension, so both are matched.
func DestinationUsage(db *gorm.DB, tenantID uint, destType, target string) []DestinationUse {
	refs := map[string]bool{strings.TrimSpace(target): true}
	if table, _, ok := destinationTable(destType); ok && destType != DestVoicemail {
		for _, r := range loadDestRows(db, tenantID, destType) {
			if r.Extension == target || strconv.Itoa(int(r.ID)) == target {
				refs[r.Extension] = true
				refs[strconv.Itoa(int(r.ID))] = true
			}
		}
		if destType == DestIVR {
			var uuids []string
			db.Table(table).Where("tenant_id = ? AND (extension = ? OR CAST(id AS TEXT) = ?)", tenantID, target, target).
				Pluck("CAST(uuid AS TEXT)", &uuids)
			for _, u := range uuids {
				refs[u] = true
			}
		}
	}
	delete(refs, "")
	matches := func(typ, value string) bool {
		return typ == destType && refs[strings.TrimSpace(value)]
	}

	var out []DestinationUse
	add := func(kind string, id uint, name, field string) {
		out = append(out, DestinationUse{Kind: kind, ID: id, Name: name, Field: field})
	}

	var numbers []Destination
	db.Where("tenant_id = ?", tenantID).Find(&numbers)
	for _, n := range numbers {
		if matches(n.DestinationType, n.DestinationTarget) {
			add("number", n.ID, n.DestinationNumber, "inbound destination")
		}
		for _, r := range n.CallerRules {
			if matches(r.DestinationType, r.DestinationTarget) {
				add("number", n.ID, n.DestinationNumber, "caller rule "+r.Name)
			}
		}
	}

	var groups []RingGroup
	db.Where("tenant_id = ?", tenantID).Find(&groups)
	for _, g := range groups {
		if matches(g.TimeoutDestinationType, g.TimeoutDestination) {
			add("ring_group", g.ID, g.Name, "timeout destination")
		}
	}

	var queues []Queue
	db.Where("tenant_id = ?", tenantID).Find(&queues)
	for _, q := range queues {
		if matches(q.ExitAction, q.ExitDestination) {
			add("queue", q.ID, q.Name, "exit destination")
		}
	}

	var conds []TimeCondition
	db.Where("tenant_id = ?", tenantID).Find(&conds)
	for _, c := range conds {
		for _, f := range []struct{ t, v, label string }{
			{c.MatchDestType, c.MatchDestValue, "when matched"},
			{c.NoMatchDestType, c.NoMatchDestValue, "otherwise"},
			{c.HolidayDestType, c.HolidayDestValue, "on holidays"},
		} {
			if matches(f.t, f.v) {
				add("time_condition", c.ID, c.Name, f.label)
			}
		}
	}

	var flows []CallFlow
	db.Where("tenant_id = ?", tenantID).Find(&flows)
	for _, f := range flows {
		for _, d := range f.Destinations {
			if matches(d.DestType, d.DestValue) {
				add("call_flow", f.ID, f.Name, "mode "+d.Label)
			}
		}
	}

	var rules []DefaultOutboundRoute
	db.Where("tenant_id = ?", tenantID).Find(&rules)
	for _, r := range rules {
		if r.Action == RouteInside && matches(r.DestType, r.DestTarget) {
			add("routing_rule", r.ID, r.Name, "destination")
		}
		if r.TimeConditionID != nil && matches(DestTimeCondition, strconv.Itoa(int(*r.TimeConditionID))) {
			add("routing_rule", r.ID, r.Name, "hours")
		}
	}

	var menus []IVRMenu
	db.Where("tenant_id = ?", tenantID).Find(&menus)
	menuNames := map[uint]string{}
	for _, m := range menus {
		menuNames[m.ID] = m.Name
		// The visual flow: destination nodes, menu keys, time condition nodes.
		for _, r := range IVRFlowDestinations(&m.FlowData) {
			if matches(r.Type, r.Target) {
				add("ivr", m.ID, m.Name, r.Field)
			}
		}
	}
	var opts []IVRMenuOption
	db.Where("tenant_id = ?", tenantID).Find(&opts)
	for _, o := range opts {
		if matches(IVROptionDestType(o.Action), o.ActionParam) {
			add("ivr", o.IVRMenuID, menuNames[o.IVRMenuID], "key "+o.Digits)
		}
	}
	return out
}

// IVROptionDestType maps an IVR option's action to a destination type
// ("transfer" sends to an extension).
func IVROptionDestType(action string) string {
	switch action {
	case IVRActionTransfer, "extension":
		return DestExtension
	case IVRActionIVR:
		return DestIVR
	}
	return action
}

// faxBoxByRef finds an enabled fax box of the tenant by id, or by its
// extension.
// FaxBoxByID finds an enabled fax box of the tenant.
func FaxBoxByID(db *gorm.DB, tenantID, id uint) (FaxBox, bool) {
	var box FaxBox
	err := db.Where("id = ? AND tenant_id = ? AND enabled = ?", id, tenantID, true).First(&box).Error
	return box, err == nil
}

func faxBoxByRef(db *gorm.DB, tenantID uint, ref string) (FaxBox, bool) {
	var box FaxBox
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return box, false
	}
	q := db.Where("tenant_id = ? AND enabled = ?", tenantID, true)
	if id, err := strconv.ParseUint(ref, 10, 64); err == nil {
		if q.Session(&gorm.Session{}).Where("id = ?", id).First(&box).Error == nil {
			return box, true
		}
	}
	if q.Where("extension = ?", ref).First(&box).Error == nil {
		return box, true
	}
	return box, false
}
