package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/transcription"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// =====================
// Extensions
// =====================

func (h *Handler) ListExtensions(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListExtensions: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var extensions []models.Extension
	query := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c))

	// Search filter
	if tag := c.Query("tag"); tag != "" {
		query = models.WhereTag(query, tag)
	}
	if search := c.Query("search"); search != "" {
		query = query.Where("extension LIKE ? OR effective_caller_id_name LIKE ?", "%"+search+"%", "%"+search+"%")
	}

	if err := query.Find(&extensions).Error; err != nil {
		h.logError("API", "ListExtensions: Failed to fetch extensions", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch extensions"})
	}

	// The other areas' forms pick from this list: names and numbers do.
	if !middleware.CanAdmin(c, models.AreaExtensions, models.AccessView) {
		for i, e := range extensions {
			extensions[i] = models.Extension{ID: e.ID, UUID: e.UUID, TenantID: e.TenantID, Extension: e.Extension, Enabled: e.Enabled,
				EffectiveCallerIDName: e.EffectiveCallerIDName, DirectoryFirstName: e.DirectoryFirstName, DirectoryLastName: e.DirectoryLastName}
		}
	}

	return c.JSON(fiber.Map{"data": extensions})
}

func (h *Handler) CreateExtension(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateExtension: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	// Use a struct that accepts password from JSON
	var input struct {
		Extension               string `json:"extension"`
		Password                string `json:"password"`
		WebPassword             string `json:"web_password"`
		DisplayName             string `json:"display_name"`
		Email                   string `json:"email"`
		VoicemailPin            string `json:"voicemail_pin"`
		ProfileID               *uint  `json:"profile_id"`
		Enabled                 bool   `json:"enabled"`
		EffectiveCallerIDName   string `json:"effective_caller_id_name"`
		EffectiveCallerIDNumber string `json:"effective_caller_id_number"`
		OutboundCallerIDName    string `json:"outbound_caller_id_name"`
		OutboundCallerIDNumber  string `json:"outbound_caller_id_number"`
		EmergencyCallerIDName   string `json:"emergency_caller_id_name"`
		EmergencyCallerIDNumber string `json:"emergency_caller_id_number"`
		// The admin extension page sends these names.
		DirectoryFirstName    string `json:"directory_first_name"`
		DirectoryLastName     string `json:"directory_last_name"`
		DirectoryVisible      *bool  `json:"directory_visible"`
		DirectoryExtenVisible *bool  `json:"directory_exten_visible"`
		VoicemailMailTo       string `json:"voicemail_mail_to"`
		VoicemailEnabled      *bool  `json:"voicemail_enabled"`
		// Call permissions, used when the extension has no profile.
		TollAllow        string   `json:"toll_allow"`
		RecordInbound    *bool    `json:"record_inbound"`
		RecordOutbound   *bool    `json:"record_outbound"`
		PortalDisabled   bool     `json:"portal_disabled"`
		MonitorCalls     bool     `json:"monitor_calls"`
		Tags             []string `json:"tags"`
		ClassOfServiceID *uint    `json:"class_of_service_id"`
		LocationID       *uint    `json:"location_id"`
		SiteID           *uint    `json:"site_id"`

		MaxCalls         json.RawMessage `json:"max_calls"`
		MaxPhones        json.RawMessage `json:"max_phones"`
		AllowedAddresses *string         `json:"allowed_addresses"`
	}
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "CreateExtension: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	// Validate required fields
	if input.Extension == "" {
		h.logWarn("API", "CreateExtension: Extension number is required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Extension number is required"})
	}

	tenantID := middleware.GetTenantID(c)

	input.OutboundCallerIDNumber = strings.TrimSpace(input.OutboundCallerIDNumber)
	input.EmergencyCallerIDNumber = strings.TrimSpace(input.EmergencyCallerIDNumber)
	if !models.ValidCallerIDNumber(input.OutboundCallerIDNumber) || !models.ValidCallerIDNumber(input.EmergencyCallerIDNumber) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Caller ID numbers must be digits, optionally starting with +"})
	}
	input.TollAllow = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(input.TollAllow), " ", ""))
	if !models.ValidTollAllow(input.TollAllow) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Call classes must be names separated by commas, such as local,domestic"})
	}
	if input.ProfileID != nil && *input.ProfileID == 0 {
		input.ProfileID = nil
	}
	tags, err := models.NormalizeTags(input.Tags)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if input.ClassOfServiceID != nil && *input.ClassOfServiceID == 0 {
		input.ClassOfServiceID = nil
	}
	if input.LocationID != nil && *input.LocationID == 0 {
		input.LocationID = nil
	}
	if !h.tenantRow(&models.Location{}, input.LocationID, tenantID, false) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Location not found"})
	}
	if input.SiteID != nil && *input.SiteID == 0 {
		input.SiteID = nil
	}
	if !h.tenantRow(&models.Site{}, input.SiteID, tenantID, false) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Site not found"})
	}
	if msg := h.checkClassOfService(tenantID, input.ClassOfServiceID); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if input.ProfileID != nil {
		var n int64
		h.DB.Model(&models.ExtensionProfile{}).Where("id = ? AND tenant_id = ?", *input.ProfileID, tenantID).Count(&n)
		if n == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That extension profile doesn't exist"})
		}
	}
	displayName := strings.TrimSpace(input.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(input.EffectiveCallerIDName)
	}
	if displayName == "" {
		displayName = strings.TrimSpace(input.DirectoryFirstName + " " + input.DirectoryLastName)
	}
	firstName, lastName := input.DirectoryFirstName, input.DirectoryLastName
	if firstName == "" && lastName == "" {
		firstName = displayName
	}
	email := input.Email
	if email == "" {
		email = input.VoicemailMailTo
	}
	voicemailOn := input.VoicemailEnabled == nil || *input.VoicemailEnabled

	// Check if extension already exists
	var existing models.Extension
	if err := h.DB.Where("extension = ? AND tenant_id = ?", input.Extension, tenantID).First(&existing).Error; err == nil {
		h.logWarn("API", "CreateExtension: Extension already exists", h.reqFields(c, nil))
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Extension already exists"})
	}

	if resp, blocked := enforceLimit(c, h.DB, tenantID, models.LimitExtensions, 1); blocked {
		return resp
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindExtension, 0, input.Extension)); blocked {
		return resp
	}
	if err := models.CheckVoicemailPIN(h.DB, tenantID, input.VoicemailPin); err != nil {
		return settingError(c, err)
	}

	// Generate password if not provided
	password := input.Password
	if password == "" {
		password = generateRandomPassword(16)
	}

	// Get tenant for domain
	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		h.logError("API", "CreateExtension: Failed to fetch tenant", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch tenant"})
	}

	ext := models.Extension{
		TenantID:                tenantID,
		Extension:               input.Extension,
		Password:                password,
		Enabled:                 true,
		Domain:                  tenant.Domain,
		UserContext:             tenant.Domain,
		EffectiveCallerIDName:   displayName,
		EffectiveCallerIDNumber: input.Extension,
		OutboundCallerIDName:    input.OutboundCallerIDName,
		OutboundCallerIDNumber:  input.OutboundCallerIDNumber,
		EmergencyCallerIDName:   strings.TrimSpace(input.EmergencyCallerIDName),
		EmergencyCallerIDNumber: input.EmergencyCallerIDNumber,
		VoicemailEnabled:        voicemailOn,
		VoicemailPassword:       input.VoicemailPin,
		VoicemailMailTo:         email,
		DirectoryFirstName:      firstName,
		DirectoryLastName:       lastName,
		DirectoryVisible:        true,
		ProfileID:               input.ProfileID,
		TollAllow:               input.TollAllow,
		Tags:                    tags,
		ClassOfServiceID:        input.ClassOfServiceID,
		LocationID:              input.LocationID,
		SiteID:                  input.SiteID,
		RecordInbound:           input.RecordInbound,
		RecordOutbound:          input.RecordOutbound,
		PortalDisabled:          input.PortalDisabled,
		MonitorCalls:            input.MonitorCalls,
	}

	// Hash web password if provided
	if input.WebPassword != "" {
		if err := ext.SetWebPassword(input.WebPassword); err != nil {
			h.logError("API", "CreateExtension: Failed to hash web password", h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to hash web password"})
		}
	}

	if err := readLimits(input.MaxCalls, input.MaxPhones, &ext.MaxCalls, &ext.MaxPhones); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if err := readAddresses(input.AllowedAddresses, &ext.AllowedAddresses); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if err := h.freeMailboxNumber(tenantID, ext.Extension, 0); err != nil {
		h.logError("API", "CreateExtension: old mailbox: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't remove the mailbox a previous extension left on this number"})
	}
	if err := h.DB.Create(&ext).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create extension: " + err.Error()})
	}
	if !voicemailOn {
		// default:true on the column swallows a false on insert.
		h.DB.Model(&ext).Update("voicemail_enabled", false)
		ext.VoicemailEnabled = false
	}
	for col, v := range map[string]*bool{"directory_visible": input.DirectoryVisible, "directory_exten_visible": input.DirectoryExtenVisible} {
		if v != nil && !*v {
			h.DB.Model(&ext).Update(col, false) // same default:true problem
		}
	}
	if input.DirectoryVisible != nil {
		ext.DirectoryVisible = *input.DirectoryVisible
	}
	if input.DirectoryExtenVisible != nil {
		ext.DirectoryExtenVisible = *input.DirectoryExtenVisible
	}

	// Auto-create voicemail box if voicemail is enabled. At the plan's
	// voicemail box limit the extension is still created, without a box.
	// voicemailBoxAllowed logs the skip.
	h.syncExtensionMailbox(&ext)

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": ext, "message": "Extension created"})
}

// generateRandomPassword returns a random SIP password. It used to be built
// from the clock, which made new extensions' passwords guessable.
func generateRandomPassword(length int) string {
	return models.RandomPassword(length)
}

