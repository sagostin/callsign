package models

import (
	"sort"
	"strings"

	"gorm.io/gorm"
)

// Extensions, devices and apps are separate things:
//
//   - An Extension is a number and an identity (a person, a room, a shared line).
//     It has its own SIP credentials, so a phone set up by hand can register as
//     the extension itself.
//   - A Device is hardware the tenant owns. It has zero or more lines, and each
//     line points at an extension. A device with no lines is unassigned (spare,
//     or a common-area phone waiting for hot desking); a device with lines for
//     several extensions serves several people (reception, shared desk). The same
//     extension can appear on several devices. Device.UserID only records who the
//     device is issued to; it never decides what rings.
//   - A ClientRegistration is one softphone or app instance signed in as an
//     extension. Softphones and apps need the "softphone" module on for the
//     tenant and SoftphoneEnabled on the extension.
//
// Calling an extension rings every endpoint it has: phones that register as the
// extension itself, devices that register with their own credentials (d_<mac>)
// and have a line for it, and its softphones and apps. ExtensionEndpoints lists
// them and ExtensionDialString turns them into the user's dial-string, so every
// path that bridges user/<ext>@<domain> (call control, ring groups, queues,
// dialplan XML) rings the same set.

// EndpointKind groups endpoints the way people think about them.
type EndpointKind string

const (
	EndpointKindDesk      EndpointKind = "desk"      // desk phone, ATA, door phone
	EndpointKindSoftphone EndpointKind = "softphone" // web or desktop softphone
	EndpointKindMobile    EndpointKind = "mobile"    // mobile app
)

// Endpoint is one SIP registration identity that rings for an extension, other
// than the extension's own.
type Endpoint struct {
	RegistrationUser string       `json:"registration_user"`
	Kind             EndpointKind `json:"kind"`
	Label            string       `json:"label"`
	// Exactly one of DeviceID / ClientRegistrationID is set.
	DeviceID             *uint `json:"device_id,omitempty"`
	DeviceLineID         *uint `json:"device_line_id,omitempty"`
	LineNumber           int   `json:"line_number,omitempty"`
	ClientRegistrationID *uint `json:"client_registration_id,omitempty"`
	wake                 uint  // its PushSubscription, if it can be woken
}

// line types that make the device ring for the line's extension; BLF and speed
// dial keys only watch or dial it.
var ringingLineTypes = []string{"line", "shared", ""}

// SoftphoneAllowed reports whether an extension may use softphones and apps:
// the tenant's softphone module must be on, and the extension must not have
// them turned off.
func SoftphoneAllowed(db *gorm.DB, ext *Extension) bool {
	if ext.SoftphoneEnabled != nil && !*ext.SoftphoneEnabled {
		return false
	}
	return ModuleEnabled(db, ext.TenantID, ModuleSoftphone)
}

// ExtensionEndpoints lists the endpoints that ring for an extension besides its
// own registration, in a stable order (devices by name and line, then apps).
func ExtensionEndpoints(db *gorm.DB, ext *Extension) ([]Endpoint, error) {
	var out []Endpoint

	type devRow struct {
		DeviceID         uint
		Name             string
		Model            string
		RegistrationUser string
		LineID           uint
		LineNumber       int
		Label            string
	}
	var rows []devRow
	err := db.Table("device_lines").
		Select("devices.id AS device_id, devices.name, devices.model, devices.registration_user, device_lines.id AS line_id, device_lines.line_number, device_lines.label").
		Joins("JOIN devices ON devices.id = device_lines.device_id AND devices.deleted_at IS NULL").
		Where("device_lines.extension_id = ? AND device_lines.enabled = ? AND devices.enabled = ? AND devices.tenant_id = ?",
			ext.ID, true, true, ext.TenantID).
		Where("device_lines.line_type IN ?", ringingLineTypes).
		Order("devices.name, devices.id, device_lines.line_number").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.RegistrationUser == "" {
			continue
		}
		r := r
		label := r.Name
		if label == "" {
			label = r.Model
		}
		out = append(out, Endpoint{
			RegistrationUser: r.RegistrationUser,
			Kind:             EndpointKindDesk,
			Label:            label,
			DeviceID:         &r.DeviceID,
			DeviceLineID:     &r.LineID,
			LineNumber:       r.LineNumber,
		})
	}

	if SoftphoneAllowed(db, ext) {
		var regs []ClientRegistration
		err := db.Where("extension_id = ? AND tenant_id = ? AND enabled = ? AND endpoint_type IN ?",
			ext.ID, ext.TenantID, true,
			[]EndpointType{EndpointTypeWebClient, EndpointTypeDesktopApp, EndpointTypeMobileApp}).
			Order("id").Find(&regs).Error
		if err != nil {
			return nil, err
		}
		for _, r := range regs {
			r := r
			kind := EndpointKindSoftphone
			if r.EndpointType == EndpointTypeMobileApp {
				kind = EndpointKindMobile
			}
			label := r.DeviceLabel
			if label == "" {
				label = string(r.EndpointType)
			}
			out = append(out, Endpoint{
				RegistrationUser:     r.RegistrationUser,
				Kind:                 kind,
				Label:                label,
				ClientRegistrationID: &r.ID,
			})
		}
		if len(regs) > 0 {
			markWakes(db, ext, out)
		}
	}
	return out, nil
}

