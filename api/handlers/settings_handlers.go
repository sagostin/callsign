package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"net/http"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Settings inheritance API (models/settings.go). Each scope reads the
// settings it can set, with the value it gets, where that comes from and
// whether a higher scope locked it.

func settingError(c *fiber.Ctx, err error) error {
	var inv *models.SettingInvalidError
	switch {
	case errors.As(err, &inv):
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": inv.Msg, "code": "setting_invalid"})
	case errors.Is(err, models.ErrUnknownSetting):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, models.ErrSettingLocked):
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": err.Error(), "code": "setting_locked"})
	case errors.Is(err, models.ErrSettingScope), errors.Is(err, models.ErrSettingLockScope):
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
}

func (h *Handler) settingsResponse(c *fiber.Ctx, tenantID uint, profileID *uint, view models.SettingScope) error {
	layers, err := models.LoadSettingLayers(h.DB, tenantID, profileID)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	all := layers.All(view)
	h.addFileOptions(all, tenantID)
	return c.JSON(fiber.Map{"data": all})
}

// addFileOptions fills in what hold music, languages and voices can be
// picked: that depends on the files and speech providers there are. A value
// that's gone is still named.
func (h *Handler) addFileOptions(all []models.EffectiveSetting, tenantID uint) {
	for i := range all {
		s := &all[i]
		gone := ""
		switch s.Type {
		case models.SettingMusic:
			s.Options, gone = models.HoldMusicOptions(tenantID), "Deleted music (automatic plays instead)"
		case models.SettingLanguage:
			s.Options, gone = models.LanguageOptions(tenantID), "Removed language (no longer installed)"
		case models.SettingVoice:
			s.Options, gone = h.voiceOptions(tenantID), "A voice that isn't available any more (the built-in one speaks instead)"
		default:
			continue
		}
		have := map[string]bool{}
		for _, o := range s.Options {
			have[o.Value] = true
		}
		for _, v := range []interface{}{s.Own, s.Value, s.Inherited} {
			if name, ok := v.(string); ok && !have[name] {
				have[name] = true
				s.Options = append(s.Options, models.SettingOption{Value: name, Label: gone})
			}
		}
	}
}

// writeSetting applies the request; ok is false when it answered with an
// error, which the caller returns as is.
func (h *Handler) writeSetting(c *fiber.Ctx, scope models.SettingScope, id uint) (ok bool, resp error) {
	var req models.SettingSet
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return false, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	var text string
	json.Unmarshal(req.Value, &text)
	if err := h.settingVoiceOK(c, scope, id, text); err != nil {
		return false, settingError(c, err)
	}
	if scope == models.SettingScopeTenant && c.Params("key") == models.SetTRLiveMode && text != "" && text != models.TranscribeOff &&
		models.TranscriptionSettingsFor(h.DB, id).LiveMaxStreams <= 0 {
		return false, settingError(c, &models.SettingInvalidError{Msg: `Live transcription isn't in this tenant's plan yet. ` +
			`A system administrator has to raise "Live transcription: calls at once", in the plan or the system settings, from 0 first`})
	}
	if err := models.SetSettingValue(h.DB, scope, id, models.ModuleKey(c.Params("module")), c.Params("key"), req); err != nil {
		return false, settingError(c, err)
	}
	// Ring time and other values are written into directory and dialplan
	// XML, which FreeSWITCH caches.
	h.reloadXML()
	inDirectory := map[string]bool{models.SetRCAutomatic: true, models.SetCHHoldMusic: true, models.SetCHLanguage: true}
	if h.ESLManager != nil && h.ESLManager.IsConnected() && inDirectory[c.Params("key")] {
		// Which calls are recorded, hold music and language are in FreeSWITCH's own cached directory.
		if _, err := h.ESLManager.API("xml_flush_cache"); err != nil {
			h.logWarn("API", "writeSetting: xml_flush_cache failed: "+err.Error(), h.reqFields(c, nil))
		}
	}
	if c.Params("key") == models.SetCHSpokenVoice && scope == models.SettingScopeTenant {
		h.prepareTenant(id)
	}
	if c.Params("key") == models.SetCHHoldMusic {
		tenant := uint(0)
		if scope == models.SettingScopeTenant {
			tenant = id
		}
		go h.reloadQueueMusic(tenant)
	}
	return true, nil
}

// GetSystemSettingValues lists the system-wide values (system admin).
func (h *Handler) GetSystemSettingValues(c *fiber.Ctx) error {
	return h.settingsResponse(c, 0, nil, models.SettingScopeSystem)
}

// SetSystemSettingValue sets, locks or clears ({"value": null}) a system value.
func (h *Handler) SetSystemSettingValue(c *fiber.Ctx) error {
	if ok, resp := h.writeSetting(c, models.SettingScopeSystem, 0); !ok {
		return resp
	}
	return h.settingsResponse(c, 0, nil, models.SettingScopeSystem)
}

