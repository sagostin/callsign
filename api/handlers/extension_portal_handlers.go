package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"cmp"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// =========================================
// Extension Portal Handlers
// =========================================
// These handlers are scoped to the logged-in extension (via ExtensionID in
// the JWT claims) rather than requiring a User model lookup. They are the
// primary data-access layer for the extension panel / web-client UI.

// resolveExtension loads the Extension from claims.ExtensionID, or falls
// back to looking it up via claims.UserID when the token was generated from
// a traditional user login.
func (h *Handler) resolveExtension(c *fiber.Ctx) (*models.Extension, bool) {
	claims := middleware.GetClaims(c)
	if claims == nil {
		c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
		return nil, false
	}

	var ext models.Extension
	tenantID := middleware.GetTenantID(c)

	// Prefer ExtensionID from JWT (extension login)
	if claims.ExtensionID != nil {
		if err := h.DB.Where("id = ? AND tenant_id = ?", *claims.ExtensionID, tenantID).First(&ext).Error; err == nil {
			return &ext, true
		}
	}

	// Fallback: look up by user_id (admin/user login with an assigned extension)
	if claims.UserID > 0 {
		if err := h.DB.Where("user_id = ? AND tenant_id = ?", claims.UserID, tenantID).First(&ext).Error; err == nil {
			return &ext, true
		}
	}

	c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No extension associated with this session"})
	return nil, false
}

// GetExtensionDevices returns devices/registrations for the logged-in extension.
func (h *Handler) GetExtensionDevices(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	tenantID := middleware.GetTenantID(c)

	// Desk phones with a line on this extension
	devices := h.deskPhonesOn(tenantID, []uint{ext.ID})

	// Also include client registrations for this extension
	var registrations []models.ClientRegistration
	h.DB.Where("extension_id = ? AND tenant_id = ?", ext.ID, tenantID).Find(&registrations)
	for _, reg := range registrations {
		devices = append(devices, map[string]interface{}{
			"registration_id": reg.ID,
			"device_type":     reg.EndpointType,
			"user_agent":      reg.UserAgent,
			"extension":       ext.Extension,
			"name":            ext.EffectiveCallerIDName,
		})
	}

	return c.JSON(fiber.Map{"data": devices})
}

// GetExtensionCallHistory returns CDR records for the logged-in extension.
func (h *Handler) GetExtensionCallHistory(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	limit := 100
	if l := c.Query("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}

	tenantID := middleware.GetTenantID(c)

	cdrs, err := models.ExtensionHistory(h.DB, tenantID, ext.Extension, limit)
	if err != nil {
		h.logError("USER_PORTAL", "GetExtensionCallHistory: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load your calls"})
	}

	notes, err := models.CallNotesOf(h.DB, tenantID, cdrs)
	if err != nil {
		h.logError("USER_PORTAL", "GetExtensionCallHistory: notes: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load your calls"})
	}
	nameOf, err := models.ContactNames(h.DB, tenantID, ext)
	if err != nil {
		h.logError("USER_PORTAL", "GetExtensionCallHistory: contacts: "+err.Error(), h.reqFields(c, nil))
		nameOf = func(string) string { return "" }
	}
	rows := make([]namedCall, len(cdrs))
	for i := range cdrs {
		rows[i] = namedCall{CallRecord: cdrs[i], ContactName: nameOf(cdrs[i].OutsideNumber())}
		if n, ok := notes[cdrs[i].UUID]; ok {
			rows[i].Note = &n
		}
	}
	return c.JSON(fiber.Map{"data": rows})
}

// namedCall is a call with who it was with, if they're a contact, and what
// was written about it.
type namedCall struct {
	models.CallRecord
	ContactName string           `json:"contact_name,omitempty"`
	Note        *models.CallNote `json:"note,omitempty"`
}

// GetExtensionVoicemail returns the voicemail box and messages for the extension.
func (h *Handler) GetExtensionVoicemail(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	tenantID := middleware.GetTenantID(c)

	var box models.VoicemailBox
	if err := h.DB.Where("extension = ? AND tenant_id = ?", ext.Extension, tenantID).
		Preload("Messages", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at DESC")
		}).
		First(&box).Error; err != nil {
		return c.JSON(fiber.Map{"data": nil, "messages": []interface{}{}})
	}

	return c.JSON(fiber.Map{
		"data":        box,
		"messages":    box.Messages,
		"new_count":   box.NewMessages,
		"saved_count": box.SavedMessages,
	})
}

