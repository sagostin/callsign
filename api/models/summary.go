package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// TranscriptSummary is an AI summary of a voicemail or call recording's
// transcript: the template's fields as JSON, with what made it. A source
// keeps its latest summary; a re-run replaces it once the new one is
// stored (SPEECH_PROVIDERS_DESIGN.md section 11.3).
type TranscriptSummary struct {
	ID        uint      `json:"-" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"id" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time `json:"created_at"`

	TenantID   uint   `json:"-" gorm:"index;not null"`
	SourceType string `json:"source_type" gorm:"size:16;not null;index:idx_summary_source"`
	SourceID   uint   `json:"-" gorm:"not null;index:idx_summary_source"`
	// TranscriptionID is the recording transcript it was made from.
	TranscriptionID *uint `json:"-"`

	ProfileID   *uint  `json:"-"`
	ProfileName string `json:"provider"`
	Model       string `json:"model"`
	// FellBack: the provider answered with its fallback model.
	FellBack        bool   `json:"fell_back,omitempty"`
	Template        string `json:"template" gorm:"size:32"`
	TemplateVersion int    `json:"template_version"`
	// CustomTemplateID is the tenant's or system's template version it
	// used, if any; CustomVersion is that version's number.
	CustomTemplateID *uint `json:"-"`
	CustomVersion    int   `json:"custom_version,omitempty"`
	// Fields is the template's fields as a JSON object.
	Fields string `json:"-" gorm:"type:text"`
	// Summary is the gist, copied from Fields for lists.
	Summary string `json:"summary" gorm:"type:text"`
	// FromParts: the transcript was too long for the model and was
	// summarized in parts first.
	FromParts    bool   `json:"from_parts,omitempty"`
	Parts        int    `json:"parts,omitempty"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	ProcessingMs int    `json:"processing_ms"`
	Trigger      string `json:"trigger" gorm:"size:16"`
}

// TableName keeps the name readable.
func (TranscriptSummary) TableName() string { return "transcript_summaries" }

// BeforeCreate generates the UUID.
func (s *TranscriptSummary) BeforeCreate(tx *gorm.DB) error {
	if s.UUID == uuid.Nil {
		s.UUID = uuid.New()
	}
	return nil
}

// DeleteSummaries removes a source's summaries, with the source.
func DeleteSummaries(db *gorm.DB, sourceType string, sourceID uint) error {
	return db.Where("source_type = ? AND source_id = ?", sourceType, sourceID).Delete(&TranscriptSummary{}).Error
}

// LatestSummary is a source's summary, if it has one.
func LatestSummary(db *gorm.DB, sourceType string, sourceID uint) *TranscriptSummary {
	var s TranscriptSummary
	if db.Where("source_type = ? AND source_id = ?", sourceType, sourceID).Order("id DESC").First(&s).Error != nil {
		return nil
	}
	return &s
}