func (h *Handler) profileParam(c *fiber.Ctx) (*uint, error) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return nil, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	var p models.TenantProfile
	if err := h.DB.Select("id").First(&p, id).Error; err != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}
	return &p.ID, nil
}

// GetProfileSettings lists a plan's values over the system's.
func (h *Handler) GetProfileSettings(c *fiber.Ctx) error {
	id, err := h.profileParam(c)
	if id == nil {
		return err
	}
	return h.settingsResponse(c, 0, id, models.SettingScopeProfile)
}

// SetProfileSetting sets, locks or clears a plan's value.
func (h *Handler) SetProfileSetting(c *fiber.Ctx) error {
	id, err := h.profileParam(c)
	if id == nil {
		return err
	}
	if ok, resp := h.writeSetting(c, models.SettingScopeProfile, *id); !ok {
		return resp
	}
	return h.settingsResponse(c, 0, id, models.SettingScopeProfile)
}

// GetTenantSettingValues lists the current tenant's values over its plan's
// and the system's.
func (h *Handler) GetTenantSettingValues(c *fiber.Ctx) error {
	return h.settingsResponse(c, middleware.GetTenantID(c), nil, models.SettingScopeTenant)
}

// SetTenantSettingValue sets or clears the tenant's value. A value locked by
// the plan or system can't be changed (403 setting_locked).
func (h *Handler) SetTenantSettingValue(c *fiber.Ctx) error {
	// How people sign in is for admins with full access.
	if models.ModuleKey(c.Params("module")) == models.SettingsSignIn && !middleware.FullAdmin(c) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Only admins with full access can change how people sign in", "code": "no_access"})
	}
	tenantID := middleware.GetTenantID(c)
	if ok, resp := h.writeSetting(c, models.SettingScopeTenant, tenantID); !ok {
		return resp
	}
	return h.settingsResponse(c, tenantID, nil, models.SettingScopeTenant)
}

// GetExtensionInheritedSettings resolves the settings an extension (and its mailbox)
// can set, from ?extension=<number>. Own values are those stored on the
// extension and mailbox; null fields there inherit.
func (h *Handler) GetExtensionInheritedSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	number := c.Query("extension")
	layers, err := models.LoadSettingLayers(h.DB, tenantID, nil)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	own := map[string]interface{}{}
	var ext models.Extension
	found := false
	if number != "" {
		if h.DB.Where("tenant_id = ? AND extension = ?", tenantID, number).First(&ext).Error == nil {
			found = true
			layers = layers.WithSite(models.SiteOf(h.DB, &ext))
			for k, v := range models.ExtensionOverrides(&ext) {
				own[k] = v
			}
		}
		var box models.VoicemailBox
		if h.DB.Where("tenant_id = ? AND extension = ?", tenantID, number).First(&box).Error == nil {
			for k, v := range models.BoxOverrides(&box) {
				own[k] = v
			}
		}
	}
	// Nothing to choose while the tenant can't transcribe or record. A fax
	// box's own values aren't an extension's.
	hide := map[models.ModuleKey]bool{models.ModuleFax: true}
	for _, m := range []models.ModuleKey{models.ModuleTranscription, models.ModuleRecording} {
		hide[m] = !models.ModuleEnabled(h.DB, tenantID, m)
	}
	all := []models.EffectiveSetting{}
	if p := models.MailboxProfiles(h.DB, tenantID, number)[number]; found && p != nil {
		layers = layers.WithExtensionProfile(p)
	}
	for _, s := range layers.WithExtension(own).All(models.SettingScopeExtension) {
		if !hide[s.Module] {
			all = append(all, s)
		}
	}
	if found {
		applyProfileRingTime(h.DB, &ext, all)
		applyProfileRecording(h.DB, &ext, all)
		applyForwardLocks(h.DB, &ext, all)
	}
	h.addFileOptions(all, tenantID)
	return c.JSON(fiber.Map{"data": all})
}

// GetExtensionProfileSettings lists the inherited settings an extension
// profile can set: its own values, and what its extensions get without them.
func (h *Handler) GetExtensionProfileSettings(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var p models.ExtensionProfile
	if h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&p).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}
	layers, err := models.LoadSettingLayers(h.DB, tenantID, nil)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	transcribes := models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription)
	all := []models.EffectiveSetting{}
	for _, s := range layers.WithExtension(p.Settings).All(models.SettingScopeExtension) {
		if models.IsProfileSetting(s.ID()) && (transcribes || s.Module != models.ModuleTranscription) {
			all = append(all, s)
		}
	}
	h.addFileOptions(all, tenantID)
	return c.JSON(fiber.Map{"data": all})
}