// GetExtensionSettings returns the call settings for the logged-in extension.
func (h *Handler) GetExtensionSettings(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	perms := models.EffectivePermissionsOf(h.DB, ext)
	voicemail, _ := models.VoicemailOn(h.DB, ext)
	return c.JSON(fiber.Map{
		"extension": map[string]interface{}{
			"id":        ext.ID,
			"extension": ext.Extension,
			"name":      ext.EffectiveCallerIDName,
		},
		"profile": map[string]interface{}{
			"first_name":               ext.DirectoryFirstName,
			"last_name":                ext.DirectoryLastName,
			"email":                    ext.VoicemailMailTo,
			"outbound_caller_id_name":  ext.OutboundCallerIDName,
			"effective_caller_id_name": ext.EffectiveCallerIDName,
		},
		"call_settings": map[string]interface{}{
			"do_not_disturb":            ext.DoNotDisturb,
			"forward_all_enabled":       ext.ForwardAllEnabled,
			"forward_all_dest":          ext.ForwardAllDestination,
			"forward_busy_enabled":      models.EffectiveForward(h.DB, ext, models.RuleOnPhone) != "",
			"forward_busy_dest":         models.EffectiveForward(h.DB, ext, models.RuleOnPhone),
			"forward_no_answer_enabled": models.EffectiveForward(h.DB, ext, models.RuleNoAnswer) != "",
			"forward_no_answer_dest":    models.EffectiveForward(h.DB, ext, models.RuleNoAnswer),
			"voicemail_enabled":         voicemail,
			"voicemail_mail_to":         ext.VoicemailMailTo,
			"follow_me_enabled":         ext.FollowMeEnabled,
			"follow_me_destinations":    ext.FollowMeList(),
			"record_inbound":            perms.RecordInbound,
			"record_outbound":           perms.RecordOutbound,
			"ring_strategy":             ext.RingStrategy,
			"no_answer_action":          ext.NoAnswerAction,
			"no_answer_forward_to":      ext.NoAnswerForwardTo,
			"outbound_caller_id_name":   ext.OutboundCallerIDName,
		},
	})
}

