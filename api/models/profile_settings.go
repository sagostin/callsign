package models

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// profileSettings are the inherited settings (settings.go) an extension
// profile can set, "module.key". They sit between the tenant's value and the
// extension's or mailbox's own.
var profileSettings = []string{
	string(SettingsCallHandling) + "." + SetCHHoldMusic,
	string(SettingsCallHandling) + "." + SetCHLanguage,
	string(ModuleTranscription) + "." + SetTRRecordingAuto,
	string(ModuleTranscription) + "." + SetTRLiveAuto,
	string(ModuleVoicemail) + "." + SetVMEmailNotify,
	string(ModuleVoicemail) + "." + SetVMEmailAttach,
	string(ModuleVoicemail) + "." + SetVMDeleteAfterMail,
	string(ModuleTranscription) + "." + SetTRVoicemailMode,
}

// SourceExtensionProfile is EffectiveSetting.Source for a value from the
// extension's profile. ("profile" is the tenant's plan.)
const SourceExtensionProfile = "extension_profile"

// IsProfileSetting reports whether an extension profile can set a setting.
func IsProfileSetting(id string) bool { return slices.Contains(profileSettings, id) }

// SetSettings applies a request's settings to the profile: values by
// "module.key", null to leave one to the extension and the tenant.
func (p *ExtensionProfile) SetSettings(db *gorm.DB, in map[string]json.RawMessage) error {
	out := map[string]interface{}{}
	for k, v := range p.Settings {
		out[k] = v
	}
	for id, raw := range in {
		if !IsProfileSetting(id) {
			return errors.New("an extension profile can't set " + id)
		}
		module, key, _ := strings.Cut(id, ".")
		_, v, err := CheckSettingWrite(db, ModuleKey(module), key, SettingScopeExtension, p.TenantID, nil, SettingSet{Value: raw})
		if err != nil {
			return err
		}
		if v == nil {
			delete(out, id)
		} else {
			out[id] = v
		}
	}
	p.Settings = out
	return nil
}

// WithExtensionProfile returns a copy of the layers with a profile's values
// under the extension's own; p may be nil.
func (l *SettingLayers) WithExtensionProfile(p *ExtensionProfile) *SettingLayers {
	if p == nil {
		return l
	}
	c := *l
	c.extProfile, c.extProfileName = map[string]interface{}{}, p.Name
	for id, v := range p.Settings {
		if v != nil && IsProfileSetting(id) {
			c.extProfile[id] = v
		}
	}
	return &c
}

// profileOf loads what an extension's profile sets, or nil.
func profileOf(db *gorm.DB, tenantID uint, id *uint) *ExtensionProfile {
	if id == nil {
		return nil
	}
	var p ExtensionProfile
	if db.Select("id", "name", "settings", "permissions").Where("id = ? AND tenant_id = ?", *id, tenantID).
		Limit(1).Find(&p).RowsAffected == 0 {
		return nil
	}
	return &p
}

// extensionLayers are the settings as they apply to an extension: its own,
// its profile's, its site's, then the tenant's. ext may be nil (the tenant's).
func extensionLayers(db *gorm.DB, tenantID uint, ext *Extension) *SettingLayers {
	l := tenantLayers(db, tenantID)
	if ext == nil {
		return l
	}
	return l.WithSite(SiteOf(db, ext)).WithExtensionProfile(profileOf(db, tenantID, ext.ProfileID)).WithExtension(ExtensionOverrides(ext))
}

// MailboxProfiles are the profiles of a tenant's mailboxes, by mailbox
// number; those of extensions without one are missing.
func MailboxProfiles(db *gorm.DB, tenantID uint, numbers ...string) map[string]*ExtensionProfile {
	q := db.Select("extension", "profile_id").Where("tenant_id = ? AND profile_id IS NOT NULL", tenantID)
	if len(numbers) > 0 {
		q = q.Where("extension IN ?", numbers)
	}
	var exts []Extension
	q.Find(&exts)
	byID, out := map[uint]*ExtensionProfile{}, map[string]*ExtensionProfile{}
	for _, e := range exts {
		p, ok := byID[*e.ProfileID]
		if !ok {
			p = profileOf(db, tenantID, e.ProfileID)
			byID[*e.ProfileID] = p
		}
		if p != nil {
			out[e.Extension] = p
		}
	}
	return out
}

