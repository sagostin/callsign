package models

import (
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// FeatureCodeModule represents a selectable group of related feature codes.
// During tenant setup, admins pick which modules to enable. Enabled modules
// have their feature codes written into the tenant's feature_codes table,
// and the dialplan is regenerated on the next FreeSWITCH fetch.
type FeatureCodeModule string

const (
	FCModuleVoicemail   FeatureCodeModule = "voicemail"
	FCModuleCallForward FeatureCodeModule = "call_forward"
	FCModuleDND         FeatureCodeModule = "dnd"
	FCModuleCallFlow    FeatureCodeModule = "call_flow"
	FCModuleParking     FeatureCodeModule = "parking"
	FCModulePickup      FeatureCodeModule = "pickup"
	FCModuleIntercom    FeatureCodeModule = "intercom"
	FCModulePaging      FeatureCodeModule = "paging"
	FCModuleRecording   FeatureCodeModule = "recording"
	FCModuleTransfer    FeatureCodeModule = "transfer"
	FCModuleSpeedDial   FeatureCodeModule = "speed_dial"
	FCModuleConference  FeatureCodeModule = "conference"
	FCModuleQueue       FeatureCodeModule = "queue"
	FCModuleCallerID    FeatureCodeModule = "caller_id"
	FCModuleMonitor     FeatureCodeModule = "monitor"
	FCModuleHotDesk     FeatureCodeModule = "hot_desk"
	FCModuleFollowMe    FeatureCodeModule = "follow_me"
	FCModuleDirectory   FeatureCodeModule = "directory"
	FCModuleWakeup      FeatureCodeModule = "wakeup"
	FCModuleAudioTest   FeatureCodeModule = "audio_test"
)

// featureCodeTemplate defines a single code within a module
type featureCodeTemplate struct {
	Code        string
	CodeRegex   string // Optional regex for variable codes like *70XX
	Name        string
	Description string
	Action      FeatureCodeAction
	ActionData  string
	Function    string        // typed feature function (feature_functions.go)
	Params      FeatureParams // its options
	Order       int
}

// moduleDefinition groups templates under a module name
type moduleDefinition struct {
	Module      FeatureCodeModule
	Label       string // Human-readable name
	Description string
	Templates   []featureCodeTemplate
}

// allModules defines every available feature code module and its default codes.
// Tenants can enable any subset. Once provisioned, codes can be customized.
var allModules = []moduleDefinition{
	{
		Module:      FCModuleVoicemail,
		Label:       "Voicemail",
		Description: "Check voicemail, direct-to-voicemail deposit",
		Templates: []featureCodeTemplate{
			{Code: "*97", Name: "Check Own Voicemail", Action: FCActionVoicemail, Function: FnVoicemailCheck,
				Params: FeatureParams{"mailbox": "own", "pin": "always"}, Order: 10},
			{Code: "*98", Name: "Check Any Voicemail", Action: FCActionVoicemail, Function: FnVoicemailCheck,
				Params: FeatureParams{"mailbox": "ask", "pin": "always"}, Order: 11},
			{Code: "*99", CodeRegex: `^\*99(\d+)$`, Name: "Leave Voicemail", Action: FCActionVoicemail, Function: FnVoicemailDeposit,
				Params: FeatureParams{"mailbox": "from_digits", "greeting": "play", "instructions": "mailbox"}, Order: 12},
		},
	},
	{
		Module:      FCModuleCallerID,
		Label:       "Caller ID",
		Description: "Hide caller ID on one call, call back the last caller",
		Templates: []featureCodeTemplate{
			{Code: "*67", CodeRegex: `^\*67(\d+)$`, Name: "Hide Caller ID", Action: FCActionCallerIDBlock, Function: FnCallerIDBlock,
				Params: FeatureParams{"number": "from_digits"}, Order: 15},
			{Code: "*69", Name: "Call Return", Action: FCActionCallReturn, Function: FnCallReturn, Order: 16},
		},
	},
	{
		Module:      FCModuleMonitor,
		Label:       "Call Monitoring",
		Description: "Listen to, whisper on or barge into an extension's call (needs the Monitor calls permission)",
		Templates: []featureCodeTemplate{
			{Code: "*33", CodeRegex: `^\*33(\d+)$`, Name: "Listen to Call", Action: FCActionMonitor, Function: FnMonitorListen,
				Params: FeatureParams{"extension": "from_digits"}, Order: 17},
			{Code: "*34", CodeRegex: `^\*34(\d+)$`, Name: "Whisper on Call", Action: FCActionMonitor, Function: FnMonitorWhisper,
				Params: FeatureParams{"extension": "from_digits"}, Order: 18},
			{Code: "*35", CodeRegex: `^\*35(\d+)$`, Name: "Barge into Call", Action: FCActionMonitor, Function: FnMonitorBarge,
				Params: FeatureParams{"extension": "from_digits"}, Order: 19},
		},
	},
	{
		Module:      FCModuleHotDesk,
		Label:       "Hot Desking",
		Description: "Log in and out of shared phones as your extension",
		Templates: []featureCodeTemplate{
			{Code: "*50", CodeRegex: `^\*50(\d+)$`, Name: "Hot Desk Log In", Action: FCActionHotDesk, Function: FnHotDeskLogin,
				Params: FeatureParams{"extension": "from_digits"}, Order: 13},
			{Code: "*51", Name: "Hot Desk Log Out", Action: FCActionHotDesk, Function: FnHotDeskLogout, Order: 14},
		},
	},
	{
		Module:      FCModuleCallForward,
		Label:       "Call Forwarding",
		Description: "Enable/disable unconditional call forwarding",
		Templates: []featureCodeTemplate{
			{Code: "*72", Name: "Enable Call Forward", Action: FCActionCallForward, ActionData: "enable", Order: 20},
			{Code: "*73", Name: "Disable Call Forward", Action: FCActionCallForward, ActionData: "disable", Order: 21},
		},
	},
	{
		Module:      FCModuleFollowMe,
		Label:       "Follow Me",
		Description: "Turn follow me on and off from the phone",
		Templates: []featureCodeTemplate{
			{Code: "*21", Name: "Toggle Follow Me", Action: FCActionFollowMe, Function: FnFollowMeSet,
				Params: FeatureParams{"mode": "toggle"}, Order: 22},
		},
	},
	{
		Module:      FCModuleDND,
		Label:       "Do Not Disturb",
		Description: "Toggle DND status with BLF presence update",
		Templates: []featureCodeTemplate{
			{Code: "*78", Name: "Enable DND", Action: FCActionDND, ActionData: "enable", Order: 30},
			{Code: "*79", Name: "Disable DND", Action: FCActionDND, ActionData: "disable", Order: 31},
		},
	},
	{
		Module:      FCModuleCallFlow,
		Label:       "Call Flow / Day-Night",
		Description: "Toggle day/night mode for call routing",
		Templates: []featureCodeTemplate{
			// *67 is "hide my number" on North American phones (see
			// FCModuleCallerID), so call flows switch on *28.
			{Code: "*28", Name: "Toggle Call Flow", Action: FCActionCallFlowToggle, Order: 40},
		},
	},
	{
		Module:      FCModuleParking,
		Label:       "Call Parking",
		Description: "Valet park, directed park, and park retrieval",
		Templates: []featureCodeTemplate{
			{Code: "*56", Name: "Valet Park", Action: FCActionPark, Function: FnParkAuto,
				Params: FeatureParams{"lot": "default", "announce": "yes"}, Order: 50},
			{Code: "*57", CodeRegex: `^\*57(\d{2})$`, Name: "Park to Slot", Action: FCActionParkSlot, Order: 51},
			{Code: "*58", CodeRegex: `^\*58(\d{2})$`, Name: "Retrieve from Slot", Action: FCActionParkRetrieve, Order: 52},
		},
	},
	{
		Module:      FCModulePickup,
		Label:       "Call Pickup",
		Description: "Pick up a ringing call from a group or specific extension",
		Templates: []featureCodeTemplate{
			{Code: "*8", Name: "Group Pickup", Action: FCActionPickup, Order: 60},
			{Code: "**", CodeRegex: `^\*\*(\d+)$`, Name: "Directed Pickup", Action: FCActionPickup, ActionData: "directed", Order: 61},
		},
	},
	{
		Module:      FCModuleIntercom,
		Label:       "Intercom",
		Description: "Auto-answer intercom to a specific extension",
		Templates: []featureCodeTemplate{
			{Code: "*80", CodeRegex: `^\*80(\d+)$`, Name: "Intercom", Action: FCActionIntercom, Order: 70},
		},
	},
	{
		Module:      FCModulePaging,
		Label:       "Paging",
		Description: "Page a group of extensions",
		Templates: []featureCodeTemplate{
			{Code: "*81", Name: "Page Group", Action: FCActionPageGroup, Order: 80},
		},
	},
	{
		Module:      FCModuleRecording,
		Label:       "Call Recording",
		Description: "Record a call while you're on it, or turn automatic recording of your calls on and off",
		Templates: []featureCodeTemplate{
			{Code: "*82", Name: "Enable Recording", Action: FCActionRecord, ActionData: "enable", Order: 90},
			{Code: "*83", Name: "Disable Recording", Action: FCActionRecord, ActionData: "disable", Order: 91},
			{Code: "*3", Name: "Record This Call", Action: FCActionRecord, Function: FnRecordingCall, Order: 92},
		},
	},
	{
		Module:      FCModuleTransfer,
		Label:       "Transfer",
		Description: "Blind and attended transfer",
		Templates: []featureCodeTemplate{
			{Code: "*1", Name: "Blind Transfer", Action: FCActionTransfer, ActionData: "blind", Order: 100},
			{Code: "*2", Name: "Attended Transfer", Action: FCActionTransfer, ActionData: "attended", Order: 101},
		},
	},
	{
		Module:      FCModuleSpeedDial,
		Label:       "Speed Dial",
		Description: "Single-digit speed dial codes",
		Templates: []featureCodeTemplate{
			{Code: "*0", CodeRegex: `^\*0(\d)$`, Name: "Speed Dial", Action: FCActionSpeedDial, Order: 110},
		},
	},
	{
		Module:      FCModuleConference,
		Label:       "Conference Bridges",
		Description: "Conference bridge access codes",
		Templates: []featureCodeTemplate{
			{Code: "*85", Name: "Start Conference", Action: FCActionConference, Order: 120},
		},
	},
	{
		Module:      FCModuleDirectory,
		Label:       "Dial by Name",
		Description: "Find a colleague by spelling their name on the keypad",
		Templates: []featureCodeTemplate{
			{Code: "*411", Name: "Dial by Name", Action: FCActionDirectory, Function: FnDirectory,
				Params: FeatureParams{"search_by": "either"}, Order: 125},
		},
	},
	{
		Module:      FCModuleWakeup,
		Label:       "Wake-up Calls",
		Description: "Set or cancel a wake-up call from the phone",
		Templates: []featureCodeTemplate{
			{Code: "*925", Name: "Wake-up Call", Action: FCActionWakeup, Function: FnScheduleWakeup,
				Params: FeatureParams{"confirm": "yes"}, Order: 127},
		},
	},
	{
		Module:      FCModuleAudioTest,
		Label:       "Audio Tests",
		Description: "Check a phone's sound: hear yourself back, the hold music or a test tone",
		Templates: []featureCodeTemplate{
			{Code: "*43", Name: "Echo Test", Action: FCActionAudioTest, Function: FnAudioTest,
				Params: FeatureParams{"test": "echo"}, Order: 140},
			{Code: "*44", Name: "Hold Music Test", Action: FCActionAudioTest, Function: FnAudioTest,
				Params: FeatureParams{"test": "music"}, Order: 141},
			{Code: "*45", Name: "Tone Test", Action: FCActionAudioTest, Function: FnAudioTest,
				Params: FeatureParams{"test": "tone"}, Order: 142},
		},
	},
	{
		Module:      FCModuleQueue,
		Label:       "Call Queue / Agent",
		Description: "Agent login/logout for call queues",
		Templates: []featureCodeTemplate{
			{Code: "*90", Name: "Agent Login", Action: FCActionQueueLogin, Order: 130},
			{Code: "*91", Name: "Agent Logout", Action: FCActionQueueLogout, Order: 131},
			{Code: "*22", Name: "Agent Log In / Out", Action: FCActionQueueToggle, Function: FnQueueToggle,
				Params: FeatureParams{"mode": "toggle"}, Order: 132},
		},
	},
}

// ========== Public API ==========

// FeatureCodeModuleInfo is returned by the API for module listing
type FeatureCodeModuleInfo struct {
	Module      FeatureCodeModule `json:"module"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Enabled     bool              `json:"enabled"`
	CodeCount   int               `json:"code_count"` // Number of codes in this module
}

// ListAvailableModules returns all available feature code modules with their
// enabled status for a given tenant.
func ListAvailableModules(db *gorm.DB, tenantID uint) []FeatureCodeModuleInfo {
	// Get currently provisioned modules for this tenant
	enabledModules := make(map[string]bool)
	var codes []FeatureCode
	db.Where("tenant_id = ?", tenantID).Select("action, action_data").Find(&codes)

	// Determine which modules are enabled by checking if any code from
	// each module exists for this tenant
	for _, m := range allModules {
		for _, t := range m.Templates {
			for _, c := range codes {
				if c.Action == t.Action {
					enabledModules[string(m.Module)] = true
				}
			}
		}
	}

	var result []FeatureCodeModuleInfo
	for _, m := range allModules {
		result = append(result, FeatureCodeModuleInfo{
			Module:      m.Module,
			Label:       m.Label,
			Description: m.Description,
			Enabled:     enabledModules[string(m.Module)],
			CodeCount:   len(m.Templates),
		})
	}
	return result
}

// ProvisionFeatureCodes creates feature codes for the specified modules for a tenant.
// If the tenant already has codes for a module, those are skipped (not overwritten).
// Pass nil or empty for modules to provision ALL modules.
func ProvisionFeatureCodes(db *gorm.DB, tenantID uint, modules []FeatureCodeModule) error {
	// Build set of requested modules
	requested := make(map[FeatureCodeModule]bool)
	if len(modules) == 0 {
		// Provision all modules
		for _, m := range allModules {
			requested[m.Module] = true
		}
	} else {
		for _, m := range modules {
			requested[m] = true
		}
	}

	return db.Transaction(func(tx *gorm.DB) error {
		for _, mod := range allModules {
			if !requested[mod.Module] {
				continue
			}

			for _, tmpl := range mod.Templates {
				// Skip if this code already exists for this tenant
				var count int64
				tx.Model(&FeatureCode{}).
					Where("tenant_id = ? AND code = ?", tenantID, tmpl.Code).
					Count(&count)
				if count > 0 {
					continue
				}

				fc := FeatureCode{
					TenantID:    &tenantID,
					Code:        tmpl.Code,
					CodeRegex:   tmpl.CodeRegex,
					Name:        tmpl.Name,
					Description: tmpl.Description,
					Action:      tmpl.Action,
					ActionData:  tmpl.ActionData,
					Function:    tmpl.Function,
					Params:      copyParams(tmpl.Params),
					Order:       tmpl.Order,
					Enabled:     true,
				}
				if fc.Function == "" {
					if fnKey, params := fc.TypedFunction(); fnKey != "" {
						fc.Function, fc.Params, fc.ActionData = fnKey, params, ""
					}
				}
				if err := tx.Create(&fc).Error; err != nil {
					return fmt.Errorf("failed to create feature code %s for tenant %d: %w",
						tmpl.Code, tenantID, err)
				}
			}
		}
		return nil
	})
}

// DeprovisionFeatureCodes removes all feature codes for specified modules.
// Passing nil removes ALL feature codes for the tenant.
func DeprovisionFeatureCodes(db *gorm.DB, tenantID uint, modules []FeatureCodeModule) error {
	if len(modules) == 0 {
		// Remove all feature codes for tenant
		return db.Where("tenant_id = ?", tenantID).Delete(&FeatureCode{}).Error
	}

	// Collect all action types belonging to the requested modules
	actions := make(map[FeatureCodeAction]bool)
	for _, mod := range allModules {
		for _, m := range modules {
			if mod.Module == m {
				for _, t := range mod.Templates {
					actions[t.Action] = true
				}
			}
		}
	}

	var actionList []FeatureCodeAction
	for a := range actions {
		actionList = append(actionList, a)
	}

	return db.Where("tenant_id = ? AND action IN ?", tenantID, actionList).Delete(&FeatureCode{}).Error
}

// GetModuleForAction maps a feature code action to its parent module
func GetModuleForAction(action FeatureCodeAction) FeatureCodeModule {
	for _, mod := range allModules {
		for _, t := range mod.Templates {
			if t.Action == action {
				return mod.Module
			}
		}
	}
	return ""
}

func copyParams(p FeatureParams) FeatureParams {
	out := FeatureParams{}
	for k, v := range p {
		out[k] = v
	}
	return out
}

// MigrateVoicemailFeatureCodes moves voicemail codes onto typed functions.
// Safe to run on every startup.
//   - Codes with action "voicemail" and no function become "voicemail.check",
//     with ActionData ("check_own", "check_any", a mailbox) turned into params.
//   - Tenants with voicemail codes but no deposit code get *99<mailbox>,
//     which used to be hard-coded in the dialplan for every tenant.
func MigrateVoicemailFeatureCodes(db *gorm.DB) error {
	var legacy []FeatureCode
	if err := db.Where("action = ? AND (function IS NULL OR function = '')", FCActionVoicemail).
		Find(&legacy).Error; err != nil {
		return err
	}
	for _, fc := range legacy {
		params := legacyVoicemailParams(fc.ActionData)
		if err := db.Model(&FeatureCode{}).Where("id = ?", fc.ID).
			UpdateColumns(map[string]interface{}{
				"function":    FnVoicemailCheck,
				"params":      params,
				"action_data": "",
			}).Error; err != nil {
			return err
		}
	}

	var tenantIDs []uint
	if err := db.Model(&FeatureCode{}).
		Where("action = ? AND tenant_id IS NOT NULL", FCActionVoicemail).
		Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return err
	}
	for _, tid := range tenantIDs {
		var n int64
		db.Model(&FeatureCode{}).
			Where("tenant_id = ? AND (function = ? OR code = ?)", tid, FnVoicemailDeposit, "*99").
			Count(&n)
		if n > 0 {
			continue
		}
		tenantID := tid
		fc := FeatureCode{
			TenantID:  &tenantID,
			Code:      "*99",
			CodeRegex: `^\*99(\d+)$`,
			Name:      "Leave Voicemail",
			Function:  FnVoicemailDeposit,
			Params:    FeatureParams{"mailbox": "from_digits"},
			Order:     12,
			Enabled:   true,
		}
		if err := db.Create(&fc).Error; err != nil {
			return fmt.Errorf("deposit code for tenant %d: %w", tid, err)
		}
	}
	if len(legacy) > 0 || len(tenantIDs) > 0 {
		log.Infof("Voicemail feature codes: %d moved to typed functions", len(legacy))
	}
	return nil
}

// MigrateFeatureCodeFunctions stores every code that still uses the old
// action + action_data form as a typed function (see TypedFunction). Safe
// to run on every startup; codes with no typed form (Lua)
// are left alone. Params aren't re-validated: a legacy code that was
// incomplete before (a webhook without a URL) stays incomplete, and shows
// as such in the editor.
func MigrateFeatureCodeFunctions(db *gorm.DB) error {
	var legacy []FeatureCode
	if err := db.Where("function IS NULL OR function = ''").Find(&legacy).Error; err != nil {
		return err
	}
	moved := 0
	for i := range legacy {
		fc := &legacy[i]
		fnKey, params := fc.TypedFunction()
		if fnKey == "" {
			continue
		}
		fn, _ := LookupFeatureFunction(fnKey)
		if err := db.Model(&FeatureCode{}).Where("id = ?", fc.ID).
			UpdateColumns(map[string]interface{}{
				"function":    fnKey,
				"params":      params,
				"action":      fn.Action,
				"action_data": "",
			}).Error; err != nil {
			return err
		}
		moved++
	}
	if moved > 0 {
		log.Infof("Feature codes: %d moved to typed functions", moved)
	}
	return nil
}

// MigrateMonitorFeatureCodes gives every tenant *33 / *34 / *35 (listen,
// whisper, barge), once. Codes a tenant already uses are left alone; only
// extensions with the Monitor calls permission can use them.
func MigrateMonitorFeatureCodes(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_monitor_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleMonitor}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateFollowMeFeatureCodes gives every tenant *21 (toggle follow me),
// once, leaving a code a tenant already uses.
func MigrateFollowMeFeatureCodes(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_follow_me_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleFollowMe}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateDirectoryFeatureCode gives every tenant *411 (dial by name),
// once, leaving a code a tenant already uses.
func MigrateDirectoryFeatureCode(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_directory_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleDirectory}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateAudioTestFeatureCodes gives every tenant *43 / *44 / *45 (echo,
// hold music and tone tests), once, leaving codes a tenant already uses.
func MigrateAudioTestFeatureCodes(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_audio_test_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleAudioTest}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateRecordCallFeatureCode gives every tenant that has the recording codes
// *3 (record during a call), once, leaving a code a tenant already uses.
func MigrateRecordCallFeatureCode(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_record_call_v1", func(tx *gorm.DB) error {
		var tenants []uint
		if err := tx.Model(&FeatureCode{}).Where("action = ? AND tenant_id IS NOT NULL", FCActionRecord).
			Distinct().Pluck("tenant_id", &tenants).Error; err != nil {
			return err
		}
		for _, id := range tenants {
			var n int64
			tx.Model(&FeatureCode{}).Where("tenant_id = ? AND code = ?", id, "*3").Count(&n)
			if n > 0 {
				continue
			}
			tid := id
			if err := tx.Create(&FeatureCode{TenantID: &tid, Code: "*3", Name: "Record This Call", Action: FCActionRecord,
				Function: FnRecordingCall, Params: FeatureParams{}, Order: 92, Enabled: true}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateQueueToggleFeatureCode gives every tenant *22 (agent log in /
// out), once, leaving a code a tenant already uses.
func MigrateQueueToggleFeatureCode(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_queue_toggle_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleQueue}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateHotDeskFeatureCodes gives every tenant *50 / *51 (hot desk log
// in, log out), once, leaving codes a tenant already uses.
func MigrateHotDeskFeatureCodes(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_hot_desk_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleHotDesk}); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrateCallerIDFeatureCodes gives every tenant *67 (hide caller ID) and
// *69 (call return), once. Call flows used to switch on *67; they move to
// *28 unless the tenant already uses *28, in which case *67 stays theirs.
func MigrateCallerIDFeatureCodes(db *gorm.DB) error {
	return RunOnce(db, "feature_codes_caller_id_v1", func(tx *gorm.DB) error {
		var tenants []Tenant
		if err := tx.Select("id").Find(&tenants).Error; err != nil {
			return err
		}
		for _, t := range tenants {
			var flows []FeatureCode
			tx.Where("tenant_id = ? AND code = ? AND action = ?", t.ID, "*67", FCActionCallFlowToggle).Find(&flows)
			var taken int64
			tx.Model(&FeatureCode{}).Where("tenant_id = ? AND code = ?", t.ID, "*28").Count(&taken)
			for _, fc := range flows {
				if taken > 0 {
					break
				}
				up := map[string]interface{}{"code": "*28"}
				if fc.CodeRegex != "" {
					up["code_regex"] = strings.ReplaceAll(fc.CodeRegex, `\*67`, `\*28`)
				}
				if err := tx.Model(&FeatureCode{}).Where("id = ?", fc.ID).UpdateColumns(up).Error; err != nil {
					return err
				}
			}
			if err := ProvisionFeatureCodes(tx, t.ID, []FeatureCodeModule{FCModuleCallerID}); err != nil {
				return err
			}
		}
		return nil
	})
}