func (h *Handler) GetExtension(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetExtension: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("ext"))
	var ext models.Extension

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&ext).Error; err != nil {
		h.logWarn("API", "GetExtension: Extension not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	return c.JSON(fiber.Map{"data": ext, "two_step_sign_in": models.HasMFA(h.DB, models.SubjectOfExtension(&ext))})
}

func (h *Handler) UpdateExtension(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateExtension: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	found := h.callHandlingExtension(c)
	if found == nil {
		h.logWarn("API", "UpdateExtension: Extension not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	ext := *found

	// Use input struct to handle fields that may not be in the model's JSON tags
	// Use pointers to distinguish between missing fields (nil) and explicit zero values
	var input struct {
		Extension               *string `json:"extension"`
		Password                *string `json:"password"`
		WebPassword             *string `json:"web_password"`
		Enabled                 *bool   `json:"enabled"`
		ProfileID               *uint   `json:"profile_id"`
		EffectiveCallerIDName   *string `json:"effective_caller_id_name"`
		EffectiveCallerIDNumber *string `json:"effective_caller_id_number"`
		OutboundCallerIDName    *string `json:"outbound_caller_id_name"`
		OutboundCallerIDNumber  *string `json:"outbound_caller_id_number"`
		DirectoryFirstName      *string `json:"directory_first_name"`
		DirectoryLastName       *string `json:"directory_last_name"`
		DirectoryVisible        *bool   `json:"directory_visible"`
		DirectoryExtenVisible   *bool   `json:"directory_exten_visible"`
		VoicemailEnabled        *bool   `json:"voicemail_enabled"`
		VoicemailPin            *string `json:"voicemail_pin"`
		VoicemailMailTo         *string `json:"voicemail_mail_to"`
		RingStrategy            *string `json:"ring_strategy"`
		RingDeviceOrder         *string `json:"ring_device_order"`
		SoftphoneEnabled        *bool   `json:"softphone_enabled"`
		NoAnswerAction          *string `json:"no_answer_action"`
		NoAnswerForwardTo       *string `json:"no_answer_forward_to"`
		CallGroup               *string `json:"call_group"`
		PickupGroup             *string `json:"pickup_group"`
		// Forwarding (the admin Forwarding tab) and DND. These were
		// missing, so that tab's saves were dropped.
		DoNotDisturb               *bool   `json:"do_not_disturb"`
		FaxLine                    *bool   `json:"fax_line"`
		ForwardAllEnabled          *bool   `json:"forward_all_enabled"`
		ForwardAllDestination      *string `json:"forward_all_destination"`
		ForwardBusyEnabled         *bool   `json:"forward_busy_enabled"`
		ForwardBusyDestination     *string `json:"forward_busy_destination"`
		ForwardNoAnswerEnabled     *bool   `json:"forward_no_answer_enabled"`
		ForwardNoAnswerDestination *string `json:"forward_no_answer_destination"`
		// Forward when no phone is signed in.
		ForwardUserNotRegisteredEnabled     *bool   `json:"forward_user_not_registered_enabled"`
		ForwardUserNotRegisteredDestination *string `json:"forward_user_not_registered_destination"`

		EmergencyCallerIDName   *string `json:"emergency_caller_id_name"`
		EmergencyCallerIDNumber *string `json:"emergency_caller_id_number"`
		// For billing: on the extension's call records (accountcode).
		AccountCode *string `json:"account_code"`
		RingTone    *string `json:"ring_tone"`

		// Call permissions, used when the extension has no profile.
		TollAllow      *string `json:"toll_allow"`
		RecordInbound  *bool   `json:"record_inbound"`
		RecordOutbound *bool   `json:"record_outbound"`
		PortalDisabled *bool   `json:"portal_disabled"`
		MonitorCalls   *bool   `json:"monitor_calls"`

		Tags *[]string `json:"tags"`
		// class_of_service_id: null (or 0) removes it; missing keeps it.
		ClassOfServiceID *uint `json:"class_of_service_id"`
		// Where it is, for emergency calls: 0 for the default location.
		LocationID *uint `json:"location_id"`
		// The office it belongs to: 0 for none.
		SiteID *uint `json:"site_id"`

		// Limits: null for the profile's, 0 for none.
		MaxCalls         json.RawMessage `json:"max_calls"`
		MaxPhones        json.RawMessage `json:"max_phones"`
		AllowedAddresses *string         `json:"allowed_addresses"`

		// Follow me: on/off and the numbers it rings.
		FollowMeEnabled      *bool                   `json:"follow_me_enabled"`
		FollowMeDestinations *models.FollowMeTargets `json:"follow_me_destinations"`
	}
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "UpdateExtension: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	// "profile_id": null removes the profile; a missing key keeps it.
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(c.Body(), &keys)
	if raw, ok := keys["profile_id"]; ok && string(raw) == "null" {
		input.ProfileID = new(uint)
	}
	if raw, ok := keys["class_of_service_id"]; ok && string(raw) == "null" {
		input.ClassOfServiceID = new(uint)
	}
	if input.LocationID != nil && *input.LocationID != 0 && !h.tenantRow(&models.Location{}, input.LocationID, ext.TenantID, false) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Location not found"})
	}
	if input.SiteID != nil && *input.SiteID != 0 && !h.tenantRow(&models.Site{}, input.SiteID, ext.TenantID, false) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Site not found"})
	}
	if input.ClassOfServiceID != nil && *input.ClassOfServiceID != 0 {
		if msg := h.checkClassOfService(ext.TenantID, input.ClassOfServiceID); msg != "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
		}
	}
	if input.Tags != nil {
		tags, err := models.NormalizeTags(*input.Tags)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		input.Tags = &tags
	}
	if input.ProfileID != nil && *input.ProfileID != 0 {
		var n int64
		h.DB.Model(&models.ExtensionProfile{}).Where("id = ? AND tenant_id = ?", *input.ProfileID, ext.TenantID).Count(&n)
		if n == 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That extension profile doesn't exist"})
		}
	}
	for label, v := range map[string]*string{"Outbound caller ID number": input.OutboundCallerIDNumber,
		"Emergency caller ID number": input.EmergencyCallerIDNumber} {
		if v != nil {
			*v = strings.TrimSpace(*v)
			if !models.ValidCallerIDNumber(*v) {
				return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": label + " must be digits, optionally starting with +"})
			}
		}
	}
	if input.TollAllow != nil {
		t := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(*input.TollAllow), " ", ""))
		if !models.ValidTollAllow(t) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Call classes must be names separated by commas, such as local,domestic"})
		}
		input.TollAllow = &t
	}

	// A changed number (or re-enabling) must not collide with another
	// number of the tenant.
	if input.Extension != nil || input.Enabled != nil {
		newExt, newEnabled := ext.Extension, ext.Enabled
		if input.Extension != nil {
			newExt = *input.Extension
		}
		if input.Enabled != nil {
			newEnabled = *input.Enabled
		}
		if resp, blocked := h.rejectChangedNumbers(c, ext.TenantID, models.NumberKindExtension, ext.ID,
			[]string{ext.Extension, ext.NumberAlias}, []string{newExt, ext.NumberAlias}, ext.Enabled, newEnabled); blocked {
			return resp
		}
	}

	// Update fields from input if they are present (not nil)
	before := ext
	for _, b := range []struct {
		in  *bool
		out *bool
	}{{input.DoNotDisturb, &ext.DoNotDisturb}, {input.ForwardAllEnabled, &ext.ForwardAllEnabled},
		{input.FaxLine, &ext.FaxLine}} {
		if b.in != nil {
			*b.out = *b.in
		}
	}
	ext.DNDSetElsewhere(before.DoNotDisturb)
	for _, b := range []struct {
		in  *bool
		out **bool
	}{{input.ForwardBusyEnabled, &ext.ForwardBusyEnabled}, {input.ForwardNoAnswerEnabled, &ext.ForwardNoAnswerEnabled},
		{input.ForwardUserNotRegisteredEnabled, &ext.ForwardUserNotRegisteredEnabled}} {
		if b.in != nil {
			*b.out = b.in
		}
	}
	for _, d := range []struct {
		in  *string
		out *string
	}{{input.ForwardAllDestination, &ext.ForwardAllDestination}, {input.ForwardBusyDestination, &ext.ForwardBusyDestination},
		{input.ForwardNoAnswerDestination, &ext.ForwardNoAnswerDestination},
		{input.ForwardUserNotRegisteredDestination, &ext.ForwardUserNotRegisteredDestination}} {
		if d.in != nil {
			*d.out = strings.TrimSpace(*d.in)
		}
	}
	for _, f := range []struct {
		on   bool
		dest string
		name string
	}{{ext.ForwardAllEnabled, ext.ForwardAllDestination, "Forward all calls"},
		{pick(ext.ForwardBusyEnabled, false), ext.ForwardBusyDestination, "Forward when busy"},
		{pick(ext.ForwardNoAnswerEnabled, false), ext.ForwardNoAnswerDestination, "Forward on no answer"},
		{pick(ext.ForwardUserNotRegisteredEnabled, false), ext.ForwardUserNotRegisteredDestination, "Forward when no phone is signed in"}} {
		if f.on && f.dest == "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": f.name + " is on but has no number"})
		}
	}
	for _, g := range []struct {
		in  *string
		out *string
	}{{input.CallGroup, &ext.CallGroup}, {input.PickupGroup, &ext.PickupGroup}} {
		if g.in == nil {
			continue
		}
		v, err := models.NormalizeGroups(*g.in)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		*g.out = v
	}

	if input.Extension != nil {
		ext.Extension = *input.Extension
	}
	if input.Password != nil && *input.Password != "" { // Password usually shouldn't be cleared to empty via update, unless intentional security reset
		ext.Password = *input.Password
	}
	if input.Enabled != nil {
		ext.Enabled = *input.Enabled
	}
	if input.ProfileID != nil {
		if *input.ProfileID == 0 {
			ext.ProfileID = nil
		} else {
			ext.ProfileID = input.ProfileID
		}
	}
	if input.TollAllow != nil {
		ext.TollAllow = *input.TollAllow
	}
	if input.LocationID != nil {
		ext.LocationID = input.LocationID
		if *input.LocationID == 0 {
			ext.LocationID = nil
		}
	}
	if input.SiteID != nil {
		ext.SiteID = input.SiteID
		if *input.SiteID == 0 {
			ext.SiteID = nil
		}
	}
	if input.ClassOfServiceID != nil {
		if *input.ClassOfServiceID == 0 {
			ext.ClassOfServiceID = nil
		} else {
			ext.ClassOfServiceID = input.ClassOfServiceID
		}
	}
	if input.Tags != nil {
		ext.Tags = *input.Tags
	}
	if input.AccountCode != nil {
		ext.AccountCode = strings.TrimSpace(*input.AccountCode)
	}
	if err := readLimits(input.MaxCalls, input.MaxPhones, &ext.MaxCalls, &ext.MaxPhones); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if err := readAddresses(input.AllowedAddresses, &ext.AllowedAddresses); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if input.RingTone != nil {
		if ext.RingTone = strings.TrimSpace(*input.RingTone); models.CheckRingTone(ext.RingTone) != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(models.CheckRingTone(ext.RingTone))})
		}
	}
	if input.EmergencyCallerIDName != nil {
		ext.EmergencyCallerIDName = strings.TrimSpace(*input.EmergencyCallerIDName)
	}
	if input.EmergencyCallerIDNumber != nil {
		ext.EmergencyCallerIDNumber = *input.EmergencyCallerIDNumber
	}
	if err := h.setRecordFlags(&ext, input.RecordInbound, input.RecordOutbound); err != nil {
		return settingError(c, err)
	}
	if input.PortalDisabled != nil {
		ext.PortalDisabled = *input.PortalDisabled
	}
	if input.MonitorCalls != nil {
		ext.MonitorCalls = *input.MonitorCalls
	}

	if input.EffectiveCallerIDName != nil {
		ext.EffectiveCallerIDName = *input.EffectiveCallerIDName
	}
	if input.EffectiveCallerIDNumber != nil {
		ext.EffectiveCallerIDNumber = *input.EffectiveCallerIDNumber
	}
	if input.OutboundCallerIDName != nil {
		ext.OutboundCallerIDName = *input.OutboundCallerIDName
	}
	if input.OutboundCallerIDNumber != nil {
		ext.OutboundCallerIDNumber = *input.OutboundCallerIDNumber
	}
	if input.DirectoryFirstName != nil {
		ext.DirectoryFirstName = *input.DirectoryFirstName
	}
	if input.DirectoryLastName != nil {
		ext.DirectoryLastName = *input.DirectoryLastName
	}
	if input.DirectoryVisible != nil {
		ext.DirectoryVisible = *input.DirectoryVisible
	}
	if input.DirectoryExtenVisible != nil {
		ext.DirectoryExtenVisible = *input.DirectoryExtenVisible
	}
	if input.VoicemailEnabled != nil {
		ext.VoicemailEnabled = *input.VoicemailEnabled
	}
	if input.VoicemailPin != nil {
		if err := models.CheckVoicemailPIN(h.DB, ext.TenantID, *input.VoicemailPin); err != nil {
			return settingError(c, err)
		}
		ext.VoicemailPassword = *input.VoicemailPin
	}
	// Ring time: a number is the extension's own; null inherits.
	if vals, err := h.extensionSettingsFromBody(c, ext.TenantID, extensionSettingFields); err != nil {
		return settingError(c, err)
	} else {
		if v, ok := vals["call_timeout"]; ok {
			ext.CallTimeout = intOrNil(v)
		}
		if v, ok := vals["hold_music"]; ok {
			ext.HoldMusic, _ = v.(string) // "" inherits
		}
		if v, ok := vals["language"]; ok {
			ext.Language, _ = v.(string) // "" inherits
		}
		for field, ev := range map[string]models.RuleEvent{"forward_busy": models.RuleOnPhone,
			"forward_no_answer": models.RuleNoAnswer, "forward_not_registered": models.RuleUnavailable} {
			if v, ok := vals[field]; ok {
				ext.SetForward(ev, stringOrNil(v))
			}
		}
		if v, ok := vals["transcribe_recordings"]; ok {
			ext.TranscribeRecordings = boolOrNil(v)
		}
		if v, ok := vals["transcribe_live"]; ok {
			ext.TranscribeLive = boolOrNil(v)
		}
		if v, ok := vals["auto_record"]; ok {
			if s, isSet := v.(string); isSet {
				ext.SetRecording(&s)
			} else {
				ext.SetRecording(nil)
			}
		}
	}
	if input.VoicemailMailTo != nil {
		ext.VoicemailMailTo = *input.VoicemailMailTo
	}
	if input.RingStrategy != nil {
		ext.RingStrategy = *input.RingStrategy
	}
	if input.RingDeviceOrder != nil {
		ext.RingDeviceOrder = *input.RingDeviceOrder
	}
	if input.SoftphoneEnabled != nil {
		v := *input.SoftphoneEnabled
		ext.SoftphoneEnabled = &v
	}
	if input.NoAnswerAction != nil {
		ext.NoAnswerAction = *input.NoAnswerAction
	}
	if input.NoAnswerForwardTo != nil {
		ext.NoAnswerForwardTo = *input.NoAnswerForwardTo
	}
	if input.FollowMeDestinations != nil {
		list, err := input.FollowMeDestinations.Clean()
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Follow me: " + err.Error()})
		}
		ext.SetFollowMe(list)
	}
	if input.FollowMeEnabled != nil {
		ext.FollowMeEnabled = *input.FollowMeEnabled
	}
	if (input.FollowMeEnabled != nil || input.FollowMeDestinations != nil) && ext.FollowMeEnabled && len(ext.FollowMeList()) == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Follow me needs at least one number"})
	}

	// Hash web password if provided
	if input.WebPassword != nil && *input.WebPassword != "" {
		if err := ext.SetWebPassword(*input.WebPassword); err != nil {
			h.logError("API", "UpdateExtension: Failed to hash web password", h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to hash web password"})
		}
	}

	// What its profile decides isn't changed here, nor by its user if they
	// may not.
	_, byUser := c.Locals(ownExtension).(*models.Extension)
	if why := models.CallLocksOf(h.DB, &ext).CheckChange(&before, &ext, byUser); why != "" {
		return callLocked(c, why)
	}

	renumbered := ext.Extension != before.Extension
	if renumbered {
		if err := h.freeMailboxNumber(ext.TenantID, ext.Extension, ext.ID); err != nil {
			h.logError("API", "UpdateExtension: old mailbox: "+err.Error(), h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't remove the mailbox a previous extension left on this number"})
		}
	}
	if err := h.DB.Save(&ext).Error; err != nil {
		h.logError("API", "UpdateExtension: Failed to update extension", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update extension"})
	}
	if renumbered {
		var box models.VoicemailBox
		if h.DB.Where("tenant_id = ? AND extension = ? AND extension_id IN ?", ext.TenantID, before.Extension, []uint{0, ext.ID}).First(&box).Error == nil {
			if err := h.moveMailbox(&box, ext.Extension); err != nil {
				h.logError("API", "UpdateExtension: mailbox not moved: "+err.Error(), h.reqFields(c, map[string]interface{}{"box_id": box.ID}))
			}
		}
	}
	h.syncExtensionMailbox(&ext)
	h.refreshExtensionEndpoints(ext.TenantID, &ext)
	h.extensionLamps(&before, &ext)
	// Portal sign-ins end when the extension is turned off, loses portal
	// access, or gets a new web password.
	switch {
	case !ext.Enabled || !models.EffectivePermissionsOf(h.DB, &ext).Portal:
		models.RevokeExtensionSessions(h.DB, ext.ID, "", models.RevokedAccountOff)
	case before.WebPassword != ext.WebPassword:
		models.RevokeExtensionSessions(h.DB, ext.ID, "", models.RevokedPassword)
	}
	if permissionsChanged(&before, &ext) {
		// Devices registered with their own credentials carry the
		// extension's call classes too.
		h.flushTenantDirectory(ext.TenantID)
		h.signOutDisallowed(ext.TenantID)
	}

	return c.JSON(fiber.Map{"data": ext, "message": "Extension updated"})
}

func (h *Handler) DeleteExtension(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteExtension: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("ext"))

	var ext models.Extension
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&ext).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return c.JSON(fiber.Map{"message": "Extension deleted"})
	}
	if err == nil {
		// The mailbox goes first: if that fails, deleting the extension
		// can be tried again.
		err = h.deleteExtensionMailboxes(&ext)
	}
	if err == nil {
		err = h.DB.Delete(&ext).Error
	}
	if err != nil {
		h.logError("API", "DeleteExtension: Failed to delete extension", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete extension"})
	}
	models.RevokeExtensionSessions(h.DB, ext.ID, "", models.RevokedAccountDeleted)

	return c.JSON(fiber.Map{"message": "Extension deleted"})
}

func (h *Handler) GetExtensionStatus(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.Atoi(c.Params("ext"))

	var ext models.Extension
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&ext).Error; err != nil {
		h.logWarn("API", "GetExtensionStatus: Extension not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	// Get tenant domain for registration lookup
	var tenant models.Tenant
	h.DB.First(&tenant, tenantID)

	status := "unregistered"
	registrationIP := ""

	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		result, err := h.ESLManager.API(fmt.Sprintf("sofia status profile internal user %s@%s",
			ext.Extension, tenant.Domain))
		if err == nil && !strings.Contains(result, "Invalid") && !strings.Contains(result, "-ERR") {
			status = "registered"
			// Try to extract IP from result
			lines := strings.Split(result, "\n")
			for _, line := range lines {
				if strings.Contains(line, "Contact") {
					// Extract IP from contact string
					if atIdx := strings.Index(line, "@"); atIdx > 0 {
						rest := line[atIdx+1:]
						if colonIdx := strings.Index(rest, ":"); colonIdx > 0 {
							registrationIP = rest[:colonIdx]
						} else if semiIdx := strings.Index(rest, ";"); semiIdx > 0 {
							registrationIP = rest[:semiIdx]
						}
					}
				}
			}
		}
	}

	return c.JSON(fiber.Map{
		"extension":       ext.Extension,
		"status":          status,
		"registration_ip": registrationIP,
	})
}

// NOTE: Device handlers moved to device_handlers.go

// =====================
// Voicemail
// =====================

