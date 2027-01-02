package models

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Where a sound or a playlist is played, so it isn't deleted from under
// what plays it.

type soundUse struct {
	table, kind, name string // name: the column that names the row
	columns           []string
	json              []string // columns with sounds inside JSON
}

var soundUses = []soundUse{
	{"ivr_menus", "IVR menu", "name", []string{"greet_long", "greet_short", "invalid_sound", "exit_sound", "transfer_sound", "ringback"}, []string{"flow_data"}},
	{"queues", "Queue", "name", []string{"moh_sound", "announce_sound", "join_sound"}, []string{"survey_questions"}},
	{"ring_groups", "Ring group", "name", []string{"greeting_path", "music_on_hold", "ringback_tone"}, nil},
	{"conferences", "Conference", "name", []string{"music_on_hold", "enter_sound", "exit_sound"}, nil},
	{"page_groups", "Page group", "name", []string{"ringback_tone"}, nil},
	{"call_flows", "Call flow", "name", []string{"toggle_sound"}, nil},
	{"broadcast_campaigns", "Call broadcast", "name", []string{"play"}, nil},
	{"wakeup_calls", "Scheduled call to", "extension", []string{"prompt"}, nil},
	{"feature_codes", "Feature code", "code", []string{"action_data"}, []string{"params"}},
	{"call_handling_rules", "Call handling rule", "name", []string{"action_target"}, []string{"action_params"}},
	{"voicemail_boxes", "Mailbox", "extension", []string{"greeting_path"}, nil},
	{"audio_phrases", "Phrase", "name", nil, []string{"pieces"}},
	{"destinations", "Number", "destination_number", []string{"destination_action"}, nil},
}

// SoundUses lists what plays ref (a path, or local_stream://…), such as
// `IVR menu "Main"`.
func SoundUses(db *gorm.DB, ref string) []string {
	if ref == "" {
		return nil
	}
	var out []string
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(ref)
	add := func(kind string, q *gorm.DB, u soundUse, prefix string) {
		var where []string
		var args []interface{}
		for _, c := range u.columns {
			// On its own, or an application's argument.
			where = append(where, prefix+c+` = ?`, prefix+c+` LIKE ? ESCAPE '\'`, prefix+c+` LIKE ? ESCAPE '\'`, prefix+c+` LIKE ? ESCAPE '\'`)
			args = append(args, ref, "% "+esc, "% "+esc+" %", "%"+esc+"!%")
		}
		for _, c := range u.json {
			where = append(where, `CAST(`+prefix+c+` AS TEXT) LIKE ? ESCAPE '\'`)
			args = append(args, `%"`+esc+`"%`)
		}
		var names []string
		q.Where("("+strings.Join(where, " OR ")+")", args...).Order(u.name).Limit(50).Pluck(u.name, &names)
		for _, n := range names {
			out = append(out, fmt.Sprintf("%s %q", kind, n))
		}
	}
	for _, u := range soundUses {
		if db.Migrator().HasTable(u.table) {
			add(u.kind, db.Table(u.table).Where("deleted_at IS NULL"), u, "")
		}
	}
	if db.Migrator().HasTable("dialplan_details") {
		add("Dial plan", db.Table("dialplans").Where("dialplans.deleted_at IS NULL").
			Joins("JOIN dialplan_details d ON d.dialplan_uuid = dialplans.uuid").Distinct(),
			soundUse{name: "dialplan_name", columns: []string{"action_data"}}, "d.")
	}
	return out
}

// UsedBy phrases SoundUses for a refusal, "" when nothing does.
func UsedBy(uses []string) string {
	if len(uses) == 0 {
		return ""
	}
	more := ""
	if n := len(uses) - 5; n > 0 {
		uses, more = uses[:5], fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(uses, ", ") + more
}
