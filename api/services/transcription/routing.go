package transcription

import (
	"errors"

	"callsign/models"

	"gorm.io/gorm"
)

// Which provider a tenant's work goes to (SPEECH_PROVIDERS_DESIGN.md
// section 3):
//
//  1. The tenant's own provider in use, when its plan allows its own
//     (allow_byok) and its calls may go outside (allow_third_party).
//  2. Otherwise the system default, or, when the tenant's calls must stay
//     on our servers and the default isn't one of ours, the first of ours
//     that is on.
//
// A tenant's own provider that fails finishes the job on the system's only
// when the tenant turned that on for it (FallbackToSystem).

var (
	// ErrNoOnPremProvider: outside providers are off and none of ours is set up.
	ErrNoOnPremProvider = errors.New("This tenant's calls stay on our own servers, and no speech provider running on them is set up")
	// ErrNoOnPremModel: the same, for language models.
	ErrNoOnPremModel = errors.New("This tenant's calls stay on our own servers, and no language model running on them is set up")
	// ErrBYOKOff: the plan doesn't let the tenant add its own providers.
	ErrBYOKOff = errors.New("This tenant's plan doesn't allow its own AI providers")
)

// thirdPartyOK is whether a tenant's calls may go to an outside provider.
func thirdPartyOK(db *gorm.DB, tenantID uint) bool {
	return models.TranscriptionSettingsFor(db, tenantID).AllowThirdParty
}

// ownOK is whether a tenant's own providers may take its calls.
func ownOK(db *gorm.DB, tenantID uint) bool {
	s := models.TranscriptionSettingsFor(db, tenantID)
	return s.AllowBYOK && s.AllowThirdParty
}

// SpeechProfileFor is the provider that transcribes a tenant's audio. Which
// voice speaks is a setting: models.SpokenVoice.
func SpeechProfileFor(db *gorm.DB, tenantID uint) (*models.SpeechProfile, error) {
	if ownOK(db, tenantID) {
		var p models.SpeechProfile
		if db.Where("tenant_id = ? AND is_default = ? AND enabled = ? AND transcribes = ?", tenantID, true, true, true).First(&p).Error == nil {
			return &p, nil
		}
	}
	return SystemSpeechProfileFor(db, tenantID)
}

// SystemSpeechProfileFor is the system's speech provider for a tenant: what
// it uses without its own, and what its own falls back to.
func SystemSpeechProfileFor(db *gorm.DB, tenantID uint) (*models.SpeechProfile, error) {
	def, err := DefaultProfile(db)
	if thirdPartyOK(db, tenantID) || (err == nil && def.OnPrem) {
		return def, err
	}
	var p models.SpeechProfile
	if db.Where("tenant_id IS NULL AND enabled = ? AND on_prem = ? AND transcribes = ?", true, true, true).
		Order("is_default DESC, id").First(&p).Error != nil {
		return nil, ErrNoOnPremProvider
	}
	return &p, nil
}

// LLMProfileFor is the language model for a tenant's transcripts.
func LLMProfileFor(db *gorm.DB, tenantID uint) (*models.LLMProfile, error) {
	if ownOK(db, tenantID) {
		var p models.LLMProfile
		if db.Where("tenant_id = ? AND is_default = ? AND enabled = ?", tenantID, true, true).First(&p).Error == nil {
			return &p, nil
		}
	}
	return SystemLLMProfileFor(db, tenantID)
}

// SystemLLMProfileFor is the system's language model for a tenant.
func SystemLLMProfileFor(db *gorm.DB, tenantID uint) (*models.LLMProfile, error) {
	def, err := DefaultLLMProfile(db)
	if thirdPartyOK(db, tenantID) || (err == nil && def.OnPrem) {
		return def, err
	}
	var p models.LLMProfile
	if db.Where("tenant_id IS NULL AND enabled = ? AND on_prem = ?", true, true).
		Order("is_default DESC, id").First(&p).Error != nil {
		return nil, ErrNoOnPremModel
	}
	return &p, nil
}

// profileStillOK is whether a queued job may keep the profile it was given:
// a system profile while the tenant's rules allow it, or the tenant's own
// while its plan does. Otherwise the job takes the tenant's current one.
func profileStillOK(db *gorm.DB, job *models.AIJob, owner *uint, onPrem bool) bool {
	if owner != nil {
		return *owner == job.TenantID && ownOK(db, job.TenantID)
	}
	return onPrem || thirdPartyOK(db, job.TenantID)
}

// fallBack moves a job from the tenant's failed provider to the system's,
// as a fresh job with its full retries. It doesn't when the system's would
// be over the plan's quota.
func (w *Worker) fallBack(job *models.AIJob, src statusSetter, systemID uint, why string) {
	msg := "The tenant's own provider failed (" + why + "), so the system's is trying"
	w.DB.Model(job).Updates(map[string]interface{}{"state": models.AIJobQueued, "claimed_until": nil,
		"next_run_at": w.Now(), "attempts": 0, "error": msg, "profile_id": systemID, "byok": false, "fell_back": true})
	if src != nil {
		src.setStatus(w.DB, models.AIJobQueued, msg)
	}
}

// ErrNoSpeaker: the voice chosen isn't one this tenant may use.
var ErrNoSpeaker = errors.New("That voice provider isn't available to this tenant")

// SpeakingProfiles are the profiles that may speak for a tenant, such as
// its greetings: its own when its plan allows them, then the system's its
// rules allow (ours always, outside ones when its calls may go outside).
func SpeakingProfiles(db *gorm.DB, tenantID uint) []models.SpeechProfile {
	var out []models.SpeechProfile
	if ownOK(db, tenantID) {
		db.Where("tenant_id = ? AND enabled = ? AND speaks = ?", tenantID, true, true).Order("name, id").Find(&out)
	}
	var sys []models.SpeechProfile
	db.Where("tenant_id IS NULL AND enabled = ? AND speaks = ?", true, true).Order("name, id").Find(&sys)
	third := thirdPartyOK(db, tenantID)
	for _, p := range sys {
		if p.OnPrem || third {
			out = append(out, p)
		}
	}
	return out
}

// SpeakingProfile is one of a tenant's SpeakingProfiles.
func SpeakingProfile(db *gorm.DB, tenantID, id uint) (*models.SpeechProfile, error) {
	for _, p := range SpeakingProfiles(db, tenantID) {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, ErrNoSpeaker
}

// SpeakingProfileOfFormat is the first of a tenant's SpeakingProfiles in a
// format, for greetings saved before profiles ("elevenlabs", "openai").
func SpeakingProfileOfFormat(db *gorm.DB, tenantID uint, format string) (*models.SpeechProfile, error) {
	for _, p := range SpeakingProfiles(db, tenantID) {
		if p.Format == format {
			return &p, nil
		}
	}
	return nil, ErrNoSpeaker
}
