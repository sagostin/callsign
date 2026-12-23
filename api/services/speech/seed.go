package speech

import (
	"strings"

	"gorm.io/gorm"

	"callsign/models"
)

// SeedFromEnv turns the old ELEVENLABS_API_KEY and OPENAI_API_KEY
// variables into system profiles that speak, once: a format that has, or
// has had, a system profile isn't seeded again, so deleting the profile
// sticks. It returns the names of the profiles it made.
func SeedFromEnv(db *gorm.DB, keys map[string]string) []string {
	var made []string
	for _, f := range []struct{ format, name string }{
		{models.SpeechFormatElevenLabs, "ElevenLabs"}, {models.SpeechFormatOpenAI, "OpenAI"},
	} {
		key := strings.TrimSpace(keys[f.format])
		if key == "" {
			continue
		}
		var n int64
		db.Unscoped().Model(&models.SpeechProfile{}).Where("tenant_id IS NULL AND format = ?", f.format).Count(&n)
		if n > 0 {
			continue
		}
		p := models.SpeechProfile{Name: f.name, Format: f.format, APIKeyEncrypted: models.SealSecret(key),
			TimeoutSec: 120, MaxFileMB: 25, Enabled: true, Speaks: true}
		if db.Create(&p).Error == nil {
			made = append(made, f.name)
		}
	}
	return made
}