func (h *Handler) ListVoicemailBoxes(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListVoicemailBoxes: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	var boxes []models.VoicemailBox
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("extension").Find(&boxes).Error; err != nil {
		h.logError("API", "ListVoicemailBoxes: Failed to fetch voicemail boxes", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch voicemail boxes"})
	}

	// Name each box after the extension that owns it, so the list shows who
	// a mailbox belongs to rather than just its number.
	numbers := make([]string, 0, len(boxes))
	for _, b := range boxes {
		numbers = append(numbers, b.Extension)
	}
	owners := map[string]string{}
	if len(numbers) > 0 {
		var exts []models.Extension
		h.DB.Select("extension", "effective_caller_id_name", "directory_first_name", "directory_last_name").
			Where("tenant_id = ? AND extension IN ?", tenantID, numbers).Find(&exts)
		for _, e := range exts {
			owners[e.Extension] = extensionOwnerName(e)
		}
	}
	layers := models.TenantSettingLayers(h.DB, tenantID)
	profiles := models.MailboxProfiles(h.DB, tenantID)
	onCall := map[uint]bool{}
	var lists []models.OnCallList
	h.DB.Select("box_id").Where("tenant_id = ? AND enabled = ?", tenantID, true).Find(&lists)
	for _, l := range lists {
		onCall[l.BoxID] = true
	}
	out := make([]voicemailBoxView, 0, len(boxes))
	for i, b := range boxes {
		layers := layers.WithExtensionProfile(profiles[b.Extension])
		inherited := mailboxEffectiveView(layers.Voicemail(nil))
		out = append(out, voicemailBoxView{
			VoicemailBox: b, OwnerName: owners[b.Extension], HasPin: b.Password != "", OnCall: onCall[b.ID],
			Effective: mailboxEffectiveView(layers.Voicemail(&boxes[i])), Inherited: inherited,
		})
	}

	return c.JSON(fiber.Map{"data": out})
}

// voicemailBoxView is a mailbox as the admin list shows it: the stored box
// plus who owns it and whether a PIN is set (the PIN itself never leaves).
type voicemailBoxView struct {
	models.VoicemailBox
	OwnerName string `json:"owner_name"`
	HasPin    bool   `json:"has_pin"`
	OnCall    bool   `json:"on_call"` // new messages go to an on-call list
	// Effective is what applies to the mailbox; Inherited is what its null
	// (unset) fields fall back to.
	Effective mailboxEffective `json:"effective"`
	Inherited mailboxEffective `json:"inherited"`
}

type mailboxEffective struct {
	MaxMessages      int  `json:"max_messages"`
	MaxMessageSecs   int  `json:"max_message_secs"`
	AttachFile       bool `json:"attach_file"`
	SkipInstructions bool `json:"skip_instructions"`
}

func mailboxEffectiveView(v models.VoicemailSettings) mailboxEffective {
	return mailboxEffective{
		MaxMessages: v.MaxMessages, MaxMessageSecs: v.MaxMessageSecs,
		AttachFile: v.EmailAttach, SkipInstructions: v.SkipInstructions,
	}
}

func extensionOwnerName(e models.Extension) string {
	if n := strings.TrimSpace(e.DirectoryFirstName + " " + e.DirectoryLastName); n != "" {
		return n
	}
	return e.EffectiveCallerIDName
}

// voicemailPinFromBody reads the optional "pin" field. The box's Password
// is hidden from JSON, so a plain BodyParser into the model never sets it.
// Returns ok=false when no pin was sent.
func voicemailPinFromBody(c *fiber.Ctx) (pin string, ok bool, err error) {
	var body struct {
		Pin *string `json:"pin"`
	}
	if json.Unmarshal(c.Body(), &body) != nil || body.Pin == nil {
		return "", false, nil
	}
	pin = strings.TrimSpace(*body.Pin)
	for _, r := range pin {
		if r < '0' || r > '9' {
			return "", false, fmt.Errorf("PIN must be digits only")
		}
	}
	return pin, true, nil
}

// findVoicemailBox loads the tenant's box named by the :ext route param.
func (h *Handler) findVoicemailBox(c *fiber.Ctx, box *models.VoicemailBox) error {
	return h.DB.Where("extension = ? AND tenant_id = ?", c.Params("ext"), middleware.GetTenantID(c)).First(box).Error
}

func (h *Handler) CreateVoicemailBox(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateVoicemailBox: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var box models.VoicemailBox
	if err := c.BodyParser(&box); err != nil {
		h.logWarn("API", "CreateVoicemailBox: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	box.TenantID = middleware.GetTenantID(c)
	box.ID = 0
	box.GreetingPath, box.GreetingType = "", ""
	box.Extension = strings.TrimSpace(box.Extension)
	if box.Extension == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Extension is required"})
	}
	pin, hasPin, err := voicemailPinFromBody(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if hasPin {
		if err := models.CheckVoicemailPIN(h.DB, box.TenantID, pin); err != nil {
			return settingError(c, err)
		}
		box.Password = pin
	}
	// The mailbox's own settings are checked like any other value; unset
	// ones inherit.
	restoreMailboxSettings(&box, nil)
	vals, err := h.extensionSettingsFromBody(c, box.TenantID, mailboxSettingFields)
	if err != nil {
		return settingError(c, err)
	}
	applyMailboxSettings(&box, vals)
	var existing int64
	h.DB.Model(&models.VoicemailBox{}).Where("tenant_id = ? AND extension = ?", box.TenantID, box.Extension).Count(&existing)
	if existing > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A voicemail box for extension " + box.Extension + " already exists"})
	}
	var owner models.Extension
	if h.DB.Select("id").Where("tenant_id = ? AND extension = ?", box.TenantID, box.Extension).First(&owner).Error == nil {
		box.ExtensionID = owner.ID
	}
	if resp, blocked := enforceLimit(c, h.DB, box.TenantID, models.LimitVoicemailBoxes, 1); blocked {
		return resp
	}

	if err := h.DB.Create(&box).Error; err != nil {
		h.logError("API", "CreateVoicemailBox: Failed to create voicemail box", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create voicemail box"})
	}

	// GORM's default:true swaps a false bool for the column default on
	// Create, so apply switches the body turned off explicitly.
	var sent map[string]interface{}
	if json.Unmarshal(c.Body(), &sent) == nil {
		for _, col := range []string{"enabled"} {
			if v, ok := sent[col].(bool); ok && !v {
				h.DB.Model(&box).Update(col, false)
			}
		}
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": box, "message": "Voicemail box created"})
}

func (h *Handler) GetVoicemailBox(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetVoicemailBox: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var box models.VoicemailBox
	if err := h.DB.Where("extension = ? AND tenant_id = ?", c.Params("ext"), middleware.GetTenantID(c)).Preload("Messages").First(&box).Error; err != nil {
		h.logWarn("API", "GetVoicemailBox: Voicemail box not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}

	return c.JSON(fiber.Map{"data": box})
}

func (h *Handler) UpdateVoicemailBox(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateVoicemailBox: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		h.logWarn("API", "UpdateVoicemailBox: Voicemail box not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}

	number := box.Extension
	// bindRecord decodes into the box's pointers in place, so keep copies
	// of its own settings; only checked values replace them below.
	own := models.BoxOverrides(&box)
	greeting, greetingType := box.GreetingPath, box.GreetingType
	if err := bindRecord(c, &box); err != nil {
		h.logWarn("API", "UpdateVoicemailBox: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	// The mailbox number is its key (and the route): it is not renamed here.
	box.Extension = number
	// Nor is its greeting, which has its own requests.
	box.GreetingPath, box.GreetingType = greeting, greetingType
	pin, hasPin, err := voicemailPinFromBody(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if hasPin && pin != "" { // a blank PIN field means "keep the current one"
		if err := models.CheckVoicemailPIN(h.DB, box.TenantID, pin); err != nil {
			return settingError(c, err)
		}
		box.Password = pin
	}
	restoreMailboxSettings(&box, own)
	vals, err := h.extensionSettingsFromBody(c, box.TenantID, mailboxSettingFields)
	if err != nil {
		return settingError(c, err)
	}
	applyMailboxSettings(&box, vals)

	if err := h.DB.Save(&box).Error; err != nil {
		h.logError("API", "UpdateVoicemailBox: Failed to update voicemail box", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update voicemail box"})
	}

	return c.JSON(fiber.Map{"data": box, "message": "Voicemail box updated"})
}

func (h *Handler) DeleteVoicemailBox(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteVoicemailBox: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	if err := h.deleteMailbox(&box); err != nil {
		h.logError("API", "DeleteVoicemailBox: Failed to delete voicemail box", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete voicemail box"})
	}

	return c.JSON(fiber.Map{"message": "Voicemail box deleted"})
}

// ListVoicemailMessages lists messages for a specific voicemail box
func (h *Handler) ListVoicemailMessages(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListVoicemailMessages: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	ext := c.Params("ext")
	tenantID := middleware.GetTenantID(c)

	// Find the voicemail box: the caller's own, unless they're an admin.
	var box models.VoicemailBox
	if err := h.DB.Where("extension = ? AND tenant_id = ?", ext, tenantID).First(&box).Error; err != nil || !h.canUseMailbox(c, &box) {
		h.logWarn("API", "ListVoicemailMessages: Voicemail box not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}

	// Get messages
	var messages []models.VoicemailMessage
	if err := h.DB.Where("box_id = ?", box.ID).Order("created_at DESC").Find(&messages).Error; err != nil {
		h.logError("API", "ListVoicemailMessages: Failed to fetch messages", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch messages"})
	}

	return c.JSON(fiber.Map{"data": messages, "box": box, "transcription": h.mailboxTranscription(tenantID, box.ID),
		"summary": transcription.SummaryAvailability(h.DB, tenantID, models.AISourceVoicemail), "summaries": h.voicemailSummaries(messages)})
}

// GetVoicemailMessage gets a single voicemail message
func (h *Handler) GetVoicemailMessage(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetVoicemailMessage: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	msg, ok := h.portalMessage(c)
	if !ok {
		h.logWarn("API", "GetVoicemailMessage: Message not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	message := *msg

	return c.JSON(fiber.Map{"data": message})
}

// DeleteVoicemailMessage deletes a voicemail message
func (h *Handler) DeleteVoicemailMessage(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteVoicemailMessage: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	msg, ok := h.portalMessage(c)
	if !ok {
		h.logWarn("API", "DeleteVoicemailMessage: Message not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	message := *msg

	if err := h.DB.Delete(&message).Error; err != nil {
		h.logError("API", "DeleteVoicemailMessage: Failed to delete message", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete message"})
	}
	models.DeleteSummaries(h.DB, models.AISourceVoicemail, message.ID)
	// Forwarded copies share the file; keep it while any still uses it.
	models.RemoveVoicemailFileIfUnused(h.DB, message.FilePath)
	h.syncVoicemailBox(message.BoxID)

	return c.JSON(fiber.Map{"message": "Voicemail message deleted"})
}

// MarkVoicemailRead marks a voicemail message as read
func (h *Handler) MarkVoicemailRead(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "MarkVoicemailRead: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	msg, ok := h.portalMessage(c)
	if !ok {
		h.logWarn("API", "MarkVoicemailRead: Message not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	message := *msg

	if message.IsNew {
		if err := message.MarkAsRead(h.DB); err != nil {
			h.logError("API", "MarkVoicemailRead: Failed to mark as read", h.reqFields(c, nil))
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to mark as read"})
		}

		h.syncVoicemailBox(message.BoxID)
	}

	return c.JSON(fiber.Map{"data": message, "message": "Marked as read"})
}

// syncExtensionMailbox keeps the extension's mailbox in step with its
// voicemail settings (PIN, email, on/off), creating it when voicemail is
// first turned on. The PIN is what callers enter on the phone.
func (h *Handler) syncExtensionMailbox(ext *models.Extension) {
	on, _ := models.VoicemailOn(h.DB, ext)
	var box models.VoicemailBox
	err := h.DB.Where("tenant_id = ? AND extension = ?", ext.TenantID, ext.Extension).First(&box).Error
	if err != nil {
		if !on {
			return
		}
		if !h.voicemailBoxAllowed(ext.TenantID, ext.Extension) {
			return
		}
		box = models.VoicemailBox{
			TenantID: ext.TenantID, ExtensionID: ext.ID, Extension: ext.Extension,
		}
	}
	box.ExtensionID = ext.ID
	box.Password = ext.VoicemailPassword
	box.Email = ext.VoicemailMailTo
	box.Enabled = on
	if box.ID == 0 {
		h.DB.Create(&box)
		if !box.Enabled { // default:true on Create ignores false
			h.DB.Model(&box).Update("enabled", false)
		}
		return
	}
	h.DB.Model(&box).Select("extension_id", "password", "email", "enabled").Updates(&box)
}

// voicemailBoxAllowed reports whether the tenant may get one more voicemail
// box. Mailboxes created automatically for an extension are skipped (and
// logged) at the plan limit rather than failing the extension save.
func (h *Handler) voicemailBoxAllowed(tenantID uint, extension string) bool {
	err := models.CheckTenantLimit(h.DB, tenantID, models.LimitVoicemailBoxes, 1)
	if err == nil {
		return true
	}
	fields := map[string]interface{}{"tenant_id": tenantID, "extension": extension, "error": err.Error()}
	if _, ok := models.AsLimitError(err); ok {
		h.logWarn("VOICEMAIL", "Voicemail box not created: plan limit reached", fields)
	} else {
		h.logError("VOICEMAIL", "Voicemail box not created: limit check failed", fields)
	}
	return false
}

// syncVoicemailBox recounts a box from its messages and updates the phone's
// message-waiting lamp.
func (h *Handler) syncVoicemailBox(boxID uint) {
	var box models.VoicemailBox
	if err := h.DB.First(&box, boxID).Error; err != nil {
		return
	}
	n, sv := box.Recount(h.DB)
	var tenant models.Tenant
	if err := h.DB.First(&tenant, box.TenantID).Error; err == nil && h.ESLManager != nil {
		h.ESLManager.SendMWI(box.Extension, tenant.Domain, n, sv)
	}
}

// StreamVoicemailMessage streams the voicemail audio file
func (h *Handler) StreamVoicemailMessage(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "StreamVoicemailMessage: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	msg, ok := h.portalMessage(c)
	if !ok {
		h.logWarn("API", "StreamVoicemailMessage: Message not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Message not found"})
	}
	message := *msg

	if message.FilePath == "" {
		h.logWarn("API", "StreamVoicemailMessage: Audio file not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Audio file not found"})
	}

	// Serve the file
	return c.SendFile(message.FilePath)
}

// =====================
// Recordings
// =====================

func (h *Handler) ListRecordings(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListRecordings: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	if recordingKind(c) == recordingKindCall {
		return h.listCallRecordings(c)
	}

	var recordings []models.Recording
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("created_at DESC").Find(&recordings).Error; err != nil {
		h.logError("API", "ListRecordings: Failed to fetch recordings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch recordings"})
	}

	return c.JSON(fiber.Map{"data": recordings})
}

func (h *Handler) GetRecording(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetRecording: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	if recordingKind(c) == recordingKindCall {
		return h.getCallRecording(c)
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var recording models.Recording

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&recording).Error; err != nil {
		h.logWarn("API", "GetRecording: Recording not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}

	return c.JSON(fiber.Map{"data": recording})
}

func (h *Handler) DeleteRecording(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteRecording: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	if recordingKind(c) == recordingKindCall {
		return h.deleteCallRecording(c)
	}
	// The library belongs to the tenant: a portal user may only delete their
	// own call recordings.
	if middleware.GetRole(c) == models.RoleUser {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Insufficient permissions"})
	}

	id, _ := strconv.Atoi(c.Params("id"))

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.Recording{}).Error; err != nil {
		h.logError("API", "DeleteRecording: Failed to delete recording", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete recording"})
	}

	return c.JSON(fiber.Map{"message": "Recording deleted"})
}

// StreamRecording streams recording audio
func (h *Handler) StreamRecording(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "StreamRecording: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	tenantID := middleware.GetTenantID(c)

	// Try CallRecording first (call recordings), then Recording (audio library)
	kind := recordingKind(c)
	if kind != recordingKindLibrary {
		if callRec, err := h.findCallRecording(c); err == nil {
			return h.sendCallRecording(c, callRec, false)
		}
		if kind == recordingKindCall {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
		}
	}

	var rec models.Recording
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&rec).Error; err != nil {
		h.logWarn("API", "StreamRecording: Recording not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}

	if rec.FilePath == "" {
		h.logWarn("API", "StreamRecording: Recording file not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording file not found"})
	}

	return c.SendFile(rec.FilePath)
}

// DownloadRecording downloads recording as attachment
func (h *Handler) DownloadRecording(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DownloadRecording: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	tenantID := middleware.GetTenantID(c)

	kind := recordingKind(c)
	if kind != recordingKindLibrary {
		if callRec, err := h.findCallRecording(c); err == nil {
			return h.sendCallRecording(c, callRec, true)
		}
		if kind == recordingKindCall {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
		}
	}

	var rec models.Recording
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&rec).Error; err != nil {
		h.logWarn("API", "DownloadRecording: Recording not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}

	if rec.FilePath == "" {
		h.logWarn("API", "DownloadRecording: Recording file not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording file not found"})
	}

	filename := rec.FileName
	if filename == "" {
		filename = "recording.wav"
	}
	c.Set("Content-Disposition", "attachment; filename="+filename)
	return c.SendFile(rec.FilePath)
}

// UpdateRecordingNotes updates notes/tags on a call recording
func (h *Handler) UpdateRecordingNotes(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateRecordingNotes: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	tenantID := middleware.GetTenantID(c)

	var rec models.CallRecording
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&rec).Error; err != nil {
		h.logWarn("API", "UpdateRecordingNotes: Recording not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}

	var input struct {
		Notes string `json:"notes"`
		Tags  string `json:"tags"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	rec.Notes = input.Notes
	rec.Tags = input.Tags

	if err := h.DB.Save(&rec).Error; err != nil {
		h.logError("API", "UpdateRecordingNotes: Failed to update recording", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update recording"})
	}

	return c.JSON(fiber.Map{"data": rec, "message": "Recording updated"})
}

// GetRecordingConfig returns tenant-level recording configuration
func (h *Handler) GetRecordingConfig(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetRecordingConfig: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)

	var config models.RecordingConfig
	if err := h.DB.Where("tenant_id = ?", tenantID).First(&config).Error; err != nil {
		// Return default config if none exists
		return c.JSON(fiber.Map{"data": models.RecordingConfig{TenantID: tenantID}})
	}

	return c.JSON(fiber.Map{"data": config})
}

// =====================
// IVR Menus
// =====================

func (h *Handler) ListIVRMenus(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListIVRMenus: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var menus []models.IVRMenu
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Preload("Options").Find(&menus).Error; err != nil {
		h.logError("API", "ListIVRMenus: Failed to fetch IVR menus", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch IVR menus"})
	}
	for i := range menus {
		menus[i].FlowData = models.EffectiveIVRFlow(&menus[i])
	}

	return c.JSON(fiber.Map{"data": menus})
}

func (h *Handler) CreateIVRMenu(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateIVRMenu: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var menu models.IVRMenu
	if err := c.BodyParser(&menu); err != nil {
		h.logWarn("API", "CreateIVRMenu: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	menu.TenantID = middleware.GetTenantID(c)
	if resp, blocked := enforceLimit(c, h.DB, menu.TenantID, models.LimitIVRMenus, 1); blocked {
		return resp
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, menu.TenantID, models.LiteralCandidate(models.NumberKindIVR, 0, menu.Extension)); blocked {
		return resp
	}

	if err := models.PrepareIVRMenuForSave(&menu); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := models.ValidateIVRMenu(h.DB, menu.TenantID, &menu); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Create(&menu).Error; err != nil {
		h.logError("API", "CreateIVRMenu: Failed to create IVR menu", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create IVR menu"})
	}

	h.prepareMenu(&menu)
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": menu, "message": "IVR menu created"})
}

func (h *Handler) GetIVRMenu(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetIVRMenu: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var menu models.IVRMenu

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Preload("Options").First(&menu).Error; err != nil {
		h.logWarn("API", "GetIVRMenu: IVR menu not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "IVR menu not found"})
	}
	// What a call runs: an unconverted key list is shown as its flow.
	menu.FlowData = models.EffectiveIVRFlow(&menu)

	return c.JSON(fiber.Map{"data": menu})
}

func (h *Handler) UpdateIVRMenu(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateIVRMenu: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var menu models.IVRMenu

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&menu).Error; err != nil {
		h.logWarn("API", "UpdateIVRMenu: IVR menu not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "IVR menu not found"})
	}

	beforeExt, wasEnabled := menu.Extension, menu.Enabled
	if err := bindRecord(c, &menu); err != nil {
		h.logWarn("API", "UpdateIVRMenu: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if resp, blocked := h.rejectChangedNumbers(c, menu.TenantID, models.NumberKindIVR, menu.ID,
		[]string{beforeExt}, []string{menu.Extension}, wasEnabled, menu.Enabled); blocked {
		return resp
	}

	if err := models.PrepareIVRMenuForSave(&menu); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := models.ValidateIVRMenu(h.DB, menu.TenantID, &menu); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Save(&menu).Error; err != nil {
		h.logError("API", "UpdateIVRMenu: Failed to update IVR menu", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update IVR menu"})
	}
	// The flow replaces any older key list.
	h.DB.Where("ivr_menu_id = ?", menu.ID).Delete(&models.IVRMenuOption{})

	h.prepareMenu(&menu)
	h.reloadXML()
	return c.JSON(fiber.Map{"data": menu, "message": "IVR menu updated"})
}

func (h *Handler) DeleteIVRMenu(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteIVRMenu: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.IVRMenu{}).Error; err != nil {
		h.logError("API", "DeleteIVRMenu: Failed to delete IVR menu", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete IVR menu"})
	}

	h.reloadXML()
	return c.JSON(fiber.Map{"message": "IVR menu deleted"})
}

// TestIVRMenu initiates a test call to an IVR menu for validation
func (h *Handler) TestIVRMenu(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "TestIVRMenu: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	menuID, err := strconv.Atoi(c.Params("id"))
	if err != nil || menuID <= 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid menu ID"})
	}

	// Verify menu exists and belongs to tenant
	var menu models.IVRMenu
	if err := h.DB.Where("id = ? AND tenant_id = ?", menuID, tenantID).First(&menu).Error; err != nil {
		h.logWarn("API", "TestIVRMenu: IVR menu not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "IVR menu not found"})
	}

	// The test rings one of the tenant's extensions (the admin's phone) and,
	// when answered, sends it into the menu.
	var body struct {
		Extension string `json:"extension"`
	}
	_ = c.BodyParser(&body)
	ext, ok := models.ResolveDestinationExtension(h.DB, tenantID, models.DestExtension, strings.TrimSpace(body.Extension))
	if !ok {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose the extension to ring for the test"})
	}
	if !ivrTestDialable.MatchString(menu.Extension) || !ivrTestDialable.MatchString(ext) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The menu needs a numeric extension to be tested"})
	}
	if !menu.Enabled {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enable the menu before testing it"})
	}

	// Check ESL is connected before attempting test call
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logError("API", "TestIVRMenu: ESL not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Call system not available"})
	}

	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil || !ivrTestDomain.MatchString(tenant.Domain) {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve tenant"})
	}

	// Every value in the command is a validated number or domain, so
	// nothing a user typed (such as the menu name) reaches FreeSWITCH.
	cmd := fmt.Sprintf("originate {origination_caller_id_name=IVR_Test,origination_caller_id_number=%s,domain_name=%s,originator=ivr_test_%d}user/%s@%s %s XML %s",
		menu.Extension, tenant.Domain, menuID, ext, tenant.Domain, menu.Extension, tenant.Domain)

	uuid, err := h.ESLManager.BgAPI(cmd)
	if err != nil {
		h.logError("API", "TestIVRMenu: Failed to originate test call", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to initiate test call"})
	}

	h.logInfo("API", fmt.Sprintf("TestIVRMenu: ringing %s for menu %d (uuid: %s)", ext, menuID, uuid), h.reqFields(c, nil))
	return c.JSON(fiber.Map{
		"message":   "Ringing extension " + ext,
		"menu_id":   menuID,
		"extension": ext,
		"uuid":      uuid,
	})
}

var (
	ivrTestDialable = regexp.MustCompile(`^[0-9*#]{1,20}$`)
	ivrTestDomain   = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
)

// =====================
// Queues
// =====================

func (h *Handler) ListQueues(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListQueues: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var queues []models.Queue
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Preload("Agents").Find(&queues).Error; err != nil {
		h.logError("API", "ListQueues: Failed to fetch queues", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch queues"})
	}

	return c.JSON(fiber.Map{"data": queues})
}

// queueInput is the body of create/update queue requests. It uses the
// model's field names; a field left out of the body keeps its stored value
// on update (and the model default on create).
type queueInput struct {
	Name               *string `json:"name"`
	Extension          *string `json:"extension"`
	Strategy           *string `json:"strategy"`
	MohSound           *string `json:"moh_sound"`
	MaxWaitTime        *int    `json:"max_wait_time"`
	MaxWaitTimeNoAgent *int    `json:"max_wait_time_no_agent"`
	TierRulesApply     *bool   `json:"tier_rules_apply"`
	TierRuleWaitSec    *int    `json:"tier_rule_wait_sec"`
	JoinSound          *string `json:"join_sound"`
	AnnounceSound      *string `json:"announce_sound"`
	AnnounceFrequency  *int    `json:"announce_frequency"`
	AnnouncePosition   *bool   `json:"announce_position"`
	AnnounceWaitTime   *bool   `json:"announce_wait_time"`
	ExitAction         *string `json:"exit_action"`
	ExitDestination    *string `json:"exit_destination"`
	Enabled            *bool   `json:"enabled"`

	WrapUpTime        *int `json:"wrap_up_time"`
	RejectDelayTime   *int `json:"reject_delay_time"`
	BusyDelayTime     *int `json:"busy_delay_time"`
	NoAnswerDelayTime *int `json:"no_answer_delay_time"`
	MaxNoAnswer       *int `json:"max_no_answer"`

	CallbackEnabled       *bool   `json:"callback_enabled"`
	CallbackThreshold     *int    `json:"callback_threshold"`
	CallbackCallerID      *string `json:"callback_caller_id"`
	CallbackInternational *bool   `json:"callback_international"`
	CallbackMaxAttempts   *int    `json:"callback_max_attempts"`
	CallbackRetryDelay    *int    `json:"callback_retry_delay"`
	CallbackExpireHours   *int    `json:"callback_expire_hours"`

	ReturnHours   *int `json:"return_hours"`
	ReturnRingSec *int `json:"return_ring_sec"`

	AnswerWithin *int    `json:"answer_within"`
	AlertShare   *int    `json:"alert_share"`
	AlertWait    *int    `json:"alert_wait"`
	AlertEmails  *string `json:"alert_emails"`

	SkillWait       *int                     `json:"skill_wait"`
	SurveyOn        *bool                    `json:"survey_on"`
	SurveyQuestions *[]models.SurveyQuestion `json:"survey_questions"`
	SurveyDays      *int                     `json:"survey_days"`
	// Agents, when present, is the queue's whole list of extension agents
	// (tiers). Each entry names a tenant extension; entries already on the
	// queue keep their row (and so their live status), others are added,
	// and extension agents not listed are removed. Agents not tied to an
	// extension (added via /queues/:id/agents) are left alone.
	Agents *[]queueAgentInput `json:"agents"`
}

type queueAgentInput struct {
	ExtensionID  uint `json:"extension_id"`
	TierLevel    int  `json:"tier_level"`
	TierPosition int  `json:"tier_position"`
}

// queueStrategies are mod_callcenter's strategies; older UI values are
// mapped to them.
var queueStrategies = map[string]models.QueueStrategy{
	"ring-all":                    models.QueueStrategyRingAll,
	"longest-idle-agent":          models.QueueStrategyLongestIdle,
	"round-robin":                 models.QueueStrategyRoundRobin,
	"top-down":                    models.QueueStrategyTopDown,
	"agent-with-least-talk-time":  models.QueueStrategyAgentWithLeast,
	"agent-with-fewest-calls":     models.QueueStrategyFewestCalls,
	"sequentially-by-agent-order": models.QueueStrategySequentially,
	"ring-progressively":          models.QueueStrategyRingProgressively,
	"random":                      models.QueueStrategyRandom,
	"simultaneous":                models.QueueStrategyRingAll,
	"longest-idle":                models.QueueStrategyLongestIdle,
}

var queueExitActions = map[string]bool{
	"": true, "hangup": true, "voicemail": true, "extension": true,
	"queue": true, "ring_group": true, "ivr": true,
}

func nonNegative(name string, v *int) error {
	if *v < 0 {
		return inputError(name + " must not be negative")
	}
	return nil
}

// apply copies the fields present in the body onto q and returns the
// columns it set.
func (in *queueInput) apply(q *models.Queue) ([]string, error) {
	var cols []string
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, inputError("name is required")
		}
		// A name already saved is accepted unchanged, so an old queue can
		// still be edited.
		if name != q.Name && !models.ValidQueueName(name) {
			return nil, inputError("a queue name can't contain @, quotes, \\ or |")
		}
		q.Name = name
		cols = append(cols, "name")
	}
	if in.Extension != nil {
		q.Extension = strings.TrimSpace(*in.Extension)
		cols = append(cols, "extension")
	}
	if in.Strategy != nil {
		s, ok := queueStrategies[*in.Strategy]
		if *in.Strategy == "" {
			s, ok = models.QueueStrategyLongestIdle, true
		}
		if !ok {
			return nil, inputError("unknown strategy " + *in.Strategy)
		}
		q.Strategy = s
		cols = append(cols, "strategy")
	}
	if in.MohSound != nil {
		moh := strings.TrimSpace(*in.MohSound)
		if moh == "default" {
			moh = "" // callcenter.conf falls back to local_stream://default
		}
		q.MohSound = moh
		cols = append(cols, "moh_sound")
	}
	ints := []struct {
		name string
		in   *int
		dst  *int
	}{
		{"max_wait_time", in.MaxWaitTime, &q.MaxWaitTime},
		{"max_wait_time_no_agent", in.MaxWaitTimeNoAgent, &q.MaxWaitTimeNoAgent},
		{"tier_rule_wait_sec", in.TierRuleWaitSec, &q.TierRuleWaitSec},
		{"announce_frequency", in.AnnounceFrequency, &q.AnnounceFrequency},
		{"callback_threshold", in.CallbackThreshold, &q.CallbackThreshold},
	}
	for _, f := range ints {
		if f.in == nil {
			continue
		}
		if err := nonNegative(f.name, f.in); err != nil {
			return nil, err
		}
		*f.dst = *f.in
		cols = append(cols, f.name)
	}
	bools := []struct {
		name string
		in   *bool
		dst  *bool
	}{
		{"tier_rules_apply", in.TierRulesApply, &q.TierRulesApply},
		{"announce_position", in.AnnouncePosition, &q.AnnouncePosition},
		{"announce_wait_time", in.AnnounceWaitTime, &q.AnnounceWaitTime},
		{"callback_enabled", in.CallbackEnabled, &q.CallbackEnabled},
		{"callback_international", in.CallbackInternational, &q.CallbackInternational},
		{"survey_on", in.SurveyOn, &q.SurveyOn},
		{"enabled", in.Enabled, &q.Enabled},
	}
	for _, f := range bools {
		if f.in != nil {
			*f.dst = *f.in
			cols = append(cols, f.name)
		}
	}
	ranges := []struct {
		name     string
		in       *int
		dst      *int
		min, max int
	}{
		{"wrap_up_time", in.WrapUpTime, &q.WrapUpTime, 0, 3600},
		{"reject_delay_time", in.RejectDelayTime, &q.RejectDelayTime, 0, 3600},
		{"busy_delay_time", in.BusyDelayTime, &q.BusyDelayTime, 0, 3600},
		{"no_answer_delay_time", in.NoAnswerDelayTime, &q.NoAnswerDelayTime, 0, 3600},
		{"max_no_answer", in.MaxNoAnswer, &q.MaxNoAnswer, 0, 100},
		{"callback_max_attempts", in.CallbackMaxAttempts, &q.CallbackMaxAttempts, 1, 10},
		{"callback_retry_delay", in.CallbackRetryDelay, &q.CallbackRetryDelay, 30, 86400},
		{"callback_expire_hours", in.CallbackExpireHours, &q.CallbackExpireHours, 1, 72},
		{"return_hours", in.ReturnHours, &q.ReturnHours, 0, models.MaxReturnHours},
		{"return_ring_sec", in.ReturnRingSec, &q.ReturnRingSec, models.MinReturnRing, models.MaxReturnRing},
		{"answer_within", in.AnswerWithin, &q.AnswerWithin, 1, maxAnswerWithin},
		{"alert_share", in.AlertShare, &q.AlertShare, 0, 100},
		{"alert_wait", in.AlertWait, &q.AlertWait, 0, 86400},
		{"skill_wait", in.SkillWait, &q.SkillWait, 0, models.MaxSkillWait},
		{"survey_days", in.SurveyDays, &q.SurveyDays, 1, models.MaxSurveyDays},
	}
	for _, f := range ranges {
		if f.in == nil {
			continue
		}
		if *f.in < f.min || *f.in > f.max {
			return nil, inputError(fmt.Sprintf("%s must be %d to %d", f.name, f.min, f.max))
		}
		*f.dst = *f.in
		cols = append(cols, f.name)
	}
	if in.SurveyQuestions != nil {
		q.SurveyQuestions = *in.SurveyQuestions
		cols = append(cols, "survey_questions")
	}
	if in.CallbackCallerID != nil {
		q.CallbackCallerID = strings.TrimSpace(*in.CallbackCallerID)
		cols = append(cols, "callback_caller_id")
	}
	if in.AlertEmails != nil {
		to, bad := models.ReadEmails(*in.AlertEmails)
		if bad != "" {
			return nil, inputError(bad + " isn't an email address")
		}
		if q.AlertEmails = strings.Join(to, ", "); len(q.AlertEmails) > 1000 {
			return nil, inputError("that's too many email addresses")
		}
		cols = append(cols, "alert_emails")
	}
	if in.JoinSound != nil {
		q.JoinSound = strings.TrimSpace(*in.JoinSound)
		cols = append(cols, "join_sound")
	}
	if in.AnnounceSound != nil {
		q.AnnounceSound = strings.TrimSpace(*in.AnnounceSound)
		cols = append(cols, "announce_sound")
	}
	if in.ExitAction != nil {
		if !queueExitActions[*in.ExitAction] {
			return nil, inputError("unknown exit_action " + *in.ExitAction)
		}
		q.ExitAction = *in.ExitAction
		cols = append(cols, "exit_action")
	}
	if in.ExitDestination != nil {
		q.ExitDestination = strings.TrimSpace(*in.ExitDestination)
		cols = append(cols, "exit_destination")
	}
	if (q.ExitAction == "" || q.ExitAction == "hangup") && q.ExitDestination != "" {
		q.ExitDestination = ""
		cols = append(cols, "exit_destination")
	}
	return cols, nil
}

// checkCallbackCallerID refuses a callback caller ID that isn't one of the
// tenant's numbers. One already saved is kept, so a queue can still be
// edited after its number goes; callbacks then use the next choice.
func checkCallbackCallerID(tx *gorm.DB, q *models.Queue, saved string) error {
	if q.CallbackCallerID == "" || q.CallbackCallerID == saved || models.OwnsNumber(tx, q.TenantID, q.CallbackCallerID) {
		return nil
	}
	return inputError("callback_caller_id must be one of your numbers")
}

// syncQueueAgents makes q's agent (tier) rows match in. Rows for extensions
// already on the queue are updated in place so their status survives.
func syncQueueAgents(tx *gorm.DB, q *models.Queue, in []queueAgentInput) error {
	var tenant models.Tenant
	if err := tx.Select("id", "domain").First(&tenant, q.TenantID).Error; err != nil {
		return err
	}
	var existing []models.QueueAgent
	if err := tx.Where("queue_id = ? AND tenant_id = ?", q.ID, q.TenantID).Find(&existing).Error; err != nil {
		return err
	}
	byExt := make(map[uint]*models.QueueAgent, len(existing))
	keep := make(map[uint]bool, len(in)) // QueueAgent IDs to keep
	for i := range existing {
		if existing[i].ExtensionID != 0 {
			byExt[existing[i].ExtensionID] = &existing[i]
		} else {
			// Added through the agent endpoint with a custom name and
			// contact, not tied to an extension: managed there.
			keep[existing[i].ID] = true
		}
	}

	seen := make(map[uint]bool, len(in)) // extension IDs already handled
	for i, a := range in {
		if a.ExtensionID == 0 {
			return inputError("agent extension_id is required")
		}
		if seen[a.ExtensionID] {
			continue // listed twice: first entry wins
		}
		seen[a.ExtensionID] = true
		if a.TierLevel < 0 || a.TierPosition < 0 {
			return inputError("agent tier_level and tier_position must not be negative")
		}
		level, pos := a.TierLevel, a.TierPosition
		if level == 0 {
			level = 1
		}
		if pos == 0 {
			pos = i + 1
		}

		if row, ok := byExt[a.ExtensionID]; ok {
			keep[row.ID] = true
			set := map[string]interface{}{"tier_level": level, "tier_position": pos}
			// Rewrite the name and dial string too: older rows could be
			// saved with any value, and a tenant's domain can change.
			var ext models.Extension
			if tx.Select("id", "extension").Where("id = ? AND tenant_id = ?", a.ExtensionID, q.TenantID).First(&ext).Error == nil {
				name := fmt.Sprintf("%s@%s", ext.Extension, tenant.Domain)
				set["agent_name"], set["contact"] = name, "user/"+name
			}
			if err := tx.Model(row).Updates(set).Error; err != nil {
				return err
			}
			continue
		}

		var ext models.Extension
		if err := tx.Select("id", "extension").Where("id = ? AND tenant_id = ?", a.ExtensionID, q.TenantID).First(&ext).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return inputError(fmt.Sprintf("extension %d does not exist", a.ExtensionID))
			}
			return err
		}
		// Agent name and contact follow what callcenter.conf generation and
		// the *90/*91 agent login codes expect: ext@domain, user/ext@domain.
		name := fmt.Sprintf("%s@%s", ext.Extension, tenant.Domain)
		row := models.QueueAgent{
			QueueID:      q.ID,
			ExtensionID:  ext.ID,
			TenantID:     q.TenantID,
			AgentName:    name,
			Contact:      "user/" + name,
			TierLevel:    level,
			TierPosition: pos,
			Status:       models.AgentStatusLoggedOut,
			State:        models.AgentStateIdle,
		}
		// Already an agent in another queue: same person, same status.
		var existing models.QueueAgent
		if tx.Where("tenant_id = ? AND agent_name = ?", q.TenantID, name).
			Order("updated_at DESC").First(&existing).Error == nil {
			row.Status = existing.Status
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		keep[row.ID] = true
	}

	var drop []uint
	for _, row := range existing {
		if !keep[row.ID] {
			drop = append(drop, row.ID)
		}
	}
	if len(drop) > 0 {
		return tx.Where("id IN ? AND queue_id = ? AND tenant_id = ?", drop, q.ID, q.TenantID).
			Delete(&models.QueueAgent{}).Error
	}
	return nil
}

func (h *Handler) loadQueue(tenantID uint, id int) (models.Queue, error) {
	var q models.Queue
	err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Agents", func(db *gorm.DB) *gorm.DB { return db.Order("tier_level ASC, tier_position ASC, id ASC") }).
		First(&q).Error
	return q, err
}

func (h *Handler) queueTxError(c *fiber.Ctx, op string, err error) error {
	var ie inputError
	if errors.As(err, &ie) {
		h.logWarn("API", op+": "+ie.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": ie.Error()})
	}
	h.logError("API", op+": Failed to save queue", h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save queue"})
}

func (h *Handler) CreateQueue(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateQueue: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)

	var input queueInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "CreateQueue: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if input.Name == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "name is required"})
	}

	if resp, blocked := enforceLimit(c, h.DB, tenantID, models.LimitQueues, 1); blocked {
		return resp
	}
	if input.Extension != nil {
		if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindQueue, 0, *input.Extension)); blocked {
			return resp
		}
	}

	queue := models.Queue{TenantID: tenantID}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		wasMusic, wasAnnounce, wasJoin, wasSurvey := queue.MohSound, queue.AnnounceSound, queue.JoinSound, queue.QueueSurvey
		cols, err := input.apply(&queue)
		if err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Hold music", wasMusic, queue.MohSound); err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Announcement", wasAnnounce, queue.AnnounceSound); err != nil {
			return err
		}
		if queue.JoinSound != "" && queue.JoinSound != wasJoin {
			if err := models.ValidateIVRAudio(tx, tenantID, queue.JoinSound); err != nil {
				return inputError("Message when a caller joins: " + err.Error())
			}
		}
		if input.SurveyOn != nil || input.SurveyQuestions != nil {
			if queue.SurveyDays == 0 { // a new queue, before the column's default
				queue.SurveyDays = 30
			}
			if err := queue.CheckSurvey(tx, tenantID, wasSurvey); err != nil {
				return inputError(sentence(err))
			}
		}
		if err := checkDestinations(tx, tenantID, [2]string{queue.ExitAction, queue.ExitDestination}); err != nil {
			return inputError("Exit destination: " + err.Error())
		}
		if err := checkCallbackCallerID(tx, &queue, ""); err != nil {
			return err
		}
		// GORM inserts the column default for a zero value (e.g. enabled,
		// tier_rules_apply, max_wait_time_no_agent) and reads it back into
		// queue, so write what was asked from a copy taken before the insert.
		want := queue
		if err := tx.Create(&queue).Error; err != nil {
			return err
		}
		if len(cols) > 0 {
			if err := tx.Model(&queue).Select(cols).Updates(&want).Error; err != nil {
				return err
			}
		}
		if input.Agents != nil {
			return syncQueueAgents(tx, &queue, *input.Agents)
		}
		return nil
	})
	if err != nil {
		return h.queueTxError(c, "CreateQueue", err)
	}

	queue, _ = h.loadQueue(tenantID, int(queue.ID))
	h.reloadCallcenter()
	h.syncQueueLive(tenantID, queue.ID, "")
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": queue, "message": "Queue created"})
}

func (h *Handler) GetQueue(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetQueue: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	queue, err := h.loadQueue(middleware.GetTenantID(c), id)
	if err != nil {
		h.logWarn("API", "GetQueue: Queue not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Queue not found"})
	}

	return c.JSON(fiber.Map{"data": queue})
}

func (h *Handler) UpdateQueue(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateQueue: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.Atoi(c.Params("id"))
	var queue models.Queue

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&queue).Error; err != nil {
		h.logWarn("API", "UpdateQueue: Queue not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Queue not found"})
	}

	oldName := queue.Name
	var input queueInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "UpdateQueue: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if resp, blocked := h.rejectChangedNumbers(c, tenantID, models.NumberKindQueue, queue.ID,
		[]string{queue.Extension}, []string{derefOr(input.Extension, queue.Extension)},
		queue.Enabled, derefOr(input.Enabled, queue.Enabled)); blocked {
		return resp
	}

	savedCallerID := queue.CallbackCallerID
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		wasMusic, wasAnnounce, wasJoin, wasSurvey := queue.MohSound, queue.AnnounceSound, queue.JoinSound, queue.QueueSurvey
		cols, err := input.apply(&queue)
		if err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Hold music", wasMusic, queue.MohSound); err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Announcement", wasAnnounce, queue.AnnounceSound); err != nil {
			return err
		}
		if queue.JoinSound != "" && queue.JoinSound != wasJoin {
			if err := models.ValidateIVRAudio(tx, tenantID, queue.JoinSound); err != nil {
				return inputError("Message when a caller joins: " + err.Error())
			}
		}
		if input.SurveyOn != nil || input.SurveyQuestions != nil {
			if queue.SurveyDays == 0 { // a new queue, before the column's default
				queue.SurveyDays = 30
			}
			if err := queue.CheckSurvey(tx, tenantID, wasSurvey); err != nil {
				return inputError(sentence(err))
			}
		}
		if err := checkDestinations(tx, tenantID, [2]string{queue.ExitAction, queue.ExitDestination}); err != nil {
			return inputError("Exit destination: " + err.Error())
		}
		if err := checkCallbackCallerID(tx, &queue, savedCallerID); err != nil {
			return err
		}
		if len(cols) > 0 {
			if err := tx.Model(&queue).Select(cols).Updates(&queue).Error; err != nil {
				return err
			}
		}
		// Agents left out of the body are kept.
		if input.Agents != nil {
			return syncQueueAgents(tx, &queue, *input.Agents)
		}
		return nil
	})
	if err != nil {
		return h.queueTxError(c, "UpdateQueue", err)
	}

	queue, _ = h.loadQueue(tenantID, id)
	h.reloadCallcenter()
	h.syncQueueLive(tenantID, uint(id), oldName)
	return c.JSON(fiber.Map{"data": queue, "message": "Queue updated"})
}

func (h *Handler) DeleteQueue(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteQueue: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))

	var gone models.Queue
	h.DB.Select("id", "name").Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&gone)
	// The queue's agent rows go with it: left behind, they kept the
	// extension an agent for *90 / *22 and in mod_callcenter's agent list.
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("queue_id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.QueueAgent{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.Queue{}).Error
	})
	if err != nil {
		h.logError("API", "DeleteQueue: Failed to delete queue", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete queue"})
	}

	h.reloadCallcenter()
	if gone.Name != "" {
		h.syncQueueLive(middleware.GetTenantID(c), gone.ID, gone.Name)
	}
	return c.JSON(fiber.Map{"message": "Queue deleted"})
}

// =====================
// Queue Agent Management
// =====================

// ListQueueAgents lists agents for a specific queue
func (h *Handler) ListQueueAgents(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListQueueAgents: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	tenantID := middleware.GetTenantID(c)

	// Verify queue belongs to tenant
	var queue models.Queue
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&queue).Error; err != nil {
		h.logWarn("API", "ListQueueAgents: Queue not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Queue not found"})
	}

	var agents []models.QueueAgent
	if err := h.DB.Where("queue_id = ? AND tenant_id = ?", id, tenantID).Order("tier_level ASC, tier_position ASC").Find(&agents).Error; err != nil {
		h.logError("API", "ListQueueAgents: Failed to fetch agents", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch agents"})
	}

	return c.JSON(fiber.Map{"data": agents})
}

// AddQueueAgent adds an agent to a queue
func (h *Handler) AddQueueAgent(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "AddQueueAgent: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	tenantID := middleware.GetTenantID(c)

	// Verify queue belongs to tenant
	var queue models.Queue
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&queue).Error; err != nil {
		h.logWarn("API", "AddQueueAgent: Queue not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Queue not found"})
	}

	// Only the extension and its place in the queue come from the request:
	// the name, dial string and status go to FreeSWITCH, so the server sets
	// them, the same way a queue save does.
	var in queueAgentInput
	if err := c.BodyParser(&in); err != nil {
		h.logWarn("API", "AddQueueAgent: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	var agent models.QueueAgent
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var rows []models.QueueAgent
		if err := tx.Where("queue_id = ? AND tenant_id = ? AND extension_id <> 0", id, tenantID).
			Order("tier_level ASC, tier_position ASC, id ASC").Find(&rows).Error; err != nil {
			return err
		}
		if in.TierPosition == 0 {
			in.TierPosition = len(rows) + 1
		}
		// The agents already there keep their places; adding one of them
		// again moves it.
		agents := make([]queueAgentInput, 0, len(rows)+1)
		for _, r := range rows {
			if r.ExtensionID != in.ExtensionID {
				agents = append(agents, queueAgentInput{ExtensionID: r.ExtensionID, TierLevel: r.TierLevel, TierPosition: r.TierPosition})
			}
		}
		if err := syncQueueAgents(tx, &queue, append(agents, in)); err != nil {
			return err
		}
		return tx.Where("queue_id = ? AND tenant_id = ? AND extension_id = ?", id, tenantID, in.ExtensionID).First(&agent).Error
	})
	if err != nil {
		return h.queueTxError(c, "AddQueueAgent", err)
	}

	h.reloadCallcenter()
	h.syncQueueLive(tenantID, uint(id), "")
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": agent, "message": "Agent added to queue"})
}

// RemoveQueueAgent removes an agent from a queue
func (h *Handler) RemoveQueueAgent(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "RemoveQueueAgent: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	agentID, _ := strconv.Atoi(c.Params("agentId"))
	tenantID := middleware.GetTenantID(c)

	// Verify queue belongs to tenant
	var queue models.Queue
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&queue).Error; err != nil {
		h.logWarn("API", "RemoveQueueAgent: Queue not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Queue not found"})
	}

	if err := h.DB.Where("id = ? AND queue_id = ? AND tenant_id = ?", agentID, id, tenantID).Delete(&models.QueueAgent{}).Error; err != nil {
		h.logError("API", "RemoveQueueAgent: Failed to remove agent", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to remove agent"})
	}

	h.reloadCallcenter()
	h.syncQueueLive(tenantID, uint(id), "")
	return c.JSON(fiber.Map{"message": "Agent removed from queue"})
}

// ownQueueAgent reports whether the caller may change an agent's status:
// admins may change anyone's, others only their own extension's.
func (h *Handler) ownQueueAgent(c *fiber.Ctx, agent *models.QueueAgent) bool {
	if isTenantAdmin(c) {
		return true
	}
	ext := h.callerExtension(c, agent.TenantID)
	domain := h.tenantDomain(agent.TenantID)
	return ext != "" && domain != "" && agent.AgentName == ext+"@"+domain
}

// PauseQueueAgent puts a signed-in agent on break, in all their queues.
func (h *Handler) PauseQueueAgent(c *fiber.Ctx) error {
	return h.setQueueAgentStatus(c, models.AgentStatusOnBreak, "Agent paused")
}

// UnpauseQueueAgent makes a signed-in agent available again.
func (h *Handler) UnpauseQueueAgent(c *fiber.Ctx) error {
	return h.setQueueAgentStatus(c, models.AgentStatusAvailable, "Agent unpaused")
}

// setQueueAgentStatus pauses or resumes an agent in all their queues.
func (h *Handler) setQueueAgentStatus(c *fiber.Ctx, status models.AgentStatus, done string) error {
	if middleware.GetClaims(c) == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	id, _ := strconv.Atoi(c.Params("id"))
	agentID, _ := strconv.Atoi(c.Params("agentId"))
	tenantID := middleware.GetTenantID(c)

	var agent models.QueueAgent
	if h.DB.Where("id = ? AND queue_id = ? AND tenant_id = ?", agentID, id, tenantID).First(&agent).Error != nil || !h.ownQueueAgent(c, &agent) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Agent not found"})
	}
	if agent.LiveStatus() == models.AgentStatusLoggedOut {
		// Pausing and then resuming them would sign them in.
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This agent isn't signed in"})
	}
	err := esl.SetAgentStatus(h.DB, h.ESLManager, tenantID, h.tenantDomain(tenantID), agent.AgentName, status)
	if errors.Is(err, esl.ErrNotConnected) {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH isn't connected. Try again shortly"})
	}
	if err != nil {
		h.logError("API", "setQueueAgentStatus: "+err.Error(), h.reqFields(c, map[string]interface{}{"agent": agent.AgentName, "status": status}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't change the agent's status"})
	}
	agent.Status = status
	return c.JSON(fiber.Map{"data": agent, "message": done})
}

// =====================
// Ring Groups
// =====================

func (h *Handler) ListRingGroups(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListRingGroups: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var groups []models.RingGroup
	if err := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Preload("Destinations").Find(&groups).Error; err != nil {
		h.logError("API", "ListRingGroups: Failed to fetch ring groups", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch ring groups"})
	}

	return c.JSON(fiber.Map{"data": groups})
}

// ringGroupInput is the body of create/update ring group requests. It uses
// the model's field names; a field left out of the body keeps its stored
// value on update (and the model default on create).
type ringGroupInput struct {
	Name                   *string `json:"name"`
	Extension              *string `json:"extension"`
	Strategy               *string `json:"strategy"`
	RingTimeout            *int    `json:"ring_timeout"`
	CallerIDNamePrefix     *string `json:"caller_id_name_prefix"`
	CallerIDNumberPrefix   *string `json:"caller_id_number_prefix"`
	TimeoutDestinationType *string `json:"timeout_destination_type"`
	TimeoutDestination     *string `json:"timeout_destination"`
	RingbackTone           *string `json:"ringback_tone"`
	AlertInfo              *string `json:"alert_info"`
	SkipBusyMembers        *bool   `json:"skip_busy_members"`
	Enabled                *bool   `json:"enabled"`
	// Destinations, when present, replaces the group's whole destination
	// set in the order given (the first rings first in sequential modes).
	Destinations *[]ringGroupDestinationInput `json:"destinations"`
}

type ringGroupDestinationInput struct {
	DestinationType string `json:"destination_type"` // extension, external
	Destination     string `json:"destination"`
	Delay           int    `json:"delay"`
	Timeout         int    `json:"timeout"`
	PromptConfirm   bool   `json:"prompt_confirm"`
}

// inputError is a request validation failure, reported as 400.
type inputError string

func (e inputError) Error() string { return string(e) }

var ringGroupStrategies = map[models.RingGroupStrategy]bool{
	models.RingStrategySimultaneous: true,
	models.RingStrategySequence:     true,
	models.RingStrategyRandom:       true,
	models.RingStrategyRoundRobin:   true,
	models.RingStrategyEnterprise:   true,
	models.RingStrategyRollover:     true,
}

// Timeout destination types handled by callcontrol's handleRingGroupTimeout
// (anything other than voicemail/extension/ivr is transferred by number).
var ringGroupTimeoutTypes = map[string]bool{
	"": true, "hangup": true, "voicemail": true, "extension": true,
	"queue": true, "ring_group": true, "ivr": true,
}

// apply copies the fields present in the body onto rg and returns the
// columns it set.
func (in *ringGroupInput) apply(rg *models.RingGroup) ([]string, error) {
	var cols []string
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, inputError("name is required")
		}
		rg.Name = name
		cols = append(cols, "name")
	}
	if in.Extension != nil {
		rg.Extension = strings.TrimSpace(*in.Extension)
		cols = append(cols, "extension")
	}
	if in.Strategy != nil {
		s := models.RingGroupStrategy(*in.Strategy)
		if s == "" {
			s = models.RingStrategySimultaneous
		}
		if !ringGroupStrategies[s] {
			return nil, inputError("unknown strategy " + *in.Strategy)
		}
		rg.Strategy = s
		cols = append(cols, "strategy")
	}
	if in.RingTimeout != nil {
		if *in.RingTimeout < 1 || *in.RingTimeout > 600 {
			return nil, inputError("ring_timeout must be between 1 and 600 seconds")
		}
		rg.RingTimeout = *in.RingTimeout
		cols = append(cols, "ring_timeout")
	}
	if in.CallerIDNamePrefix != nil {
		rg.CallerIDNamePrefix = *in.CallerIDNamePrefix
		cols = append(cols, "caller_id_name_prefix")
	}
	if in.CallerIDNumberPrefix != nil {
		rg.CallerIDNumberPrefix = *in.CallerIDNumberPrefix
		cols = append(cols, "caller_id_number_prefix")
	}
	if in.TimeoutDestinationType != nil {
		if !ringGroupTimeoutTypes[*in.TimeoutDestinationType] {
			return nil, inputError("unknown timeout_destination_type " + *in.TimeoutDestinationType)
		}
		rg.TimeoutDestinationType = *in.TimeoutDestinationType
		cols = append(cols, "timeout_destination_type")
	}
	if in.TimeoutDestination != nil {
		rg.TimeoutDestination = strings.TrimSpace(*in.TimeoutDestination)
		cols = append(cols, "timeout_destination")
	}
	if rg.TimeoutDestinationType == "" || rg.TimeoutDestinationType == "hangup" {
		// Nothing to route to: an empty destination makes the call end.
		if rg.TimeoutDestination != "" {
			rg.TimeoutDestination = ""
			cols = append(cols, "timeout_destination")
		}
	}
	if in.RingbackTone != nil {
		rg.RingbackTone = *in.RingbackTone
		cols = append(cols, "ringback_tone")
	}
	if in.AlertInfo != nil {
		rg.AlertInfo = strings.TrimSpace(*in.AlertInfo)
		if err := models.CheckRingTone(rg.AlertInfo); err != nil {
			return nil, inputError(err.Error())
		}
		cols = append(cols, "alert_info")
	}
	if in.SkipBusyMembers != nil {
		rg.SkipBusyMembers = *in.SkipBusyMembers
		cols = append(cols, "skip_busy_members")
	}
	if in.Enabled != nil {
		rg.Enabled = *in.Enabled
		cols = append(cols, "enabled")
	}
	return cols, nil
}

// ringGroupDestinations validates the requested destinations and builds the
// rows for ring group rgID. Extension destinations must name an extension of
// the tenant.
func ringGroupDestinations(tx *gorm.DB, tenantID, rgID uint, in []ringGroupDestinationInput) ([]models.RingGroupDestination, error) {
	out := make([]models.RingGroupDestination, 0, len(in))
	for _, d := range in {
		dest := strings.TrimSpace(d.Destination)
		if dest == "" {
			continue
		}
		typ := d.DestinationType
		if typ == "" || typ == "user" {
			typ = "extension"
		}
		if d.Delay < 0 || d.Timeout < 0 {
			return nil, inputError("destination delay and timeout must not be negative")
		}
		row := models.RingGroupDestination{
			RingGroupID:     rgID,
			TenantID:        tenantID,
			DestinationType: typ,
			Destination:     dest,
			Delay:           d.Delay,
			Timeout:         d.Timeout,
			Priority:        len(out) + 1,
			PromptConfirm:   d.PromptConfirm,
		}
		switch typ {
		case "extension":
			var ext models.Extension
			if err := tx.Select("id").Where("tenant_id = ? AND extension = ?", tenantID, dest).First(&ext).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, inputError("extension " + dest + " does not exist")
				}
				return nil, err
			}
			row.ExtensionID = ext.ID
		case "external":
		default:
			return nil, inputError("unknown destination_type " + d.DestinationType)
		}
		out = append(out, row)
	}
	return out, nil
}

// replaceRingGroupDestinations swaps the destination set of rg for rows.
func replaceRingGroupDestinations(tx *gorm.DB, rg *models.RingGroup, rows []models.RingGroupDestination) error {
	if err := tx.Unscoped().Where("ring_group_id = ? AND tenant_id = ?", rg.ID, rg.TenantID).
		Delete(&models.RingGroupDestination{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

func (h *Handler) loadRingGroup(tenantID uint, id int) (models.RingGroup, error) {
	var rg models.RingGroup
	err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Destinations", func(db *gorm.DB) *gorm.DB { return db.Order("priority ASC, id ASC") }).
		First(&rg).Error
	return rg, err
}

// ringGroupTxError maps a create/update transaction error to a response.
func (h *Handler) ringGroupTxError(c *fiber.Ctx, op string, err error) error {
	var ie inputError
	if errors.As(err, &ie) {
		h.logWarn("API", op+": "+ie.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": ie.Error()})
	}
	h.logError("API", op+": Failed to save ring group", h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save ring group"})
}

func (h *Handler) CreateRingGroup(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateRingGroup: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)

	var input ringGroupInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "CreateRingGroup: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if input.Name == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "name is required"})
	}

	if resp, blocked := enforceLimit(c, h.DB, tenantID, models.LimitRingGroups, 1); blocked {
		return resp
	}
	if input.Extension != nil {
		if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindRingGroup, 0, *input.Extension)); blocked {
			return resp
		}
	}

	rg := models.RingGroup{TenantID: tenantID, Strategy: models.RingStrategySimultaneous, RingTimeout: 30, Enabled: true, SkipBusyMembers: true}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		wasRingback := rg.RingbackTone
		cols, err := input.apply(&rg)
		if err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Ringback tone", wasRingback, rg.RingbackTone); err != nil {
			return err
		}
		if err := checkDestinations(tx, tenantID, [2]string{rg.TimeoutDestinationType, rg.TimeoutDestination}); err != nil {
			return inputError("Timeout destination: " + err.Error())
		}
		// GORM inserts the column default for a zero value (enabled and
		// skip_busy_members default to true) and reads it back into rg,
		// so write what was asked from a copy taken before the insert.
		want := rg
		if err := tx.Create(&rg).Error; err != nil {
			return err
		}
		if len(cols) > 0 {
			if err := tx.Model(&rg).Select(cols).Updates(&want).Error; err != nil {
				return err
			}
		}
		if input.Destinations != nil {
			rows, err := ringGroupDestinations(tx, tenantID, rg.ID, *input.Destinations)
			if err != nil {
				return err
			}
			return replaceRingGroupDestinations(tx, &rg, rows)
		}
		return nil
	})
	if err != nil {
		return h.ringGroupTxError(c, "CreateRingGroup", err)
	}

	rg, _ = h.loadRingGroup(tenantID, int(rg.ID))
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": rg, "message": "Ring group created"})
}