// UpdateExtensionSettings updates the call settings for the logged-in extension.
func (h *Handler) UpdateExtensionSettings(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	var req struct {
		// Profile
		FirstName            *string `json:"first_name"`
		LastName             *string `json:"last_name"`
		Email                *string `json:"email"`
		OutboundCallerIDName *string `json:"outbound_caller_id_name"`
		// Call settings
		DoNotDisturb           *bool                   `json:"do_not_disturb"`
		FollowMeEnabled        *bool                   `json:"follow_me_enabled"`
		FollowMeDestinations   *models.FollowMeTargets `json:"follow_me_destinations"`
		ForwardAllEnabled      *bool                   `json:"forward_all_enabled"`
		ForwardAllDestination  *string                 `json:"forward_all_destination"`
		ForwardBusyEnabled     *bool                   `json:"forward_busy_enabled"`
		ForwardBusyDestination *string                 `json:"forward_busy_destination"`
		ForwardNoAnswerEnabled *bool                   `json:"forward_no_answer_enabled"`
		ForwardNoAnswerDest    *string                 `json:"forward_no_answer_dest"`
		VoicemailEnabled       *bool                   `json:"voicemail_enabled"`
		VoicemailMailTo        *string                 `json:"voicemail_mail_to"`
		VoicemailPin           *string                 `json:"voicemail_pin"`
		RecordInbound          *bool                   `json:"record_inbound"`
		RecordOutbound         *bool                   `json:"record_outbound"`
		RingStrategy           *string                 `json:"ring_strategy"`
		NoAnswerAction         *string                 `json:"no_answer_action"`
		NoAnswerForwardTo      *string                 `json:"no_answer_forward_to"`
	}

	if err := c.BodyParser(&req); err != nil {
		h.logWarn("EXT_PORTAL", "UpdateExtensionSettings: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	before := *ext

	// Profile fields
	if req.FirstName != nil {
		ext.DirectoryFirstName = *req.FirstName
	}
	if req.LastName != nil {
		ext.DirectoryLastName = *req.LastName
	}
	if req.Email != nil {
		ext.VoicemailMailTo = *req.Email
	}
	if req.OutboundCallerIDName != nil {
		ext.OutboundCallerIDName = *req.OutboundCallerIDName
	}
	// Call settings
	if req.DoNotDisturb != nil {
		ext.DoNotDisturb = *req.DoNotDisturb
		ext.DNDSetElsewhere(before.DoNotDisturb)
	}
	if req.FollowMeDestinations != nil {
		list, err := req.FollowMeDestinations.Clean()
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Follow me: " + err.Error()})
		}
		ext.SetFollowMe(list)
	}
	if req.FollowMeEnabled != nil {
		ext.FollowMeEnabled = *req.FollowMeEnabled
	}
	if (req.FollowMeEnabled != nil || req.FollowMeDestinations != nil) && ext.FollowMeEnabled && len(ext.FollowMeList()) == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Follow me needs at least one number"})
	}
	if req.ForwardAllEnabled != nil {
		ext.ForwardAllEnabled = *req.ForwardAllEnabled
	}
	if req.ForwardAllDestination != nil {
		ext.ForwardAllDestination = *req.ForwardAllDestination
	}
	setForward(h.DB, ext, models.RuleOnPhone, req.ForwardBusyEnabled, req.ForwardBusyDestination)
	setForward(h.DB, ext, models.RuleNoAnswer, req.ForwardNoAnswerEnabled, req.ForwardNoAnswerDest)
	if err := h.setVoicemail(ext, req.VoicemailEnabled); err != nil {
		return settingError(c, err)
	}
	if req.VoicemailMailTo != nil {
		ext.VoicemailMailTo = *req.VoicemailMailTo
	}
	if req.VoicemailPin != nil && *req.VoicemailPin != "" { // empty keeps the current one
		if strings.Trim(*req.VoicemailPin, "0123456789") != "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The PIN can only have digits"})
		}
		if err := models.CheckVoicemailPIN(h.DB, ext.TenantID, *req.VoicemailPin); err != nil {
			return settingError(c, err)
		}
		ext.VoicemailPassword = *req.VoicemailPin
	}
	if err := h.setRecordFlags(ext, req.RecordInbound, req.RecordOutbound); err != nil {
		return settingError(c, err)
	}
	if req.RingStrategy != nil {
		ext.RingStrategy = *req.RingStrategy
	}
	if req.NoAnswerAction != nil {
		ext.NoAnswerAction = *req.NoAnswerAction
	}
	if req.NoAnswerForwardTo != nil {
		ext.NoAnswerForwardTo = *req.NoAnswerForwardTo
	}

	if why := models.CallLocksOf(h.DB, ext).CheckChange(&before, ext, true); why != "" {
		return callLocked(c, why)
	}

	if err := h.DB.Save(ext).Error; err != nil {
		h.logError("EXT_PORTAL", "UpdateExtensionSettings: Failed to update settings", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update settings"})
	}
	h.syncExtensionMailbox(ext)
	h.extensionLamps(&before, ext)

	return c.JSON(fiber.Map{"message": "Settings updated"})
}

