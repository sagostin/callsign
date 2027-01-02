package backup

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"callsign/models"
)

// Destinations ("send the call to…") are stored as a type and a target.
// The target is usually an extension number, which import must leave
// alone, but it may be a row's id: always for a fax box and a flow's time
// condition node, and in older data for the other items. Which one it is
// depends on the tenant's own rows, as in models.ResolveDestination: an id
// first, then a number.
//
// Export doesn't mark them as referenced: a destination never leads
// outside its tenant, so a number that happens to be the id of another
// tenant's row must not put that row's name in the manifest.

// destinationTables is the table a type's target may be an id of.
// Extensions, mailboxes and outside numbers are never stored by id.
var destinationTables = map[string]string{
	models.DestRingGroup:     "ring_groups",
	models.DestQueue:         "queues",
	models.DestIVR:           "ivr_menus",
	models.DestTimeCondition: "time_conditions",
	models.DestCallFlow:      "call_flows",
	models.DestConference:    "conferences",
	models.DestBridge:        "bridges",
	models.DestFaxBox:        "fax_boxes",
}

// destinationColumns are the type and target columns of each table.
// models.DestinationUsage reads the same places.
var destinationColumns = map[string][][2]string{
	"destinations": {{"destination_type", "destination_target"}},
	"ring_groups":  {{"timeout_destination_type", "timeout_destination"}},
	"queues":       {{"exit_action", "exit_destination"}},
	"time_conditions": {{"match_dest_type", "match_dest_value"}, {"no_match_dest_type", "no_match_dest_value"},
		{"holiday_dest_type", "holiday_dest_value"}},
	"ivr_menu_options":        {{"action", "action_param"}},
	"default_outbound_routes": {{"dest_type", "dest_target"}},
}

// destinationLists are the JSON columns that hold a list of objects with a
// destination each: the column, then its type and target keys.
var destinationLists = map[string][3]string{
	"destinations": {"caller_rules", "destination_type", "destination_target"},
	"call_flows":   {"destinations", "dest_type", "dest_value"},
}

// flowNodeTargets are the flow nodes that lead to one type of item, with
// the config key of their target.
var flowNodeTargets = map[string][2]string{
	models.IVRNodeQueue:         {models.DestQueue, "queueId"},
	models.IVRNodeRingGroup:     {models.DestRingGroup, "groupId"},
	models.IVRNodeIVRMenu:       {models.DestIVR, "menuId"},
	models.IVRNodeTimeCondition: {models.DestTimeCondition, "timeConditionId"},
}

// destinationIDs tells the targets that are ids from those that are
// numbers, by the rows of the export.
type destinationIDs struct {
	ids     map[string]map[uint64]bool // table → ids calls can be sent to
	idle    map[string]map[uint64]bool // table → ids that are off or have no number
	numbers map[string]map[string]bool // table → extension numbers
}

func newDestinationIDs(rows map[string][]map[string]interface{}) *destinationIDs {
	d := &destinationIDs{ids: map[string]map[uint64]bool{}, idle: map[string]map[uint64]bool{}, numbers: map[string]map[string]bool{}}
	for _, t := range destinationTables {
		d.numbers[t] = map[string]bool{}
		for _, r := range rows[t] {
			ext, _ := r["extension"].(string)
			answers := ext != ""
			if t == "fax_boxes" {
				answers = !isOff(r["enabled"])
			}
			if ext != "" && answers {
				d.numbers[t][ext] = true
			}
			if id, ok := toID(r["id"]); ok {
				if answers {
					mark(d.ids, t, id)
				} else {
					mark(d.idle, t, id)
				}
			}
		}
	}
	return d
}

// isOff reads a boolean column, however the export's database gave it.
func isOff(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return !x
	case json.Number:
		return x == "0"
	}
	return false
}