func (h *Handler) GetRingGroup(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetRingGroup: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	group, err := h.loadRingGroup(middleware.GetTenantID(c), id)
	if err != nil {
		h.logWarn("API", "GetRingGroup: Ring group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Ring group not found"})
	}

	return c.JSON(fiber.Map{"data": group})
}

func (h *Handler) UpdateRingGroup(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateRingGroup: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.Atoi(c.Params("id"))
	var rg models.RingGroup

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&rg).Error; err != nil {
		h.logWarn("API", "UpdateRingGroup: Ring group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Ring group not found"})
	}

	var input ringGroupInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("API", "UpdateRingGroup: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if resp, blocked := h.rejectChangedNumbers(c, tenantID, models.NumberKindRingGroup, rg.ID,
		[]string{rg.Extension}, []string{derefOr(input.Extension, rg.Extension)},
		rg.Enabled, derefOr(input.Enabled, rg.Enabled)); blocked {
		return resp
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		wasRingback := rg.RingbackTone
		cols, err := input.apply(&rg)
		if err != nil {
			return err
		}
		if err := h.checkChangedSound(tenantID, "Ringback tone", wasRingback, rg.RingbackTone); err != nil {
			return err
		}
		if err := checkDestinations(tx, tenantID, [2]string{rg.TimeoutDestinationType, rg.TimeoutDestination}); err != nil {
			return inputError("Timeout destination: " + err.Error())
		}
		if len(cols) > 0 {
			if err := tx.Model(&rg).Select(cols).Updates(&rg).Error; err != nil {
				return err
			}
		}
		// Destinations left out of the body are kept.
		if input.Destinations != nil {
			rows, err := ringGroupDestinations(tx, tenantID, rg.ID, *input.Destinations)
			if err != nil {
				return err
			}
			return replaceRingGroupDestinations(tx, &rg, rows)
		}
		return nil
	})
	if err != nil {
		return h.ringGroupTxError(c, "UpdateRingGroup", err)
	}

	rg, _ = h.loadRingGroup(tenantID, id)
	h.reloadXML()
	return c.JSON(fiber.Map{"data": rg, "message": "Ring group updated"})
}