// ChangeExtensionPassword changes the web password for the logged-in extension.
func (h *Handler) ChangeExtensionPassword(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}

	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("EXT_PORTAL", "ChangeExtensionPassword: Invalid request", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}

	if req.NewPassword == "" {
		h.logWarn("EXT_PORTAL", "ChangeExtensionPassword: New password is required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "New password is required"})
	}

	// If web password is set, verify current password
	if ext.WebPassword != "" {
		if bcrypt.CompareHashAndPassword([]byte(ext.WebPassword), []byte(req.CurrentPassword)) != nil {
			h.logWarn("EXT_PORTAL", "ChangeExtensionPassword: Current password is incorrect", h.reqFields(c, nil))
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Current password is incorrect"})
		}
	}

	if msg := models.PasswordProblem(req.NewPassword); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	if err := ext.SetWebPassword(req.NewPassword); err != nil {
		h.logError("EXT_PORTAL", "ChangeExtensionPassword: Failed to hash password", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to hash password"})
	}

	if err := h.DB.Save(ext).Error; err != nil {
		h.logError("EXT_PORTAL", "ChangeExtensionPassword: Failed to update password", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update password"})
	}
	// Other portal sign-ins of this extension end; this one stays. A user
	// account using the portal keeps its sessions: its own password is
	// unchanged.
	if middleware.GetExtensionID(c) == ext.ID {
		models.RevokeExtensionSessions(h.DB, ext.ID, middleware.GetSessionID(c), models.RevokedPassword)
	}

	return c.JSON(fiber.Map{"message": "Password updated successfully"})
}

// portalContact is a contact as the user portal shows it: the extension's
// own (editable) or one of the tenant's shared contacts (read-only).
type portalContact struct {
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
	Company string `json:"company"`
	Notes   string `json:"notes,omitempty"`
	Shared  bool   `json:"shared"`
}

// portalContactLimit is how many contacts the portal gets at once. Beyond it
// the user searches.
const portalContactLimit = 200

// GetExtensionContacts lists the extension's own contacts, then the
// tenant's shared ones. ?search= looks through them all.
func (h *Handler) GetExtensionContacts(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	out := []portalContact{}
	search := c.Query("search")

	var mine []models.PersonalContact
	var shared []models.Contact
	var total int64
	err := searchContacts(h.DB.Where("tenant_id = ? AND extension_id = ?", ext.TenantID, ext.ID), search,
		[]string{"name", "company", "email"}, []string{"phone"}).Order("name").Find(&mine).Error
	q := contactsMatching(h.DB, ext.TenantID, search).Session(&gorm.Session{})
	if err == nil {
		err = q.Count(&total).Error
	}
	if err == nil {
		err = q.Order(contactOrder).Limit(portalContactLimit).Find(&shared).Error
	}
	if err != nil {
		h.logError("EXT_PORTAL", "GetExtensionContacts: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load contacts"})
	}
	for _, p := range mine {
		out = append(out, portalContact{ID: p.ID, Name: p.Name, Phone: p.Phone, Email: p.Email, Company: p.Company, Notes: p.Notes})
	}
	for i := range shared {
		s := &shared[i]
		phone := cmp.Or(s.Phone, s.MobilePhone, s.PhoneAlt)
		out = append(out, portalContact{ID: s.ID, Name: cmp.Or(s.Label(), phone, s.Email), Phone: phone, Email: s.Email, Company: s.Company, Shared: true})
	}
	return c.JSON(fiber.Map{"data": out, "more": total - int64(len(shared))})
}

// LookupExtensionContact: GET /extension/portal/contacts/lookup?phone= says
// who has a number: one of the extension's own contacts, or a shared one.
func (h *Handler) LookupExtensionContact(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	name, err := models.ContactName(h.DB, ext.TenantID, ext, c.Query("phone"))
	if err != nil {
		h.logError("EXT_PORTAL", "LookupExtensionContact: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't look up the number"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"name": name}})
}

// contactInput is what a person types for a contact.
type contactInput struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
	Company string `json:"company"`
	Notes   string `json:"notes"`
}

var contactPhoneChars = regexp.MustCompile(`^\+?[0-9*#()\-. ]{1,40}$`)

// check tidies the input and says what's wrong with it, if anything.
func (in *contactInput) check() string {
	in.Name, in.Phone = strings.TrimSpace(in.Name), strings.TrimSpace(in.Phone)
	in.Email, in.Company = strings.TrimSpace(in.Email), strings.TrimSpace(in.Company)
	in.Notes = strings.TrimSpace(in.Notes)
	switch {
	case in.Name == "":
		return "Give the contact a name"
	case len(in.Name) > 128 || len(in.Company) > 128 || len(in.Email) > 255 || len(in.Notes) > 2000:
		return "That's too long"
	case in.Phone == "" && in.Email == "":
		return "Add a phone number or an email address"
	case in.Phone != "" && !contactPhoneChars.MatchString(in.Phone):
		return "The phone number can only have digits, +, *, #, spaces, dashes and brackets"
	case in.Email != "" && !strings.Contains(in.Email, "@"):
		return "That email address doesn't look right"
	}
	return ""
}