// id reads a target as an id, 0 when it can't be one. ok says that it names
// a row that way: it does before it names one by number, unless calls
// can't be sent to that row. byID is set where only an id is read.
func (d *destinationIDs) id(table, target string, byID bool) (id uint64, ok bool) {
	id, err := strconv.ParseUint(target, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, d.ids[table][id] || (d.idle[table][id] && (byID || !d.numbers[table][target]))
}

// kept lists, per table, the targets that stay as they are but could be
// read as an id. No row may get one of them as its new id, or it would
// take the calls.
func (d *destinationIDs) kept(rows map[string][]map[string]interface{}) map[string]map[uint64]bool {
	out := map[string]map[uint64]bool{}
	for t, list := range rows {
		for _, r := range list {
			eachDestination(t, r, func(table, target string, byID bool) (string, bool) {
				if id, ok := d.id(table, target, byID); id > 0 && !ok {
					mark(out, table, id)
				}
				return "", false
			})
		}
	}
	return out
}

// renumber moves a row's destinations to the new ids.
func (d *destinationIDs) renumber(t string, r map[string]interface{}, ids map[string]map[uint64]uint64) {
	eachDestination(t, r, func(table, target string, byID bool) (string, bool) {
		old, ok := d.id(table, target, byID)
		if !ok {
			return "", false
		}
		return strconv.FormatUint(ids[table][old], 10), true
	})
}

// eachDestination calls visit with each destination of a row that may be
// stored by id: the table it's in, and the target. byID is set where only
// an id is read. The target is replaced when visit returns true.
func eachDestination(t string, r map[string]interface{}, visit func(table, target string, byID bool) (string, bool)) {
	// one visits the target at key in m; numbers stay numbers.
	one := func(m map[string]interface{}, destType, key string, byID bool) bool {
		table := destinationTables[destType]
		if table == "" {
			return false
		}
		var target string
		num, isNumber := m[key].(json.Number)
		if isNumber {
			target = num.String()
		} else {
			str, _ := m[key].(string)
			target = strings.TrimSpace(str)
		}
		if target == "" {
			return false
		}
		n, ok := visit(table, target, byID)
		if !ok {
			return false
		}
		if isNumber {
			m[key] = json.Number(n)
		} else {
			m[key] = n
		}
		return true
	}
	pair := func(m map[string]interface{}, typeKey, key string) bool {
		typ, _ := m[typeKey].(string)
		return one(m, typ, key, false)
	}

	for _, c := range destinationColumns[t] {
		typ, _ := r[c[0]].(string)
		if t == "ivr_menu_options" {
			typ = models.IVROptionDestType(typ)
		}
		one(r, typ, c[1], false)
	}
	if l, ok := destinationLists[t]; ok {
		editJSON(r, l[0], func(v interface{}) bool {
			changed := false
			for _, m := range objects(v) {
				changed = pair(m, l[1], l[2]) || changed
			}
			return changed
		})
	}
	if t != "ivr_menus" {
		return
	}
	editJSON(r, "flow_data", func(v interface{}) bool {
		flow, _ := v.(map[string]interface{})
		changed := false
		for _, n := range objects(flow["nodes"]) {
			config, _ := n["config"].(map[string]interface{})
			kind, _ := n["type"].(string)
			switch kind {
			case models.IVRNodeTransfer:
				changed = pair(config, "destType", "destTarget") || changed
			case models.IVRNodeGather:
				for _, o := range objects(config["options"]) {
					changed = pair(o, "destType", "destTarget") || changed
				}
			default:
				if d, ok := flowNodeTargets[kind]; ok {
					changed = one(config, d[0], d[1], kind == models.IVRNodeTimeCondition) || changed
				}
			}
		}
		return changed
	})
}

// renumberConditions moves what a call handling rule's conditions name (a time
// condition, number list or holiday list) to the new ids. One that didn't
// come along becomes 0, which no call matches.
func renumberConditions(r map[string]interface{}, ids map[string]map[uint64]uint64) {
	editJSON(r, "conditions", func(v interface{}) bool {
		changed := false
		for _, m := range objects(v) {
			typ, _ := m["type"].(string)
			table := models.SavedConditionTable(typ)
			old, err := strconv.ParseUint(strings.TrimSpace(fmt.Sprint(m["value"])), 10, 64)
			if table == "" || err != nil { // or a holiday list by name
				continue
			}
			m["value"], changed = strconv.FormatUint(ids[table][old], 10), true
		}
		return changed
	})
}

// renumberSkills moves the skill that caller rules, flow steps and menu keys
// ask for to the new ids.
func renumberSkills(t string, r map[string]interface{}, ids map[string]map[uint64]uint64) {
	one := func(m map[string]interface{}, key string) bool {
		old, err := strconv.ParseUint(strings.TrimSpace(fmt.Sprint(m[key])), 10, 64)
		if err != nil || old == 0 {
			return false
		}
		if id := ids["queue_skills"][old]; id != 0 {
			m[key] = json.Number(strconv.FormatUint(id, 10))
		} else {
			m[key] = nil
		}
		return true
	}
	switch t {
	case "destinations":
		editJSON(r, "caller_rules", func(v interface{}) bool {
			changed := false
			for _, m := range objects(v) {
				changed = one(m, "queue_skill_id") || changed
			}
			return changed
		})
	case "ivr_menus":
		editJSON(r, "flow_data", func(v interface{}) bool {
			flow, _ := v.(map[string]interface{})
			changed := false
			for _, n := range objects(flow["nodes"]) {
				config, _ := n["config"].(map[string]interface{})
				if config == nil {
					continue
				}
				changed = one(config, "queueSkillId") || changed
				for _, o := range objects(config["options"]) {
					changed = one(o, "queueSkillId") || changed
				}
			}
			return changed
		})
	}
}

// renumberGreetings moves the greetings a rule's voicemail steps play to the
// new ids. One that didn't come along (a shared recording is this server's
// own) goes, and the mailbox's own greeting plays.
func renumberGreetings(r map[string]interface{}, ids map[string]map[uint64]uint64) {
	editJSON(r, "steps", func(v interface{}) bool {
		changed := false
		for _, m := range objects(v) {
			ref, _ := m["greeting"].(string)
			kind, old := models.GreetingRef(ref)
			table := map[string]string{"recording": "media_files", "greeting": "greeting_scripts"}[kind]
			if table == "" {
				continue
			}
			if id := ids[table][old]; id != 0 {
				m["greeting"] = fmt.Sprintf("%s:%d", kind, id)
			} else {
				delete(m, "greeting")
			}
			changed = true
		}
		return changed
	})
}

// objects are the objects in a JSON list.
func objects(v interface{}) []map[string]interface{} {
	list, _ := v.([]interface{})
	var out []map[string]interface{}
	for _, x := range list {
		if m, ok := x.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	return out
}

// editJSON changes a JSON column, exported as text or as JSON. It's written
// back only when edit changed it, keeping numbers exact.
func editJSON(r map[string]interface{}, col string, edit func(v interface{}) bool) {
	str, isText := r[col].(string)
	if !isText {
		edit(r[col]) // decoded with the row, and changed in place
		return
	}
	dec := json.NewDecoder(strings.NewReader(str))
	dec.UseNumber()
	var v interface{}
	if dec.Decode(&v) != nil || !edit(v) {
		return
	}
	if b, err := json.Marshal(v); err == nil {
		r[col] = string(b)
	}
}