func (h *Handler) DeleteRingGroup(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteRingGroup: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).Delete(&models.RingGroup{}).Error; err != nil {
		h.logError("API", "DeleteRingGroup: Failed to delete ring group", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete ring group"})
	}

	h.reloadXML()
	return c.JSON(fiber.Map{"message": "Ring group deleted"})
}

// =====================
// Conferences
// =====================

func (h *Handler) ListConferences(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListConferences: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	var conferences []models.Conference
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("name").Find(&conferences).Error; err != nil {
		h.logError("API", "ListConferences: Failed to fetch conferences", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch conferences"})
	}
	dialIn := h.conferenceDialIns(tenantID, conferences)

	if isTenantAdmin(c) {
		rooms := make([]portalConference, len(conferences))
		for i, conf := range conferences {
			rooms[i] = portalConference{Conference: conf, HasPIN: conf.PIN != "", Owned: true, DialIn: dialIn[conf.ID]}
		}
		return c.JSON(fiber.Map{"data": rooms})
	}
	// The PINs let anyone into the room, and the moderator's lets them run
	// it: users only learn that there is one, except in their own rooms.
	me := h.callerExtensionID(c, tenantID)
	rooms := make([]portalConference, len(conferences))
	for i, conf := range conferences {
		own := me > 0 && conf.OwnerExtensionID != nil && *conf.OwnerExtensionID == me
		rooms[i] = portalConference{Conference: conf, HasPIN: conf.PIN != "", Owned: own, DialIn: dialIn[conf.ID]}
		if !own {
			rooms[i].PIN, rooms[i].ModeratorPIN = "", ""
		}
	}
	return c.JSON(fiber.Map{"data": rooms})
}

// portalConference is a conference as the list shows it. A plain user sees
// PINs only in rooms they own.
type portalConference struct {
	models.Conference
	HasPIN bool     `json:"has_pin"`
	Owned  bool     `json:"owned"`             // the caller may change or delete it
	DialIn []string `json:"dial_in,omitempty"` // the tenant's numbers that ring the room
}

// conferenceDialIns lists, per conference, the tenant's phone numbers whose
// destination is that conference.
func (h *Handler) conferenceDialIns(tenantID uint, confs []models.Conference) map[uint][]string {
	out := map[uint][]string{}
	if len(confs) == 0 {
		return out
	}
	byTarget := map[string]uint{}
	for _, c := range confs {
		byTarget[strconv.FormatUint(uint64(c.ID), 10)] = c.ID
		if c.Extension != "" {
			byTarget[c.Extension] = c.ID
		}
	}
	var dests []models.Destination
	h.DB.Select("destination_number", "destination_target").
		Where("tenant_id = ? AND destination_type = ? AND enabled = ?", tenantID, models.DestConference, true).
		Order("destination_number").Find(&dests)
	for _, d := range dests {
		if id, ok := byTarget[d.DestinationTarget]; ok && d.DestinationNumber != "" {
			out[id] = append(out[id], d.DestinationNumber)
		}
	}
	return out
}

// portalRoomInput is what a plain user may set on a room they own.
type portalRoomInput struct {
	Name          *string `json:"name"`
	Extension     *string `json:"extension"`
	PIN           *string `json:"pin"`
	ModeratorPIN  *string `json:"moderator_pin"`
	MaxMembers    *int    `json:"max_members"`
	MuteOnJoin    *bool   `json:"mute_on_join"`
	AnnounceCount *bool   `json:"announce_count"`
	JoinTones     *bool   `json:"join_tones"`
}

// adminRoomInput is what an administrator can set on any room.
type adminRoomInput struct {
	portalRoomInput
	Enabled          *bool   `json:"enabled"`
	WaitForModerator *bool   `json:"wait_for_moderator"`
	RecordConference *bool   `json:"record_conference"`
	MusicOnHold      *string `json:"music_on_hold"`
}

func (in adminRoomInput) apply(conf *models.Conference) error {
	if in.Enabled != nil {
		conf.Enabled = *in.Enabled
	}
	if in.WaitForModerator != nil {
		conf.WaitForModerator = *in.WaitForModerator
	}
	if in.RecordConference != nil {
		conf.RecordConference = *in.RecordConference
	}
	if in.MusicOnHold != nil {
		conf.MusicOnHold = strings.TrimSpace(*in.MusicOnHold)
	}
	return in.portalRoomInput.apply(conf)
}

// roomInput is the caller's kind of input, read from the request.
func roomInput(c *fiber.Ctx) (interface {
	apply(*models.Conference) error
}, error) {
	if isTenantAdmin(c) {
		var in adminRoomInput
		return &in, c.BodyParser(&in)
	}
	var in portalRoomInput
	return &in, c.BodyParser(&in)
}

var (
	conferencePINRe = regexp.MustCompile(`^[0-9]{0,12}$`)
	conferenceExtRe = regexp.MustCompile(`^[0-9]{2,10}$`)
)

// apply copies the set fields onto conf, checking them.
func (in portalRoomInput) apply(conf *models.Conference) error {
	savedExt := conf.Extension
	if in.Name != nil {
		conf.Name = strings.TrimSpace(*in.Name)
	}
	if in.Extension != nil {
		conf.Extension = strings.TrimSpace(*in.Extension)
	}
	if in.PIN != nil {
		conf.PIN = strings.TrimSpace(*in.PIN)
	}
	if in.ModeratorPIN != nil {
		conf.ModeratorPIN = strings.TrimSpace(*in.ModeratorPIN)
	}
	if in.MaxMembers != nil {
		conf.MaxMembers = *in.MaxMembers
	}
	if in.MuteOnJoin != nil {
		conf.MuteOnJoin = *in.MuteOnJoin
	}
	if in.AnnounceCount != nil {
		conf.AnnounceCount = *in.AnnounceCount
	}
	if in.JoinTones != nil {
		conf.JoinTones = *in.JoinTones
	}
	switch {
	case conf.Name == "":
		return fmt.Errorf("name is required")
	case len(conf.Name) > 100:
		return fmt.Errorf("name is too long")
	// One saved earlier is accepted unchanged, so an old room can still be
	// edited.
	case !conferenceExtRe.MatchString(conf.Extension) && (conf.Extension == "" || conf.Extension != savedExt):
		return fmt.Errorf("extension must be 2 to 10 digits")
	case !conferencePINRe.MatchString(conf.PIN) || !conferencePINRe.MatchString(conf.ModeratorPIN):
		return fmt.Errorf("PINs are up to 12 digits")
	case conf.MaxMembers < 0 || conf.MaxMembers > 500:
		return fmt.Errorf("max_members must be 0 (no limit) to 500")
	case conf.PIN != "" && conf.PIN == conf.ModeratorPIN:
		return fmt.Errorf("the moderator PIN must differ from the PIN")
	case conf.WaitForModerator && conf.ModeratorPIN == "":
		return fmt.Errorf("waiting for a moderator needs a moderator PIN")
	}
	return nil
}

// ownRoom loads conference id of the tenant, and for a plain user checks
// they own it. The response is set when it returns false.
func (h *Handler) ownRoom(c *fiber.Ctx, conf *models.Conference) (bool, error) {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.Atoi(c.Params("id"))
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(conf).Error; err != nil {
		return false, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
	}
	if isTenantAdmin(c) {
		return true, nil
	}
	me := h.callerExtensionID(c, tenantID)
	if me == 0 || conf.OwnerExtensionID == nil || *conf.OwnerExtensionID != me {
		return false, c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only the room's owner or an admin can change it"})
	}
	return true, nil
}

func (h *Handler) CreateConference(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "CreateConference: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)
	conf := models.Conference{Enabled: true, AnnounceCount: true}
	if !isTenantAdmin(c) {
		// A plain user makes a room of their own.
		me := h.callerExtensionID(c, tenantID)
		if me == 0 {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only users with an extension can make rooms"})
		}
		conf.OwnerExtensionID = &me
	}
	in, err := roomInput(c)
	if err != nil {
		h.logWarn("API", "CreateConference: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	wasMusic := conf.MusicOnHold
	if err := in.apply(&conf); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.checkChangedSound(tenantID, "Hold music", wasMusic, conf.MusicOnHold); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	conf.TenantID = tenantID
	if resp, blocked := enforceLimit(c, h.DB, conf.TenantID, models.LimitConferences, 1); blocked {
		return resp
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, conf.TenantID, models.LiteralCandidate(models.NumberKindConference, 0, conf.Extension)); blocked {
		return resp
	}

	// GORM inserts the column default for a false enabled or announce_count,
	// so save what was asked for after the insert.
	want := conf
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&conf).Error; err != nil {
			return err
		}
		conf.Enabled, conf.AnnounceCount = want.Enabled, want.AnnounceCount
		return tx.Model(&conf).Select("enabled", "announce_count").Updates(&conf).Error
	}); err != nil {
		h.logError("API", "CreateConference: Failed to create conference", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create conference"})
	}

	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": conf, "message": "Conference created"})
}

func (h *Handler) GetConference(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "GetConference: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var conf models.Conference

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&conf).Error; err != nil {
		h.logWarn("API", "GetConference: Conference not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
	}

	return c.JSON(fiber.Map{"data": conf})
}

func (h *Handler) UpdateConference(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UpdateConference: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var conf models.Conference
	if ok, resp := h.ownRoom(c, &conf); !ok {
		return resp
	}

	beforeExt, wasEnabled := conf.Extension, conf.Enabled
	in, err := roomInput(c)
	if err != nil {
		h.logWarn("API", "UpdateConference: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	wasMusic := conf.MusicOnHold
	if err := in.apply(&conf); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.checkChangedSound(conf.TenantID, "Hold music", wasMusic, conf.MusicOnHold); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if resp, blocked := h.rejectChangedNumbers(c, conf.TenantID, models.NumberKindConference, conf.ID,
		[]string{beforeExt}, []string{conf.Extension}, wasEnabled, conf.Enabled); blocked {
		return resp
	}

	if err := h.DB.Save(&conf).Error; err != nil {
		h.logError("API", "UpdateConference: Failed to update conference", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update conference"})
	}

	h.reloadXML()
	return c.JSON(fiber.Map{"data": conf, "message": "Conference updated"})
}

func (h *Handler) DeleteConference(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "DeleteConference: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var conf models.Conference
	if ok, resp := h.ownRoom(c, &conf); !ok {
		return resp
	}
	if err := h.DB.Delete(&conf).Error; err != nil {
		h.logError("API", "DeleteConference: Failed to delete conference", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete conference"})
	}

	h.reloadXML()
	return c.JSON(fiber.Map{"message": "Conference deleted"})
}

// =====================
// Numbers/DIDs
// =====================

// Numbers handlers moved to routing_handlers.go

// Routing and Dialplan handlers moved to routing_handlers.go

// =====================
// Audio Library
// =====================

func (h *Handler) ListAudioFiles(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "ListAudioFiles: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var files []models.Recording
	if err := h.DB.Where("tenant_id = ? AND type = ?", middleware.GetTenantID(c), "audio").Find(&files).Error; err != nil {
		return c.JSON(fiber.Map{"data": []interface{}{}})
	}

	return c.JSON(fiber.Map{"data": files})
}

func (h *Handler) UploadAudioFile(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		h.logWarn("API", "UploadAudioFile: Not authenticated", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	tenantID := middleware.GetTenantID(c)

	// Parse multipart form
	file, err := c.FormFile("file")
	if err != nil {
		h.logWarn("API", "UploadAudioFile: No file provided", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No file provided"})
	}

	// Validate file type (audio only)
	allowedTypes := map[string]bool{
		"audio/wav":   true,
		"audio/mp3":   true,
		"audio/mpeg":  true,
		"audio/ogg":   true,
		"audio/x-wav": true,
		"audio/x-ogg": true,
	}
	if !allowedTypes[file.Header["Content-Type"][0]] {
		h.logWarn("API", "UploadAudioFile: Invalid file type", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid file type. Allowed: wav, mp3, ogg"})
	}

	// Create uploads directory if not exists
	uploadDir := "./uploads/audio"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		h.logError("API", "UploadAudioFile: Failed to create upload directory", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create upload directory"})
	}

	// Generate unique filename
	ext := ".audio"
	if strings.Contains(file.Header["Content-Type"][0], "wav") {
		ext = ".wav"
	} else if strings.Contains(file.Header["Content-Type"][0], "mp3") || strings.Contains(file.Header["Content-Type"][0], "mpeg") {
		ext = ".mp3"
	} else if strings.Contains(file.Header["Content-Type"][0], "ogg") {
		ext = ".ogg"
	}
	filename := fmt.Sprintf("%d_%s%s", tenantID, uuid.New().String()[:8], ext)
	filePath := filepath.Join(uploadDir, filename)

	// Save file
	if err := c.SaveFile(file, filePath); err != nil {
		h.logError("API", "UploadAudioFile: Failed to save file", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save file"})
	}

	// Create recording entry
	recording := models.Recording{
		TenantID: tenantID,
		Name:     file.Filename,
		FilePath: filePath,
		FileName: filename,
		FileSize: file.Size,
		MimeType: file.Header["Content-Type"][0],
		Category: "audio",
		Enabled:  true,
	}

	if err := h.DB.Create(&recording).Error; err != nil {
		h.logError("API", "UploadAudioFile: Failed to save recording metadata", h.reqFields(c, nil))
		os.Remove(filePath) // Clean up file on DB failure
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save recording metadata"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": recording, "message": "Audio file uploaded"})
}

func (h *Handler) GetAudioFile(c *fiber.Ctx) error {
	id := c.Params("id")
	return c.JSON(fiber.Map{"data": map[string]interface{}{"id": id}})
}

func (h *Handler) DeleteAudioFile(c *fiber.Ctx) error {
	id := c.Params("id")
	return c.JSON(fiber.Map{"message": "Audio file deleted", "id": id})
}

// =====================
// Extension Profiles
// =====================

func (h *Handler) ListExtensionProfiles(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var profiles []models.ExtensionProfile
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("name ASC").Find(&profiles).Error; err != nil {
		h.logError("API", "ListExtensionProfiles: Failed to fetch extension profiles", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch extension profiles"})
	}

	// How many extensions and call handling rules each has.
	count := func(model interface{}) map[uint]int64 {
		var rows []struct {
			ProfileID uint
			Count     int64
		}
		h.DB.Model(model).Select("profile_id, count(*) as count").
			Where("tenant_id = ? AND profile_id IS NOT NULL", tenantID).Group("profile_id").Scan(&rows)
		out := map[uint]int64{}
		for _, r := range rows {
			out[r.ProfileID] = r.Count
		}
		return out
	}
	extensions, rules := count(&models.Extension{}), count(&models.CallHandlingRule{})

	type profileView struct {
		models.ExtensionProfile
		ExtensionCount int64 `json:"extension_count"`
		RuleCount      int64 `json:"rule_count"`
		// ClassName and PlaceName are its class of service's and location's,
		// for lists.
		ClassName string `json:"class_of_service_name"`
		PlaceName string `json:"location_name"`
	}
	var classes []models.ClassOfService
	h.DB.Select("id", "name").Where("tenant_id = ?", tenantID).Find(&classes)
	className := map[uint]string{}
	for _, cl := range classes {
		className[cl.ID] = cl.Name
	}
	var places []models.Location
	h.DB.Select("id", "name").Where("tenant_id = ?", tenantID).Find(&places)
	placeName := map[uint]string{}
	for _, l := range places {
		placeName[l.ID] = l.Name
	}
	response := []profileView{}
	for _, p := range profiles {
		response = append(response, profileView{p, extensions[p.ID], rules[p.ID], className[derefOr(p.ClassOfServiceID, 0)], placeName[derefOr(p.LocationID, 0)]})
	}

	return c.JSON(fiber.Map{"data": response})
}

// readLimits reads the limits a request has onto an extension's or profile's.
func readLimits(calls, phones json.RawMessage, maxCalls, maxPhones **int) (err error) {
	if len(calls) > 0 {
		if *maxCalls, err = models.ReadExtensionLimit(calls, "calls at once"); err != nil {
			return err
		}
	}
	if len(phones) > 0 {
		*maxPhones, err = models.ReadExtensionLimit(phones, "phones signed in")
	}
	return err
}

func readAddresses(in *string, list *string) (err error) {
	if in != nil {
		*list, err = models.CleanAllowedAddresses(*in)
	}
	return err
}

// readProfile reads a profile from the request onto p. What the request
// leaves out keeps its value.
func (h *Handler) readProfile(c *fiber.Ctx, p *models.ExtensionProfile) error {
	var in struct {
		Name         *string         `json:"name"`
		Color        *string         `json:"color"`
		Permissions  json.RawMessage `json:"permissions"`
		CallHandling json.RawMessage `json:"call_handling"`
		// ClassOfService: null (or 0) leaves calls to the extension.
		ClassOfService json.RawMessage `json:"class_of_service_id"`
		Tags           *[]string       `json:"tags"`
		CallerIDName   *string         `json:"outbound_caller_id_name"`
		CallerIDNumber *string         `json:"outbound_caller_id_number"`
		Emergency      *string         `json:"emergency_caller_id_number"`
		AccountCode    *string         `json:"account_code"`
		// Location: null (or 0) leaves it to the extension.
		Location    json.RawMessage `json:"location_id"`
		RingTone    *string         `json:"ring_tone"`
		CallGroup   *string         `json:"call_group"`
		PickupGroup *string         `json:"pickup_group"`
		// Limits: null for not set.
		MaxCalls         json.RawMessage `json:"max_calls"`
		MaxPhones        json.RawMessage `json:"max_phones"`
		AllowedAddresses *string         `json:"allowed_addresses"`
		// Settings by "module.key"; null leaves one to the extension.
		Settings map[string]json.RawMessage `json:"settings"`
	}
	bad := errors.New("That profile can't be read")
	if json.Unmarshal(c.Body(), &in) != nil {
		return bad
	}
	set(&p.Name, in.Name)
	set(&p.Color, in.Color)
	if len(in.Permissions) > 0 && json.Unmarshal(in.Permissions, &p.Permissions) != nil {
		return bad
	}
	if len(in.CallHandling) > 0 && json.Unmarshal(in.CallHandling, &p.CallHandling) != nil {
		return bad
	}
	if p.Permissions.OldOutbound != nil || p.Permissions.OldInternational != nil {
		return errors.New("The outbound and international switches are gone: send class_of_service_id for the calls a profile allows")
	}
	readID := func(raw json.RawMessage) (id *uint, err error) {
		if err = json.Unmarshal(raw, &id); id != nil && *id == 0 {
			id = nil
		}
		return id, err
	}
	if len(in.ClassOfService) > 0 {
		id, err := readID(in.ClassOfService)
		if err != nil {
			return bad
		}
		if msg := h.checkClassOfService(p.TenantID, id); msg != "" {
			return errors.New(msg)
		}
		p.ClassOfServiceID = id
	}
	if in.Tags != nil {
		tags, err := models.NormalizeTags(*in.Tags)
		if err != nil {
			return errors.New(sentence(err))
		}
		p.Tags = tags
	}
	set(&p.OutboundCallerIDName, in.CallerIDName)
	set(&p.OutboundCallerIDNumber, in.CallerIDNumber)
	set(&p.EmergencyCallerIDNumber, in.Emergency)
	set(&p.AccountCode, in.AccountCode)
	if err := p.CleanIdentity(); err != nil {
		return errors.New(sentence(err))
	}
	set(&p.RingTone, in.RingTone)
	set(&p.CallGroup, in.CallGroup)
	set(&p.PickupGroup, in.PickupGroup)
	if err := p.CleanGroups(); err != nil {
		return errors.New(sentence(err))
	}
	if err := readLimits(in.MaxCalls, in.MaxPhones, &p.MaxCalls, &p.MaxPhones); err != nil {
		return errors.New(sentence(err))
	}
	if err := readAddresses(in.AllowedAddresses, &p.AllowedAddresses); err != nil {
		return errors.New(sentence(err))
	}
	if err := p.SetSettings(h.DB, in.Settings); err != nil {
		return errors.New(sentence(err))
	}
	if len(in.Location) > 0 {
		id, err := readID(in.Location)
		if err != nil {
			return bad
		}
		if !h.tenantRow(&models.Location{}, id, p.TenantID, false) {
			return errors.New("That location doesn't exist")
		}
		p.LocationID = id
	}
	if p.Name = strings.TrimSpace(p.Name); p.Name == "" {
		return errors.New("Give the profile a name")
	}
	if err := p.CallHandling.Clean(); err != nil {
		return errors.New(sentence(err))
	}
	return nil
}

func (h *Handler) CreateExtensionProfile(c *fiber.Ctx) error {
	profile := models.ExtensionProfile{TenantID: middleware.GetTenantID(c)}
	if err := h.readProfile(c, &profile); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&profile).Error; err != nil {
		h.logError("API", "CreateExtensionProfile: Failed to create extension profile", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create extension profile"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": profile, "message": "Extension profile created"})
}

// DuplicateExtensionProfile copies a profile with its call handling rules.
func (h *Handler) DuplicateExtensionProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var profile models.ExtensionProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&profile).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}
	dup := models.ExtensionProfile{TenantID: tenantID, Name: profile.Name + " (copy)", Color: profile.Color,
		Permissions: profile.Permissions, CallHandling: profile.CallHandling,
		ClassOfServiceID: profile.ClassOfServiceID, Tags: profile.Tags,
		OutboundCallerIDName: profile.OutboundCallerIDName, OutboundCallerIDNumber: profile.OutboundCallerIDNumber,
		EmergencyCallerIDNumber: profile.EmergencyCallerIDNumber, LocationID: profile.LocationID, AccountCode: profile.AccountCode,
		RingTone: profile.RingTone, CallGroup: profile.CallGroup, PickupGroup: profile.PickupGroup, Settings: profile.Settings,
		MaxCalls: profile.MaxCalls, MaxPhones: profile.MaxPhones, AllowedAddresses: profile.AllowedAddresses}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var rules []models.CallHandlingRule
		if err := tx.Where("profile_id = ? AND tenant_id = ?", profile.ID, tenantID).Order("priority, id").Find(&rules).Error; err != nil {
			return err
		}
		if err := tx.Create(&dup).Error; err != nil {
			return err
		}
		for _, r := range rules {
			n := models.CallHandlingRule{TenantID: tenantID, ProfileID: &dup.ID, Name: r.Name, Description: r.Description,
				Priority: r.Priority, Enabled: r.Enabled, Events: r.Events, Conditions: r.Conditions, ActionType: r.ActionType,
				ActionTarget: r.ActionTarget, ActionParams: r.ActionParams, Steps: r.Steps}
			if err := (&Handler{DB: tx}).createCallRule(&n, "profile_id", dup.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		h.logError("API", "DuplicateExtensionProfile: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't copy the profile"})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": dup, "message": "Extension profile copied"})
}

func (h *Handler) GetExtensionProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var profile models.ExtensionProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&profile).Error; err != nil {
		h.logWarn("API", "GetExtensionProfile: Extension profile not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}

	return c.JSON(fiber.Map{"data": profile})
}

func (h *Handler) UpdateExtensionProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var profile models.ExtensionProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&profile).Error; err != nil {
		h.logWarn("API", "UpdateExtensionProfile: Extension profile not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}
	voicemail := profile.Permissions.Voicemail
	if voicemail != nil {
		v := *voicemail // readProfile writes through the pointer
		voicemail = &v
	}

	if err := h.readProfile(c, &profile); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Save(&profile).Error; err != nil {
		h.logError("API", "UpdateExtensionProfile: Failed to update extension profile", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update extension profile"})
	}
	if !sameBool(voicemail, profile.Permissions.Voicemail) {
		var exts []models.Extension
		h.DB.Where("tenant_id = ? AND profile_id = ?", tenantID, profile.ID).Find(&exts)
		for i := range exts {
			h.syncExtensionMailbox(&exts[i])
		}
	}

	// Its extensions' call classes and recording are in cached directory
	// entries.
	h.flushTenantDirectory(profile.TenantID)
	h.signOutDisallowed(profile.TenantID)
	return c.JSON(fiber.Map{"data": profile, "message": "Extension profile updated"})
}

func (h *Handler) DeleteExtensionProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var profile models.ExtensionProfile
	if h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&profile).Error != nil {
		h.logWarn("API", "DeleteExtensionProfile: Extension profile not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}
	// Its extensions keep what it allowed them as their own settings, so
	// deleting it lifts no restriction.
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := models.KeepProfileSettings(tx, &profile); err != nil {
			return err
		}
		return tx.Delete(&profile).Error
	})
	if err != nil {
		h.logError("API", "DeleteExtensionProfile: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete extension profile"})
	}

	h.flushTenantDirectory(tenantID)
	return c.JSON(fiber.Map{"message": "Extension profile deleted"})
}

// =====================
// Speed Dials
// =====================

// speedDialView is a list as the API returns it. CodeOff: the feature code
// with its prefix is turned off, so the list doesn't answer.
type speedDialView struct {
	models.SpeedDialGroup
	CodeOff bool `json:"code_off"`
}

func (h *Handler) ListSpeedDialGroups(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var groups []models.SpeedDialGroup
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("name ASC").Find(&groups).Error; err != nil {
		h.logError("API", "ListSpeedDialGroups: Failed to fetch speed dial groups", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch speed dial groups"})
	}
	off := models.SpeedDialCodesOff(h.DB, tenantID)
	views := make([]speedDialView, len(groups))
	for i, g := range groups {
		views[i] = speedDialView{SpeedDialGroup: g, CodeOff: off[g.Prefix]}
	}

	return c.JSON(fiber.Map{"data": views})
}

// speedDialInput is a list as the API takes it. Fields left out keep their
// value on an update.
type speedDialInput struct {
	Name        *string                  `json:"name"`
	Description *string                  `json:"description"`
	Prefix      *string                  `json:"prefix"`
	Enabled     *bool                    `json:"enabled"`
	Entries     *models.SpeedDialEntries `json:"entries"`
}

func (in speedDialInput) apply(g *models.SpeedDialGroup) {
	g.Name = derefOr(in.Name, g.Name)
	g.Description = derefOr(in.Description, g.Description)
	g.Prefix = derefOr(in.Prefix, g.Prefix)
	g.Enabled = derefOr(in.Enabled, g.Enabled)
	g.Entries = derefOr(in.Entries, g.Entries)
}

func (h *Handler) CreateSpeedDialGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in speedDialInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	group := models.SpeedDialGroup{TenantID: tenantID, Enabled: true}
	in.apply(&group)
	if err := group.Clean(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.SpeedDialCandidate(0, group.Prefix, group.Entries)); blocked {
		return resp
	}

	// A new row takes the column's default for false, so a list that
	// starts off is turned off after.
	enabled := group.Enabled
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&group).Error; err != nil || enabled {
			return err
		}
		group.Enabled = false
		return tx.Model(&group).Update("enabled", false).Error
	})
	if err != nil {
		h.logError("API", "CreateSpeedDialGroup: Failed to create speed dial group", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create speed dial group"})
	}
	h.flushXMLCache()

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": group, "message": "Speed dial group created"})
}

func (h *Handler) GetSpeedDialGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var group models.SpeedDialGroup
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
		h.logWarn("API", "GetSpeedDialGroup: Speed dial group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Speed dial group not found"})
	}

	return c.JSON(fiber.Map{"data": group})
}