// applyProfileRingTime shows the ring time an extension inherits from its
// extension profile, which sits between the tenant and the extension.
func applyProfileRingTime(db *gorm.DB, ext *models.Extension, all []models.EffectiveSetting) {
	if ext.ProfileID == nil {
		return
	}
	var p models.ExtensionProfile
	if db.Select("id", "name", "call_handling").First(&p, *ext.ProfileID).Error != nil {
		return
	}
	rt, locked := p.CallHandling.RingTimeout, p.CallHandling.LockRingTime
	if rt != nil && (*rt < 5 || *rt > 300) {
		rt = nil
	}
	for i := range all {
		s := &all[i]
		if s.Module != models.SettingsCallHandling || s.Key != models.SetCHRingTimeout || s.LockedBy != "" {
			continue
		}
		if rt != nil {
			s.Inherited, s.InheritedSource = *rt, "extension_profile"
		}
		if locked {
			s.Own, s.Value, s.Source, s.LockedBy, s.SourceName = nil, s.Inherited, s.InheritedSource, "extension_profile", p.Name
		} else if s.Own == nil && rt != nil {
			s.Value, s.Source, s.SourceName = *rt, "extension_profile", p.Name
		}
	}
}

// applyForwardLocks shows the forwards an extension's profile keeps it from
// setting as the tenant's.
func applyForwardLocks(db *gorm.DB, ext *models.Extension, all []models.EffectiveSetting) {
	l := models.CallLocksOf(db, ext)
	at := map[string]models.RuleEvent{models.SetCHForwardBusy: models.RuleOnPhone,
		models.SetCHForwardNoAnswer: models.RuleNoAnswer, models.SetCHForwardOffline: models.RuleOffline}
	for i := range all {
		s := &all[i]
		if ev, ok := at[s.Key]; ok && s.Module == models.SettingsCallHandling && l.Events[ev] {
			s.Own, s.Value, s.Source, s.LockedBy, s.SourceName = nil, s.Inherited, s.InheritedSource, "extension_profile", l.Profile
		}
	}
}

// applyProfileRecording shows automatic recording as decided by the
// extension's profile, when the profile turns it on or off.
func applyProfileRecording(db *gorm.DB, ext *models.Extension, all []models.EffectiveSetting) {
	if ext.ProfileID == nil {
		return
	}
	var p models.ExtensionProfile
	if db.Select("id", "name", "permissions").First(&p, *ext.ProfileID).Error != nil || p.Permissions.Recording == nil {
		return
	}
	v := models.RecordingChoice(*p.Permissions.Recording, *p.Permissions.Recording)
	for i := range all {
		s := &all[i]
		if s.Module == models.ModuleRecording && s.Key == models.SetRCAutomatic && s.LockedBy == "" {
			s.Own, s.Value, s.Inherited = nil, v, v
			s.Source, s.InheritedSource, s.LockedBy, s.SourceName = "extension_profile", "extension_profile", "extension_profile", p.Name
		}
	}
}

// setRecordFlags applies record_inbound and record_outbound, the two halves
// of auto_record, from a request. An absent half keeps its present value.
func (h *Handler) setRecordFlags(ext *models.Extension, in, out *bool) error {
	if in == nil && out == nil {
		return nil
	}
	now := models.EffectivePermissionsOf(h.DB, ext)
	want := models.RecordingChoice(pick(in, now.RecordInbound), pick(out, now.RecordOutbound))
	if want == models.RecordingChoice(now.RecordInbound, now.RecordOutbound) {
		return nil // as it already is, wherever that comes from
	}
	if now.RecordingFixed {
		return fmt.Errorf("%w: an extension profile, the plan or the system decides whether these calls are recorded", models.ErrSettingLocked)
	}
	ext.SetRecording(&want)
	return nil
}

// setVoicemail applies voicemail on or off from a portal. A request that
// repeats what's in force changes nothing.
func (h *Handler) setVoicemail(ext *models.Extension, want *bool) error {
	now, fixed := models.VoicemailOn(h.DB, ext)
	if want == nil || *want == now {
		return nil
	}
	if fixed != "" {
		return fmt.Errorf("%w: the extension profile \"%s\" decides whether there is voicemail", models.ErrSettingLocked, fixed)
	}
	ext.VoicemailEnabled = *want
	return nil
}

// setForward applies the on/off and number of one of an extension's
// forwards, as the portals send them. A request that repeats what's in force
// leaves a forward that follows the tenant's default alone.
func setForward(db *gorm.DB, ext *models.Extension, ev models.RuleEvent, on *bool, dest *string) {
	now := models.EffectiveForward(db, ext, ev)
	want := now
	if dest != nil {
		want = strings.TrimSpace(*dest)
	}
	switch {
	case !pick(on, now != ""):
		want = ""
	case want == "":
		want = ext.SavedForward(ev) // turned back on without a number
	}
	if want != now {
		ext.SetForward(ev, &want)
	}
}

