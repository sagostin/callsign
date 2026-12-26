package models

import (
	"regexp"
	"strconv"
	"strings"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Where an inbound number (or any "send the call to…" field) goes is stored as
// a destination type and a target, never as a FreeSWITCH action string. The
// server turns the pair into an action for the tenant's own context, so a
// number can only reach things inside its tenant.

// Destination types an inbound number can route to.
const (
	DestExtension     = "extension"
	DestRingGroup     = "ring_group"
	DestQueue         = "queue"
	DestIVR           = "ivr"
	DestTimeCondition = "time_condition"
	DestConference    = "conference"
	DestCallFlow      = "call_flow"
	DestBridge        = "bridge"
	DestVoicemail     = "voicemail"
	DestFaxBox        = "fax_box"
	DestExternal      = "external"
	DestHangup        = "hangup"
	DestCustom        = "custom" // raw "app data", checked by the dialplan guard
)

// ResolveDestinationExtension returns the extension number that reaches a
// tenant's ring group, queue, IVR, time condition, conference or call flow.
// The target may be the item's id or its extension number. ok is false when
// the target doesn't exist in this tenant.
func ResolveDestinationExtension(db *gorm.DB, tenantID uint, destType, target string) (string, bool) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", false
	}
	var table interface{}
	switch destType {
	case DestRingGroup:
		table = &RingGroup{}
	case DestQueue:
		table = &Queue{}
	case DestIVR:
		table = &IVRMenu{}
	case DestTimeCondition:
		table = &TimeCondition{}
	case DestConference:
		table = &Conference{}
	case DestCallFlow:
		table = &CallFlow{}
	case DestBridge:
		table = &Bridge{}
	case DestExtension:
		var ext Extension
		if db.Where("tenant_id = ? AND (extension = ? OR number_alias = ?)", tenantID, target, target).
			First(&ext).Error == nil {
			return ext.Extension, true
		}
		return "", false
	default:
		return "", false
	}

	var exts []string
	if id, err := strconv.ParseUint(target, 10, 64); err == nil {
		db.Model(table).Where("tenant_id = ? AND id = ?", tenantID, id).Pluck("extension", &exts)
		if len(exts) == 1 && exts[0] != "" {
			return exts[0], true
		}
	}
	exts = nil
	db.Model(table).Where("tenant_id = ? AND extension = ?", tenantID, target).Pluck("extension", &exts)
	if len(exts) > 0 && exts[0] != "" {
		return exts[0], true
	}
	// IVR menus are also referred to by UUID.
	if destType == DestIVR {
		db.Model(table).Where("tenant_id = ? AND uuid::text = ?", tenantID, target).Pluck("extension", &exts)
		if len(exts) > 0 && exts[0] != "" {
			return exts[0], true
		}
	}
	return "", false
}

var legacyTransfer = regexp.MustCompile(`^transfer\s+(\S+)(\s+XML\s+\S+)?$`)

// ParseLegacyDestinationAction reads the action strings older screens stored
// ("transfer 1001 XML default", "menu 3 default", "queue 2 default",
// "voicemail 1001@default", or a bare "1001") back into a type and target.
// Anything else is kept as a custom action.
func ParseLegacyDestinationAction(destType, action string) (string, string) {
	action = strings.TrimSpace(action)
	if action == "" {
		return destType, ""
	}
	if destType == "" {
		destType = DestExtension
	}
	fields := strings.Fields(action)
	switch {
	case legacyTransfer.MatchString(action):
		t := legacyTransfer.FindStringSubmatch(action)[1]
		if strings.HasPrefix(t, "vmdeposit-") {
			return DestVoicemail, strings.TrimPrefix(t, "vmdeposit-")
		}
		return destType, t
	case fields[0] == "menu" || fields[0] == "ivr":
		if len(fields) > 1 {
			return DestIVR, fields[1]
		}
	case fields[0] == "queue" || fields[0] == "callcenter":
		if len(fields) > 1 {
			return DestQueue, strings.SplitN(fields[1], "@", 2)[0]
		}
	case fields[0] == "voicemail":
		if len(fields) > 1 {
			// "voicemail 1001@d" or mod_voicemail's "default <domain> 1001"
			box := fields[len(fields)-1]
			return DestVoicemail, strings.SplitN(box, "@", 2)[0]
		}
	case fields[0] == "hangup":
		return DestHangup, ""
	case len(fields) == 1:
		// A bare target, as the Routing page's "add number" saved it.
		t := fields[0]
		if i := strings.Index(t, ":"); i > 0 { // "ivr:main_menu"
			return t[:i], t[i+1:]
		}
		return destType, t
	}
	return DestCustom, ""
}

// NormalizeDestination fills DestinationTarget from a legacy action and clears
// the action unless the destination is custom, so only one of them is ever in
// effect.
func NormalizeDestination(d *Destination) {
	if d.DestinationType == DestCustom {
		d.DestinationTarget = ""
		return
	}
	if d.DestinationTarget == "" && d.DestinationAction != "" {
		typ, target := ParseLegacyDestinationAction(d.DestinationType, d.DestinationAction)
		d.DestinationType = typ
		d.DestinationTarget = target
		if typ == DestCustom {
			return
		}
	}
	if d.DestinationType == "" && d.DestinationTarget != "" {
		d.DestinationType = DestExtension
	}
	d.DestinationAction = ""
}

// MigrateDestinationTargets converts numbers saved with an action string into
// type + target. Custom actions are left as they are.
func MigrateDestinationTargets(db *gorm.DB) {
	var dests []Destination
	db.Where("(destination_target IS NULL OR destination_target = '') AND destination_action <> '' AND destination_type <> ?", DestCustom).
		Find(&dests)
	n := 0
	for i := range dests {
		NormalizeDestination(&dests[i])
		if err := db.Model(&Destination{}).Where("id = ?", dests[i].ID).Updates(map[string]interface{}{
			"destination_type":   dests[i].DestinationType,
			"destination_target": dests[i].DestinationTarget,
			"destination_action": dests[i].DestinationAction,
		}).Error; err == nil {
			n++
		}
	}
	if n > 0 {
		log.Infof("Inbound numbers: %d moved from action strings to type + target", n)
	}
}