// VoicemailTranscribeMode is when a mailbox's messages are transcribed: its
// own choice, else its profile's, else the tenant's.
func VoicemailTranscribeMode(db *gorm.DB, tenantID, boxID uint) string {
	l := tenantLayers(db, tenantID)
	var b VoicemailBox
	if boxID != 0 && db.Where("id = ? AND tenant_id = ?", boxID, tenantID).Limit(1).Find(&b).RowsAffected > 0 {
		l = l.WithExtensionProfile(MailboxProfiles(db, tenantID, b.Extension)[b.Extension]).WithExtension(BoxOverrides(&b))
	}
	return settingString(l, ModuleTranscription, SetTRVoicemailMode)
}

// VoicemailOn reports whether an extension has voicemail: as its profile
// decides, or else its own switch. fixed is the name of a profile that
// decides.
func VoicemailOn(db *gorm.DB, ext *Extension) (on bool, fixed string) {
	if p := profileOf(db, ext.TenantID, ext.ProfileID); p != nil && p.Permissions.Voicemail != nil {
		return *p.Permissions.Voicemail, p.Name
	}
	return ext.VoicemailEnabled, ""
}

// CleanGroups checks the profile's ring tone and pickup groups.
func (p *ExtensionProfile) CleanGroups() (err error) {
	if p.RingTone = strings.TrimSpace(p.RingTone); CheckRingTone(p.RingTone) != nil {
		return CheckRingTone(p.RingTone)
	}
	if p.CallGroup, err = NormalizeGroups(p.CallGroup); err != nil {
		return err
	}
	p.PickupGroup, err = NormalizeGroups(p.PickupGroup)
	return err
}

// keepSettings stores the profile's values as an extension's and its
// mailbox's own, where they have none.
func (p *ExtensionProfile) keepSettings(db *gorm.DB, e *Extension, own map[string]interface{}) error {
	text := func(id string) string { s, _ := p.Settings[id].(string); return s }
	sw := func(cols map[string]interface{}, col, id string, have *bool) {
		if v, ok := p.Settings[id].(bool); ok && have == nil {
			cols[col] = v
		}
	}
	if v := text("call_handling." + SetCHHoldMusic); v != "" && e.HoldMusic == "" {
		own["hold_music"] = v
	}
	if v := text("call_handling." + SetCHLanguage); v != "" && e.Language == "" {
		own["language"] = v
	}
	sw(own, "transcribe_recordings", "transcription."+SetTRRecordingAuto, e.TranscribeRecordings)
	sw(own, "transcribe_live", "transcription."+SetTRLiveAuto, e.TranscribeLive)

	var b VoicemailBox
	if db.Where("tenant_id = ? AND extension = ?", e.TenantID, e.Extension).Limit(1).Find(&b).RowsAffected == 0 {
		return nil
	}
	box := map[string]interface{}{}
	sw(box, "email_notify", "voicemail."+SetVMEmailNotify, b.EmailNotify)
	sw(box, "attach_file", "voicemail."+SetVMEmailAttach, b.AttachFile)
	sw(box, "delete_after_email", "voicemail."+SetVMDeleteAfterMail, b.DeleteAfterEmail)
	if v := text("transcription." + SetTRVoicemailMode); v != "" && b.TranscribeMode == nil {
		box["transcribe_mode"] = v
	}
	if len(box) == 0 {
		return nil
	}
	return db.Model(&VoicemailBox{}).Where("id = ?", b.ID).Updates(box).Error
}