// extensionSettingField maps a JSON field of an extension or mailbox to the
// setting it holds.
type extensionSettingField struct {
	field  string
	module models.ModuleKey
	key    string
}

var (
	extensionSettingFields = []extensionSettingField{
		{"call_timeout", models.SettingsCallHandling, models.SetCHRingTimeout},
		{"hold_music", models.SettingsCallHandling, models.SetCHHoldMusic},
		{"language", models.SettingsCallHandling, models.SetCHLanguage},
		{"forward_busy", models.SettingsCallHandling, models.SetCHForwardBusy},
		{"forward_no_answer", models.SettingsCallHandling, models.SetCHForwardNoAnswer},
		{"forward_not_registered", models.SettingsCallHandling, models.SetCHForwardOffline},
		{"transcribe_recordings", models.ModuleTranscription, models.SetTRRecordingAuto},
		{"transcribe_live", models.ModuleTranscription, models.SetTRLiveAuto},
		{"auto_record", models.ModuleRecording, models.SetRCAutomatic},
	}
	faxBoxSettingFields  = []extensionSettingField{{"retention_days", models.ModuleFax, models.SetFXRetention}}
	mailboxSettingFields = []extensionSettingField{
		{"max_messages", models.ModuleVoicemail, models.SetVMMaxMessages},
		{"max_message_secs", models.ModuleVoicemail, models.SetVMMaxMessageSecs},
		{"skip_instructions", models.ModuleVoicemail, models.SetVMSkipInstruction},
		{"attach_file", models.ModuleVoicemail, models.SetVMEmailAttach},
		{"email_notify", models.ModuleVoicemail, models.SetVMEmailNotify},
		{"delete_after_email", models.ModuleVoicemail, models.SetVMDeleteAfterMail},
		{"transcribe_mode", models.ModuleTranscription, models.SetTRVoicemailMode},
		{"pin_from_own_endpoint", models.ModuleVoicemail, models.SetVMPinFromOwn},
	}
)

// extensionSettingsFromBody reads the extension-scope settings present in
// the request body. Each present field maps to its value, or to nil when
// sent as null (inherit). Values are checked against the setting and any
// lock above.
func (h *Handler) extensionSettingsFromBody(c *fiber.Ctx, tenantID uint, fields []extensionSettingField) (map[string]interface{}, error) {
	var body map[string]json.RawMessage
	if json.Unmarshal(c.Body(), &body) != nil {
		return nil, nil
	}
	out := map[string]interface{}{}
	for _, f := range fields {
		raw, ok := body[f.field]
		if !ok {
			continue
		}
		_, v, err := models.CheckSettingWrite(h.DB, f.module, f.key, models.SettingScopeExtension, tenantID, nil, models.SettingSet{Value: raw})
		if err != nil {
			return nil, err
		}
		out[f.field] = v
	}
	return out, nil
}

func intOrNil(v interface{}) *int {
	if i, ok := v.(int); ok {
		return &i
	}
	return nil
}

func stringOrNil(v interface{}) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func boolOrNil(v interface{}) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

// applyMailboxSettings sets a mailbox's own settings from the body.
func applyMailboxSettings(box *models.VoicemailBox, vals map[string]interface{}) {
	for field, v := range vals {
		switch field {
		case "max_messages":
			box.MaxMessages = intOrNil(v)
		case "max_message_secs":
			box.MaxMessageSecs = intOrNil(v)
		case "skip_instructions":
			box.SkipInstructions = boolOrNil(v)
		case "attach_file":
			box.AttachFile = boolOrNil(v)
		case "email_notify":
			box.EmailNotify = boolOrNil(v)
		case "delete_after_email":
			box.DeleteAfterEmail = boolOrNil(v)
		case "transcribe_mode":
			box.TranscribeMode = stringOrNil(v)
		case "pin_from_own_endpoint":
			box.PinFromOwnEndpoint = stringOrNil(v)
		}
	}
}

// restoreMailboxSettings puts back a mailbox's own settings saved with
// models.BoxOverrides.
func restoreMailboxSettings(box *models.VoicemailBox, own map[string]interface{}) {
	box.MaxMessages, box.MaxMessageSecs, box.SkipInstructions, box.AttachFile, box.PinFromOwnEndpoint = nil, nil, nil, nil, nil
	box.EmailNotify, box.DeleteAfterEmail, box.TranscribeMode = nil, nil, nil
	vals := map[string]interface{}{}
	for _, f := range mailboxSettingFields {
		if v, ok := own[string(f.module)+"."+f.key]; ok {
			vals[f.field] = v
		}
	}
	applyMailboxSettings(box, vals)
}
