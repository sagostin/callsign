package models

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Summary field types a tenant can add.
const (
	SummaryFieldText   = "text"
	SummaryFieldYesNo  = "yes_no"
	SummaryFieldChoice = "choice"
)

// SummaryField is a field a tenant or the system adds to a summary
// template. It goes into the JSON schema, so it comes back typed.
type SummaryField struct {
	// Key is the field's name in the summary's JSON, for connectors.
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"`
	// Options are a choice field's values.
	Options     []string `json:"options,omitempty"`
	Instruction string   `json:"instruction"`
}

// SummaryTemplate is what a tenant or the system adds to a built-in summary
// template: instruction text, fields, the language to write in, and for
// voicemail whether urgent messages say so in the email subject. Each save
// is a new version and old versions stay, so a summary shows the fields it
// was made with (SPEECH_PROVIDERS_DESIGN.md section 11.2). A tenant's
// template replaces the system one; going back to the system's deletes the
// tenant's versions, which stay readable for old summaries.
type SummaryTemplate struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time      `json:"created_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID   *uint  `json:"-" gorm:"index:idx_summary_template"` // nil = system
	SourceType string `json:"source_type" gorm:"size:16;not null;index:idx_summary_template"`
	Version    int    `json:"version" gorm:"not null"`

	Instructions string `json:"instructions" gorm:"type:text"`
	// FieldsJSON is Fields as stored.
	FieldsJSON string         `json:"-" gorm:"column:fields;type:text"`
	Fields     []SummaryField `json:"fields" gorm:"-"`
	// Language is the language summaries are written in; "" is the
	// transcript's own.
	Language string `json:"language" gorm:"size:40"`
	// UrgentSubject: a voicemail the summary calls urgent starts its
	// email subject with "Urgent: ".
	UrgentSubject bool   `json:"urgent_subject"`
	CreatedBy     string `json:"created_by,omitempty"`
}

// BeforeSave stores Fields.
func (t *SummaryTemplate) BeforeSave(tx *gorm.DB) error {
	if t.Fields == nil {
		t.Fields = []SummaryField{}
	}
	b, err := json.Marshal(t.Fields)
	t.FieldsJSON = string(b)
	return err
}

// AfterFind reads Fields.
func (t *SummaryTemplate) AfterFind(tx *gorm.DB) error {
	t.Fields = nil
	if t.FieldsJSON != "" {
		_ = json.Unmarshal([]byte(t.FieldsJSON), &t.Fields)
	}
	if t.Fields == nil {
		t.Fields = []SummaryField{}
	}
	return nil
}

func scopeTemplates(db *gorm.DB, tenantID *uint, sourceType string) *gorm.DB {
	q := db.Where("source_type = ?", sourceType)
	if tenantID == nil {
		return q.Where("tenant_id IS NULL")
	}
	return q.Where("tenant_id = ?", *tenantID)
}

// OwnSummaryTemplate is the latest version a tenant (nil: the system) saved
// for a source type, if it has one.
func OwnSummaryTemplate(db *gorm.DB, tenantID *uint, sourceType string) *SummaryTemplate {
	var t SummaryTemplate
	if scopeTemplates(db, tenantID, sourceType).Order("version DESC").First(&t).Error != nil {
		return nil
	}
	return &t
}

// ActiveSummaryTemplate is the template a tenant's summaries use: its own,
// else the system's, else nil (the built-in one alone).
func ActiveSummaryTemplate(db *gorm.DB, tenantID uint, sourceType string) *SummaryTemplate {
	if t := OwnSummaryTemplate(db, &tenantID, sourceType); t != nil {
		return t
	}
	return OwnSummaryTemplate(db, nil, sourceType)
}

// SaveSummaryTemplate stores t as the next version for its owner.
func SaveSummaryTemplate(db *gorm.DB, t *SummaryTemplate) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var last int
		scopeTemplates(tx.Unscoped().Model(&SummaryTemplate{}), t.TenantID, t.SourceType).
			Select("COALESCE(MAX(version), 0)").Scan(&last)
		t.ID, t.Version = 0, last+1
		return tx.Create(t).Error
	})
}

// ResetSummaryTemplate drops an owner's template, so it follows the system
// (or, for the system, the built-in one).
func ResetSummaryTemplate(db *gorm.DB, tenantID *uint, sourceType string) error {
	return scopeTemplates(db, tenantID, sourceType).Delete(&SummaryTemplate{}).Error
}

// SummaryTemplateByID finds a version, deleted or not, for an old summary.
func SummaryTemplateByID(db *gorm.DB, id *uint) *SummaryTemplate {
	if id == nil {
		return nil
	}
	var t SummaryTemplate
	if db.Unscoped().First(&t, *id).Error != nil {
		return nil
	}
	return &t
}

// SummaryFieldValue is a custom field's value as a line of text, or "" when
// the call didn't say.
func SummaryFieldValue(f SummaryField, v interface{}) string {
	switch x := v.(type) {
	case bool:
		if f.Type != SummaryFieldYesNo {
			return ""
		}
		if x {
			return "Yes"
		}
		return "No"
	case string:
		x = strings.TrimSpace(x)
		if f.Type == SummaryFieldChoice && strings.EqualFold(x, "unknown") {
			return ""
		}
		return x
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}
