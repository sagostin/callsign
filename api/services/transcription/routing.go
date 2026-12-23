package transcription

import (
	"errors"

	"callsign/models"

	"gorm.io/gorm"
)

// Which provider a tenant's work goes to. A tenant with "Send calls to
// outside AI providers" off may only use profiles marked as running on the
// operator's own servers (SPEECH_PROVIDERS_DESIGN.md section 3, step 4).

var (
	// ErrNoOnPremProvider: outside providers are off and none of ours is set up.
	ErrNoOnPremProvider = errors.New("This tenant's calls stay on our own servers, and no speech provider running on them is set up")
	// ErrNoOnPremModel: the same, for language models.
	ErrNoOnPremModel = errors.New("This tenant's calls stay on our own servers, and no language model running on them is set up")
)

// thirdPartyOK is whether a tenant's calls may go to an outside provider.
func thirdPartyOK(db *gorm.DB, tenantID uint) bool {
	return models.TranscriptionSettingsFor(db, tenantID).AllowThirdParty
}

// SpeechProfileFor is the speech provider for a tenant's audio: the system
// default, or, when the tenant's calls must stay on our servers and the
// default isn't one of ours, the first of ours that is on.
func SpeechProfileFor(db *gorm.DB, tenantID uint) (*models.SpeechProfile, error) {
	def, err := DefaultProfile(db)
	if thirdPartyOK(db, tenantID) || (err == nil && def.OnPrem) {
		return def, err
	}
	var p models.SpeechProfile
	if db.Where("tenant_id IS NULL AND enabled = ? AND on_prem = ?", true, true).
		Order("is_default DESC, id").First(&p).Error != nil {
		return nil, ErrNoOnPremProvider
	}
	return &p, nil
}

// LLMProfileFor is the language model for a tenant's transcripts, chosen
// the same way.
func LLMProfileFor(db *gorm.DB, tenantID uint) (*models.LLMProfile, error) {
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
