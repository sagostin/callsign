package models

import (
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// outsideNumberRE is a number outside the PBX: 7+ digits, optionally +.
var outsideNumberRE = regexp.MustCompile(`^\+?\d{7,}$`)

// CallDirectionOf is a call's direction from the PBX's side, for call
// records. FreeSWITCH's own "direction" is the leg's (every call a phone
// places is "inbound" to FreeSWITCH), so it isn't used:
//   - inbound: the call arrived on a number (the public context, which
//     sets call_direction=inbound);
//   - outbound: it left by a gateway, or dialled an outside number (a
//     barred or unrouted attempt counts);
//   - local: everything else, extension to extension, feature codes and
//     calls the PBX places to extensions.
//
// Records stored without a context (before it was read from the caller
// profile) count a call from an outside number as inbound.
func CallDirectionOf(callDirection, context, gateway, bridgedTo, caller, dest string) CallDirection {
	switch {
	case callDirection == "inbound" || context == "public":
		return CallDirectionInbound
	case context == "" && outsideNumberRE.MatchString(caller):
		return CallDirectionInbound
	case gateway != "" || strings.Contains(bridgedTo, "sofia/gateway/") || outsideNumberRE.MatchString(dest):
		return CallDirectionOutbound
	}
	return CallDirectionLocal
}

// RepairCallRecords fixes records stored before CallDirectionOf, once: a
// "+" stored as a space (the upload was decoded as a query string) goes
// back to "+", and every direction is worked out again.
func RepairCallRecords(db *gorm.DB) error {
	return RunOnce(db, "call_records_plus_direction_v2", func(tx *gorm.DB) error {
		for _, col := range []string{"destination_number", "caller_id_number", "dialed_number"} {
			if err := tx.Exec("UPDATE call_records SET " + col + " = '+' || substr(" + col + ", 2) WHERE " + col + " LIKE ' %'").Error; err != nil {
				return err
			}
		}
		var rows []CallRecord
		if err := tx.Select("id", "direction", "context", "gateway_name", "bridged_to", "caller_id_number", "destination_number").Find(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			// No call_direction was stored, and older rows have no context.
			d := CallDirectionOf("", r.Context, r.GatewayName, r.BridgedTo, r.CallerIDNumber, r.DestinationNumber)
			if d != r.Direction {
				if err := tx.Model(&CallRecord{}).Where("id = ?", r.ID).UpdateColumn("direction", d).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
