package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Language model API formats. As with speech, one adapter per API: most
// self-hosted servers copy the OpenAI chat API, so a base URL covers them.
const (
	LLMFormatAnthropic  = "anthropic"   // Claude, through the Messages API
	LLMFormatOpenAIChat = "openai_chat" // OpenAI, Azure OpenAI, Ollama, vLLM, LM Studio, LocalAI, llama.cpp
)

// LLMProfile is a language model provider: an API format, where it is,
// its key and the model. System profiles (TenantID nil) serve every
// tenant; one is the default.
type LLMProfile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID *uint  `json:"tenant_id,omitempty" gorm:"index"` // nil = system profile
	Name     string `json:"name" gorm:"not null"`
	Format   string `json:"format" gorm:"not null"`
	// BaseURL is the API's address up to the format's paths; "" is the
	// vendor's own.
	BaseURL         string `json:"base_url"`
	APIKeyEncrypted string `json:"-"`
	// AuthHeader: for the OpenAI chat format, "api-key" for Azure OpenAI;
	// "" sends the usual Authorization header.
	AuthHeader string `json:"auth_header"`
	Model      string `json:"model" gorm:"not null"`
	// MaxInputTokens caps what is sent; 0 is the model's own limit.
	MaxInputTokens int  `json:"max_input_tokens"`
	TimeoutSec     int  `json:"timeout_sec" gorm:"default:120"`
	IsDefault      bool `json:"is_default"`
	Enabled        bool `json:"enabled" gorm:"default:true"`
	// OnPrem marks a model that runs on the operator's own servers, for
	// tenants that mustn't send calls to a third party.
	OnPrem bool `json:"on_prem"`
	// FallbackToSystem: a tenant's own provider whose call fails lets the
	// job finish on the system's provider. Off, the tenant's calls go only
	// where it chose.
	FallbackToSystem bool `json:"fallback_to_system"`

	LastTestedAt  *time.Time `json:"last_tested_at,omitempty"`
	LastTestOK    bool       `json:"last_test_ok"`
	LastTestError string     `json:"last_test_error,omitempty"`
}

func (p *LLMProfile) BeforeCreate(tx *gorm.DB) error {
	if p.UUID == uuid.Nil {
		p.UUID = uuid.New()
	}
	return nil
}