func (h *Handler) UpdateSpeedDialGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var group models.SpeedDialGroup
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
		h.logWarn("API", "UpdateSpeedDialGroup: Speed dial group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Speed dial group not found"})
	}

	var in speedDialInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	input := group
	in.apply(&input)
	if err := input.Clean(); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}

	if resp, blocked := h.rejectChangedCandidate(c, tenantID,
		models.SpeedDialCandidate(group.ID, group.Prefix, group.Entries), models.SpeedDialCandidate(group.ID, input.Prefix, input.Entries),
		group.Enabled, input.Enabled); blocked {
		return resp
	}

	group = input
	if err := h.DB.Save(&group).Error; err != nil {
		h.logError("API", "UpdateSpeedDialGroup: Failed to update speed dial group", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update speed dial group"})
	}

	h.flushXMLCache()

	return c.JSON(fiber.Map{"data": group, "message": "Speed dial group updated"})
}

func (h *Handler) DeleteSpeedDialGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.SpeedDialGroup{})
	if result.Error != nil {
		h.logError("API", "DeleteSpeedDialGroup: Failed to delete speed dial group", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete speed dial group"})
	}

	if result.RowsAffected == 0 {
		h.logWarn("API", "DeleteSpeedDialGroup: Speed dial group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Speed dial group not found"})
	}

	h.flushXMLCache()

	return c.JSON(fiber.Map{"message": "Speed dial group deleted"})
}

// =====================
// Dial Code Collision Check
// =====================

// checkDialCodeConflict reports the first tenant number that code collides
// with, as {"type", "name"}, or nil. It uses models.FindNumberConflicts, so
// it also catches feature code patterns (e.g. *0N against ^\*0(\d)$).
func (h *Handler) checkDialCodeConflict(tenantID uint, code string, currentType string, currentID uint) map[string]string {
	conflicts, err := models.FindNumberConflicts(h.DB, tenantID, models.LiteralCandidate(currentType, currentID, code))
	if err != nil || len(conflicts) == 0 {
		return nil
	}
	return map[string]string{"type": conflicts[0].Kind, "name": conflicts[0].Name, "reason": conflicts[0].Reason}
}

// CheckDialCode is a public endpoint for UI to validate dial codes
func (h *Handler) CheckDialCode(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var input struct {
		Code      string `json:"code"`
		Type      string `json:"type"`
		ExcludeID uint   `json:"exclude_id"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	conflict := h.checkDialCodeConflict(tenantID, input.Code, input.Type, input.ExcludeID)
	return c.JSON(fiber.Map{
		"available": conflict == nil,
		"conflict":  conflict,
	})
}
