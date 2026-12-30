package models

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// The tenant admin's setup checklist (FEATURE_PARITY_PLAN.md section 4):
// what a working tenant needs, computed from live data, each item linking
// to the page that fixes it.

// Checklist item states.
const (
	CheckDone    = "done"
	CheckTodo    = "todo"
	CheckWarning = "warning" // set up, but something is broken
	CheckUnknown = "unknown" // can't tell (e.g. FreeSWITCH not connected)
)

// ChecklistItem is one setup step.
type ChecklistItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	// Link is the tenant admin page that fixes it, relative to the tenant's
	// admin root (e.g. "extensions").
	Link       string `json:"link"`
	LinkLabel  string `json:"link_label"`
	SystemOnly bool   `json:"system_only,omitempty"` // only a system admin can fix it
}

// ChecklistInputs are facts the model can't read from the database.
type ChecklistInputs struct {
	// Registrations is how many phones and apps are signed in to the
	// tenant's domain; -1 when FreeSWITCH can't be asked.
	Registrations int
	// EmailReady is whether a mail server (system or tenant) is configured.
	EmailReady bool
}

func plural(n int64, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// TenantChecklist computes the setup checklist for a tenant.
func TenantChecklist(db *gorm.DB, tenantID uint, in ChecklistInputs) ([]ChecklistItem, error) {
	var tenant Tenant
	if err := db.First(&tenant, tenantID).Error; err != nil {
		return nil, err
	}
	var items []ChecklistItem

	// Extensions
	var exts int64
	db.Model(&Extension{}).Where("tenant_id = ? AND enabled = ?", tenantID, true).Count(&exts)
	ext := ChecklistItem{ID: "extensions", Title: "Create extensions", Link: "extensions", LinkLabel: "Extensions"}
	if exts > 0 {
		ext.Status, ext.Detail = CheckDone, plural(exts, "extension", "extensions")
	} else {
		ext.Status, ext.Detail = CheckTodo, "Every person or phone needs an extension."
	}
	items = append(items, ext)

	// A phone signed in
	reg := ChecklistItem{ID: "registered", Title: "Sign in a phone or app", Link: "devices", LinkLabel: "Devices"}
	switch {
	case in.Registrations < 0:
		reg.Status, reg.Detail = CheckUnknown, "The phone system isn't reachable right now, so sign-ins can't be checked."
	case in.Registrations > 0:
		reg.Status, reg.Detail = CheckDone, plural(int64(in.Registrations), "phone or app is", "phones and apps are")+" signed in."
	default:
		reg.Status, reg.Detail = CheckTodo, "No phone or app is signed in yet. Provision a desk phone or sign in to the softphone."
	}
	items = append(items, reg)

	// Inbound numbers and where they go
	var numbers []Destination
	db.Where("tenant_id = ?", tenantID).Find(&numbers)
	num := ChecklistItem{ID: "numbers", Title: "Route your phone numbers", Link: "routing", LinkLabel: "DIDs & Routing"}
	var broken []string
	enabled := 0
	for _, n := range numbers {
		if !n.Enabled {
			continue
		}
		enabled++
		if n.DestinationType == "" || n.DestinationType == DestCustom && strings.TrimSpace(n.DestinationAction) == "" {
			broken = append(broken, n.DestinationNumber+" (no destination)")
			continue
		}
		if err := ValidateDestination(db, tenantID, n.DestinationType, n.DestinationTarget); err != nil {
			broken = append(broken, n.DestinationNumber+" ("+err.Error()+")")
		}
		for _, r := range n.CallerRules {
			if err := ValidateDestination(db, tenantID, r.DestinationType, r.DestinationTarget); err != nil {
				broken = append(broken, n.DestinationNumber+" (caller rule "+r.Name+": "+err.Error()+")")
			}
		}
	}
	switch {
	case enabled == 0:
		num.Status, num.Detail = CheckTodo, "No inbound numbers yet. Ask your provider to assign one, then choose where it rings."
	case len(broken) > 0:
		num.Status, num.Detail = CheckWarning, "Calls to these numbers go nowhere: "+strings.Join(broken, "; ")
	default:
		num.Status, num.Detail = CheckDone, plural(int64(enabled), "number rings", "numbers ring")+" somewhere that exists."
	}
	items = append(items, num)

	// Business hours
	var tcs int64
	db.Model(&TimeCondition{}).Where("tenant_id = ? AND enabled = ?", tenantID, true).Count(&tcs)
	bh := ChecklistItem{ID: "business_hours", Title: "Set business hours", Link: "time-conditions", LinkLabel: "Time Conditions"}
	if tcs > 0 {
		bh.Status, bh.Detail = CheckDone, plural(tcs, "time condition", "time conditions")+" set."
	} else {
		bh.Status, bh.Detail = CheckTodo, "Without one, calls ring the same way day and night."
	}
	items = append(items, bh)

	// Voicemail email (only while voicemail is on)
	if ModuleEnabled(db, tenantID, ModuleVoicemail) {
		vm := ChecklistItem{ID: "voicemail_email", Title: "Email voicemail to people", Link: "voicemail-manager", LinkLabel: "Voicemail"}
		var noAddr int64
		db.Model(&VoicemailBox{}).
			Joins("LEFT JOIN extensions e ON e.tenant_id = voicemail_boxes.tenant_id AND e.extension = voicemail_boxes.extension AND e.deleted_at IS NULL").
			Joins("LEFT JOIN users u ON u.id = e.user_id").
			Where("voicemail_boxes.tenant_id = ? AND voicemail_boxes.enabled = ? AND COALESCE(voicemail_boxes.email, '') = '' AND COALESCE(u.email, '') = ''", tenantID, true).
			Count(&noAddr)
		switch {
		case !in.EmailReady:
			vm.Status, vm.Detail = CheckTodo, "No mail server is set up, so voicemail can't be emailed. Set one in Settings → SMTP / Email."
			vm.Link, vm.LinkLabel = "settings?section=smtp", "SMTP settings"
		case noAddr > 0:
			vm.Status, vm.Detail = CheckWarning, plural(noAddr, "mailbox has", "mailboxes have")+" no email address and no user with one."
		default:
			vm.Status, vm.Detail = CheckDone, "A mail server is set up and every mailbox has an address."
		}
		items = append(items, vm)
	}

	// Outbound calling and caller ID
	var routes int64
	db.Model(&DefaultOutboundRoute{}).Where("enabled = ? AND only_picked = ? AND tenant_id IS NULL", true, false).Count(&routes)
	var settings struct {
		FallbackCallerID string `json:"fallback_caller_id"`
	}
	json.Unmarshal([]byte(tenant.Settings), &settings)
	var noCID int64
	db.Model(&Extension{}).Where("tenant_id = ? AND enabled = ? AND COALESCE(outbound_caller_id_number, '') = ''", tenantID, true).
		Where("profile_id IS NULL OR profile_id NOT IN (?)", db.Model(&ExtensionProfile{}).Select("id").Where("tenant_id = ? AND outbound_caller_id_number <> ''", tenantID)).Count(&noCID)
	out := ChecklistItem{ID: "outbound", Title: "Make outside calls", Link: "settings?section=general", LinkLabel: "Caller ID settings"}
	switch {
	case routes == 0:
		out.Status, out.Detail, out.SystemOnly = CheckTodo, "There's no outbound route on this system yet; a system admin needs to add a trunk and route.", true
	case strings.TrimSpace(settings.FallbackCallerID) == "" && noCID > 0:
		out.Status, out.Detail = CheckWarning, plural(noCID, "extension has", "extensions have")+" no outbound caller ID and the tenant has no fallback caller ID, so carriers may reject their calls."
	default:
		out.Status, out.Detail = CheckDone, "Outbound routes exist and every extension has a caller ID."
	}
	items = append(items, out)

	// E911
	var locs int64
	db.Model(&Location{}).Where("tenant_id = ? AND address1 <> ''", tenantID).Count(&locs)
	e911 := ChecklistItem{ID: "e911", Title: "Add an emergency (E911) address", Link: "settings?section=locations", LinkLabel: "Locations"}
	if locs > 0 && EmergencyAlertsOf(db, tenantID).Empty() {
		e911.Status, e911.Detail = CheckWarning, plural(locs, "address", "addresses")+" on file, but nobody is told when someone dials an emergency number."
	} else if locs > 0 {
		e911.Status, e911.Detail = CheckDone, plural(locs, "address", "addresses")+" on file."
	} else {
		e911.Status, e911.Detail = CheckTodo, "Emergency services need an address for calls from this tenant."
	}
	items = append(items, e911)

	// A working route for emergency calls
	places, err := EmergencyPlaces(db, tenantID)
	if err != nil {
		return nil, err
	}
	sos := ChecklistItem{ID: "emergency_route", Title: "Emergency calls have a route", Status: CheckDone, Link: "settings?section=locations", LinkLabel: "Locations",
		Detail: strings.Join(TenantCountry(db, tenantID).EmergencyNumbersDialled(), " and ") + " can be called."}
	if gaps := EmergencyGaps(places); len(gaps) > 0 {
		sos.Status, sos.SystemOnly = CheckWarning, true
		sos.Detail = "Calls to " + strings.Join(gaps, ", ") + " don't go anywhere. Your provider has to give them a route."
	}
	items = append(items, sos)

	// Two-step sign-in
	items = append(items, twoStepItem(db, tenantID))

	return items, nil
}

// twoStepItem says whether two-step sign-in is required, and who still
// has to set it up.
func twoStepItem(db *gorm.DB, tenantID uint) ChecklistItem {
	it := ChecklistItem{ID: "two_step", Title: "Require two-step sign-in", Link: "settings?section=defaults", LinkLabel: "Sign-in settings"}
	req := TwoStepRequirement(db, tenantID)
	if req == TwoStepOff || req == "" {
		it.Status, it.Detail = CheckTodo, "A code from an authenticator app stops a stolen password from being enough. Require it for admins at least."
		return it
	}
	admins, others := TwoStepMissing(db, tenantID, req)
	who := "Required for tenant admins"
	if req == TwoStepEveryone {
		who = "Required for everyone"
	}
	switch {
	case admins+others == 0:
		it.Status, it.Detail = CheckDone, who+", and everyone it covers has set it up."
	default:
		var parts []string
		if admins > 0 {
			parts = append(parts, plural(admins, "admin", "admins"))
		}
		if others > 0 {
			parts = append(parts, plural(others, "other account", "other accounts"))
		}
		it.Status = CheckWarning
		it.Detail = fmt.Sprintf("%s. %s haven't set it up yet: they can only set it up when they next sign in.", who, strings.Join(parts, " and "))
	}
	return it
}