// ExtensionDialString builds the directory dial-string for an extension: its own
// registrations plus every endpoint's, rung together. Presence stays on the
// extension so BLF lamps light whichever endpoint answers. vars are set on
// the leg too (see InCallVars).
func ExtensionDialString(extension, domain string, endpoints []Endpoint, vars ...[2]string) string {
	users := []string{extension}
	seen := map[string]bool{extension: true}
	for _, e := range endpoints {
		if e.RegistrationUser == "" || seen[e.RegistrationUser] {
			continue
		}
		seen[e.RegistrationUser] = true
		users = append(users, e.RegistrationUser)
	}
	return UsersDialString(extension, domain, users, vars, WakeLegs(endpoints)...)
}

// UsersDialString rings some of an extension's registrations together, and
// any other legs with them.
func UsersDialString(extension, domain string, users []string, vars [][2]string, more ...string) string {
	parts := make([]string, len(users))
	for i, u := range users {
		parts[i] = "${sofia_contact(" + u + "@" + domain + ")}"
	}
	return legLead(extension, domain, vars) + strings.Join(append(parts, more...), ",")
}

// ContactDialString rings one address an extension is signed in from.
func ContactDialString(extension, domain, contact string, vars [][2]string) string {
	return legLead(extension, domain, vars) + contact
}

// legLead sets the variables of every leg after it.
func legLead(extension, domain string, vars [][2]string) string {
	if len(vars) > 0 {
		return dialVars(append([][2]string{{"presence_id", extension + "@" + domain}}, vars...))
	}
	return "{presence_id=" + extension + "@" + domain + "}"
}

// DevicePrimaryExtension returns the extension a device that registers with its
// own credentials calls out as: the extension on its lowest-numbered line, or,
// for a device with no lines, the first extension of the person it's issued to.
func DevicePrimaryExtension(db *gorm.DB, device *Device) (*Extension, error) {
	var line DeviceLine
	err := db.Where("device_id = ? AND enabled = ? AND extension_id IS NOT NULL AND line_type IN ?",
		device.ID, true, ringingLineTypes).
		Order("line_number").First(&line).Error
	if err == nil {
		var ext Extension
		if err := db.Where("id = ? AND tenant_id = ? AND enabled = ?", *line.ExtensionID, device.TenantID, true).
			First(&ext).Error; err == nil {
			return &ext, nil
		}
	}
	if device.UserID != nil {
		var ext Extension
		if err := db.Where("user_id = ? AND tenant_id = ? AND enabled = ?", *device.UserID, device.TenantID, true).
			Order("extension").First(&ext).Error; err == nil {
			return &ext, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

// DeviceExtensionNumbers returns the extension numbers whose endpoint set a
// device line change affects, for cache flushing.
func DeviceExtensionNumbers(db *gorm.DB, extensionIDs []uint) []string {
	if len(extensionIDs) == 0 {
		return nil
	}
	var nums []string
	db.Model(&Extension{}).Where("id IN ?", extensionIDs).Pluck("extension", &nums)
	sort.Strings(nums)
	return nums
}