// CreateExtensionContact adds a contact of the extension's own.
func (h *Handler) CreateExtensionContact(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	var in contactInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if msg := in.check(); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	var n int64
	h.DB.Model(&models.PersonalContact{}).Where("extension_id = ?", ext.ID).Count(&n)
	if n >= 2000 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "You have the most contacts allowed (2,000)"})
	}
	p := models.PersonalContact{TenantID: ext.TenantID, ExtensionID: ext.ID, Name: in.Name, Phone: in.Phone, Email: in.Email, Company: in.Company, Notes: in.Notes}
	if err := h.DB.Create(&p).Error; err != nil {
		h.logError("EXT_PORTAL", "CreateExtensionContact: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the contact"})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": portalContact{ID: p.ID, Name: p.Name, Phone: p.Phone, Email: p.Email, Company: p.Company, Notes: p.Notes}})
}

// ownContact finds one of the extension's own contacts.
func (h *Handler) ownContact(c *fiber.Ctx) (*models.PersonalContact, bool) {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil, false
	}
	var p models.PersonalContact
	if err := h.DB.Where("id = ? AND tenant_id = ? AND extension_id = ?", c.Params("id"), ext.TenantID, ext.ID).First(&p).Error; err != nil {
		c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
		return nil, false
	}
	return &p, true
}

// UpdateExtensionContact changes one of the extension's own contacts.
func (h *Handler) UpdateExtensionContact(c *fiber.Ctx) error {
	p, ok := h.ownContact(c)
	if !ok {
		return nil
	}
	var in contactInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if msg := in.check(); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	p.Name, p.Phone, p.Email, p.Company, p.Notes = in.Name, in.Phone, in.Email, in.Company, in.Notes
	if err := h.DB.Save(p).Error; err != nil {
		h.logError("EXT_PORTAL", "UpdateExtensionContact: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the contact"})
	}
	return c.JSON(fiber.Map{"data": portalContact{ID: p.ID, Name: p.Name, Phone: p.Phone, Email: p.Email, Company: p.Company, Notes: p.Notes}})
}

// DeleteExtensionContact removes one of the extension's own contacts.
func (h *Handler) DeleteExtensionContact(c *fiber.Ctx) error {
	p, ok := h.ownContact(c)
	if !ok {
		return nil
	}
	if err := h.DB.Delete(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the contact"})
	}
	return c.JSON(fiber.Map{"message": "Contact deleted"})
}

// directoryEntry is one line of the company directory as the user portal
// shows it: a name and the number to dial, nothing else.
type directoryEntry struct {
	Name      string `json:"name"`
	Extension string `json:"extension"`
	Type      string `json:"type,omitempty"`
}

// GetExtensionDirectory lists who and what can be dialled in the company:
// the extensions shown in the directory (not this one), then queues and
// ring groups. It gives portal users the names and numbers they need
// without the admin lists' settings.
func (h *Handler) GetExtensionDirectory(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	people := []directoryEntry{}
	var exts []models.Extension
	h.DB.Select("extension, effective_caller_id_name, directory_first_name, directory_last_name").
		Where("tenant_id = ? AND enabled = ? AND directory_visible = ? AND id <> ?", ext.TenantID, true, true, ext.ID).
		Order("extension").Limit(5000).Find(&exts)
	for _, e := range exts {
		name := strings.TrimSpace(e.DirectoryFirstName + " " + e.DirectoryLastName)
		if name == "" {
			name = strings.TrimSpace(e.EffectiveCallerIDName)
		}
		if name == "" {
			name = "Ext " + e.Extension
		}
		people = append(people, directoryEntry{Name: name, Extension: e.Extension})
	}

	resources := []directoryEntry{}
	if models.ModuleEnabled(h.DB, ext.TenantID, models.ModuleCallCenter) {
		var queues []models.Queue
		h.DB.Select("name, extension").Where("tenant_id = ? AND extension <> ''", ext.TenantID).Order("name").Find(&queues)
		for _, q := range queues {
			resources = append(resources, directoryEntry{Name: q.Name, Extension: q.Extension, Type: "Queue"})
		}
	}
	var groups []models.RingGroup
	h.DB.Select("name, extension").Where("tenant_id = ? AND enabled = ? AND extension <> ''", ext.TenantID, true).Order("name").Find(&groups)
	for _, g := range groups {
		resources = append(resources, directoryEntry{Name: g.Name, Extension: g.Extension, Type: "Ring Group"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"extensions": people, "resources": resources}})
}
