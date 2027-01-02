package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Speech API formats. One adapter per format, not per vendor: most
// self-hosted servers copy one of these APIs, so a base URL covers them.
const (
	SpeechFormatOpenAI     = "openai"     // OpenAI, Azure OpenAI, faster-whisper / Speaches, LocalAI, Groq…
	SpeechFormatDeepgram   = "deepgram"   // Deepgram cloud or self-hosted
	SpeechFormatElevenLabs = "elevenlabs" // ElevenLabs Scribe
)

// SpeechProfile is a speech provider: an API format, where it is and its
// key. It transcribes, speaks, or both. System profiles (TenantID nil) serve
// every tenant.
type SpeechProfile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID *uint  `json:"tenant_id,omitempty" gorm:"index"` // nil = system profile
	Name     string `json:"name" gorm:"not null"`
	Format   string `json:"format" gorm:"not null"`
	// BaseURL is the API's address up to the format's paths; "" is the
	// vendor's own (https://api.openai.com/v1 and so on).
	BaseURL         string `json:"base_url"`
	APIKeyEncrypted string `json:"-"`
	// AuthHeader: for the OpenAI format, "api-key" for Azure OpenAI; ""
	// sends the usual Authorization header.
	AuthHeader string `json:"auth_header"`
	Model      string `json:"model"`    // "" = the format's default
	Language   string `json:"language"` // "" = detect
	TimeoutSec int    `json:"timeout_sec" gorm:"default:120"`
	MaxFileMB  int    `json:"max_file_mb" gorm:"default:25"`
	// Transcribes: the profile turns audio into text. IsDefault is the one
	// of those in use; the voice in use is a setting (SpokenVoice).
	Transcribes bool `json:"transcribes" gorm:"default:true"`
	IsDefault   bool `json:"is_default"`
	Enabled     bool `json:"enabled" gorm:"default:true"`
	// OnPrem marks a provider that runs on the operator's own servers, for
	// tenants that mustn't send calls to a third party.
	OnPrem bool `json:"on_prem"`
	// FallbackToSystem: a tenant's own provider whose call fails lets the
	// job finish on the system's provider. Off, the tenant's calls go only
	// where it chose.
	FallbackToSystem bool `json:"fallback_to_system"`
	// LiveStreaming sends live calls to the provider's streaming interface
	// as they're spoken, rather than as an upload per utterance. Only the
	// formats that have one (speech.CanStream), and not self-hosted servers
	// that speak only the upload API.
	LiveStreaming bool `json:"live_streaming"`
	// LiveFormat is the streaming interface's API format at the same address,
	// for a server that takes uploads in one format and live audio in another;
	// "" is Format. LiveModel is the model it uses ("" = Model, or the
	// format's when LiveFormat is another).
	LiveFormat string `json:"live_format"`
	LiveModel  string `json:"live_model"`

	// Speaks: the profile turns text into audio, for greetings and menus.
	Speaks bool `json:"speaks"`
	// Voice is the voice it speaks with unless one is chosen ("" = the
	// format's); SpeakModel the model ("" = the format's).
	Voice      string `json:"voice"`
	SpeakModel string `json:"speak_model"`

	LastTestedAt  *time.Time `json:"last_tested_at,omitempty"`
	LastTestOK    bool       `json:"last_test_ok"`
	LastTestError string     `json:"last_test_error,omitempty"`
}

func (p *SpeechProfile) BeforeCreate(tx *gorm.DB) error {
	if p.UUID == uuid.Nil {
		p.UUID = uuid.New()
	}
	return nil
}
