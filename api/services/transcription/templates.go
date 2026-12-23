package transcription

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"callsign/models"
	"callsign/services/llm"

	"gorm.io/gorm"
)

// Tenant and system summary templates: instruction text, fields and a
// language added to the built-in templates (SPEECH_PROVIDERS_DESIGN.md
// section 11.2). The fixed instruction stays first and can't be removed.

// Limits on what a template may add.
const (
	maxTemplateFields       = 10
	maxTemplateInstructions = 1000
	maxFieldLabel           = 60
	maxFieldInstruction     = 300
	maxChoiceOptions        = 12
	maxChoiceOption         = 40
	maxPreviewTranscript    = 20000
)

// BuiltinField is a field every summary of a kind has, for the editor.
type BuiltinField struct {
	Key         string `json:"key"`
	Description string `json:"description"`
}

// BuiltinFields are a source type's built-in fields, in order.
func BuiltinFields(sourceType string) []BuiltinField {
	tpl := baseTemplate(sourceType)
	props, _ := tpl.Schema["properties"].(map[string]interface{})
	var out []BuiltinField
	for _, k := range requiredKeys(tpl.Schema) {
		p, _ := props[k].(map[string]interface{})
		d, _ := p["description"].(string)
		out = append(out, BuiltinField{Key: k, Description: d})
	}
	return out
}

func baseTemplate(sourceType string) summaryTemplate {
	if sourceType == models.AISourceRecording {
		return recordingTemplate
	}
	return voicemailTemplate
}

func requiredKeys(schema map[string]interface{}) []string {
	switch r := schema["required"].(type) {
	case []string:
		return append([]string(nil), r...)
	case []interface{}:
		var out []string
		for _, x := range r {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// reserved are the built-in fields of every kind: a tenant's field can't
// take one's name, even on the other kind.
func reserved() map[string]bool {
	out := map[string]bool{}
	for _, t := range []string{models.AISourceVoicemail, models.AISourceRecording} {
		for _, f := range BuiltinFields(t) {
			out[f.Key] = true
		}
	}
	return out
}

var (
	fieldKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	nonKeyRe   = regexp.MustCompile(`[^a-z0-9]+`)
	languageRe = regexp.MustCompile(`^[\p{L}][\p{L} ()\-]*$`)
)

// fieldKey makes a key from a label: "Ticket category" is ticket_category.
func fieldKey(label string) string {
	k := strings.Trim(nonKeyRe.ReplaceAllString(strings.ToLower(label), "_"), "_")
	if len(k) > 40 {
		k = strings.TrimRight(k[:40], "_")
	}
	if k != "" && (k[0] < 'a' || k[0] > 'z') {
		k = "f_" + k
	}
	return k
}

// ValidateTemplate checks and tidies what a person entered.
func ValidateTemplate(t *models.SummaryTemplate) error {
	if t.SourceType != models.AISourceVoicemail && t.SourceType != models.AISourceRecording {
		return errors.New("A template is for voicemail or for call recordings")
	}
	t.Instructions = strings.TrimSpace(t.Instructions)
	if utf8.RuneCountInString(t.Instructions) > maxTemplateInstructions {
		return fmt.Errorf("Keep the instructions to %d characters", maxTemplateInstructions)
	}
	t.Language = strings.TrimSpace(t.Language)
	if t.Language != "" && (utf8.RuneCountInString(t.Language) > 40 || !languageRe.MatchString(t.Language)) {
		return errors.New("Name the language in words, such as English or French (Canada)")
	}
	if t.SourceType != models.AISourceVoicemail {
		t.UrgentSubject = false
	}
	if len(t.Fields) > maxTemplateFields {
		return fmt.Errorf("A template can add up to %d fields", maxTemplateFields)
	}
	taken, seen := reserved(), map[string]bool{}
	for i := range t.Fields {
		f := &t.Fields[i]
		f.Label = strings.TrimSpace(f.Label)
		f.Instruction = strings.TrimSpace(f.Instruction)
		n := i + 1
		if f.Label == "" {
			return fmt.Errorf("Field %d needs a name", n)
		}
		if utf8.RuneCountInString(f.Label) > maxFieldLabel {
			return fmt.Errorf("Keep field %d's name to %d characters", n, maxFieldLabel)
		}
		if utf8.RuneCountInString(f.Instruction) > maxFieldInstruction {
			return fmt.Errorf("Keep the instruction for %q to %d characters", f.Label, maxFieldInstruction)
		}
		if f.Instruction == "" {
			return fmt.Errorf("Say what %q should hold", f.Label)
		}
		f.Key = strings.TrimSpace(f.Key)
		if f.Key == "" {
			f.Key = fieldKey(f.Label)
		}
		if !fieldKeyRe.MatchString(f.Key) {
			return fmt.Errorf("The key for %q must be lower-case letters, digits and underscores, starting with a letter", f.Label)
		}
		if taken[f.Key] {
			return fmt.Errorf("%q is a built-in field; give %q another key", f.Key, f.Label)
		}
		if seen[f.Key] {
			return fmt.Errorf("Two fields have the key %q", f.Key)
		}
		seen[f.Key] = true
		switch f.Type {
		case models.SummaryFieldText, models.SummaryFieldYesNo:
			f.Options = nil
		case models.SummaryFieldChoice:
			var opts []string
			dup := map[string]bool{}
			for _, o := range f.Options {
				o = strings.TrimSpace(o)
				if o == "" {
					continue
				}
				if utf8.RuneCountInString(o) > maxChoiceOption {
					return fmt.Errorf("Keep %q's options to %d characters each", f.Label, maxChoiceOption)
				}
				if dup[strings.ToLower(o)] {
					return fmt.Errorf("%q has the option %q twice", f.Label, o)
				}
				dup[strings.ToLower(o)] = true
				opts = append(opts, o)
			}
			if len(opts) < 2 || len(opts) > maxChoiceOptions {
				return fmt.Errorf("%q needs between 2 and %d options", f.Label, maxChoiceOptions)
			}
			f.Options = opts
		default:
			return fmt.Errorf("%q needs a type: text, yes or no, or one of a list", f.Label)
		}
	}
	if t.Fields == nil {
		t.Fields = []models.SummaryField{}
	}
	return nil
}

// withCustom is a built-in template with a tenant's or the system's
// additions. The built-in schema isn't changed.
func withCustom(base summaryTemplate, t *models.SummaryTemplate) summaryTemplate {
	if t == nil {
		return base
	}
	out := base
	out.Custom = t
	out.Language = t.Language
	out.Notes = t.Instructions
	if len(t.Fields) == 0 {
		return out
	}
	props := map[string]interface{}{}
	for k, v := range base.Schema["properties"].(map[string]interface{}) {
		props[k] = v
	}
	order := requiredKeys(base.Schema)
	for _, f := range t.Fields {
		desc := f.Label + ": " + f.Instruction
		switch f.Type {
		case models.SummaryFieldYesNo:
			props[f.Key] = map[string]interface{}{"type": "boolean", "description": desc + " false if the call doesn't say."}
		case models.SummaryFieldChoice:
			opts := append([]string(nil), f.Options...)
			has := false
			for _, o := range opts {
				has = has || strings.EqualFold(o, "unknown")
			}
			if !has {
				opts = append(opts, "unknown")
			}
			props[f.Key] = oneOf(desc+` "unknown" if the call doesn't say.`, opts...)
		default:
			props[f.Key] = str(desc + " An empty string if the call doesn't say.")
		}
		order = append(order, f.Key)
	}
	out.Schema = object(props, order...)
	return out
}

// templateFor is the template a tenant's summaries of a kind use.
func templateFor(db *gorm.DB, tenantID uint, base summaryTemplate) summaryTemplate {
	return withCustom(base, models.ActiveSummaryTemplate(db, tenantID, base.Key))
}

// ---- Preview ----

// Errors a preview can give.
var (
	ErrPreviewBusy = errors.New("That's a lot of previews in a minute; wait a moment and try again")
)

// Preview is what a draft template gave for a sample transcript.
type Preview struct {
	Fields       map[string]interface{} `json:"fields"`
	CustomFields []models.SummaryField  `json:"custom_fields"`
	Transcript   string                 `json:"transcript"`
	Provider     string                 `json:"provider"`
	Destination  string                 `json:"destination"`
	Model        string                 `json:"model"`
	FromParts    bool                   `json:"from_parts,omitempty"`
	InputTokens  int                    `json:"input_tokens"`
	OutputTokens int                    `json:"output_tokens"`
	ElapsedMs    int                    `json:"elapsed_ms"`
}

// The sample voicemail a preview uses when no transcript is given.
const sampleVoicemail = `Hi, this is Sam Lee from Northwind. I'm calling about invoice forty-two; it looks like we were charged twice for March. ` +
	`Could someone call me back today on 555 0142? Thanks.`

// SampleTranscript is a source type's preview transcript.
func SampleTranscript(sourceType string) string {
	if sourceType == models.AISourceRecording {
		return llm.SampleTranscript
	}
	return sampleVoicemail
}

// previewLimiter allows a few previews a minute per owner, since each one
// is a call to the language model that the quota doesn't count.
type previewLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

var previews = previewLimiter{hits: map[string][]time.Time{}}

const previewsPerMinute = 6

func (l *previewLimiter) allow(owner string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	var keep []time.Time
	for _, t := range l.hits[owner] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) >= previewsPerMinute {
		l.hits[owner] = keep
		return false
	}
	l.hits[owner] = append(keep, now)
	return true
}

// PreviewTemplate summarizes a sample (or the given) transcript with a
// draft template. tenantID nil is the system's editor, which uses the
// system default model; a tenant's uses the tenant's model and quota.
func PreviewTemplate(ctx context.Context, db *gorm.DB, tenantID *uint, draft *models.SummaryTemplate, transcript string) (*Preview, error) {
	if err := ValidateTemplate(draft); err != nil {
		return nil, err
	}
	transcript = strings.TrimSpace(transcript)
	if transcript == "" {
		transcript = SampleTranscript(draft.SourceType)
	}
	if utf8.RuneCountInString(transcript) > maxPreviewTranscript {
		return nil, fmt.Errorf("Keep a preview transcript to %d characters", maxPreviewTranscript)
	}
	var profile *models.LLMProfile
	var err error
	owner := "system"
	if tenantID != nil {
		owner = fmt.Sprint(*tenantID)
		if limit := models.TranscriptionSettingsFor(db, *tenantID).SummariesPerMonth; limit > 0 && SummariesUsed(db, *tenantID, time.Now()) >= limit {
			return nil, ErrSummaryQuota
		}
		profile, err = LLMProfileFor(db, *tenantID)
	} else {
		profile, err = DefaultLLMProfile(db)
	}
	if err != nil {
		return nil, err
	}
	if !previews.allow(owner, time.Now()) {
		return nil, ErrPreviewBusy
	}
	client, err := llm.New(profile)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(profile.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
	defer cancel()
	tpl := withCustom(baseTemplate(draft.SourceType), draft)
	about := "This is a sample voicemail left in mailbox 100 (Front desk), 0:15 long, for trying out the summary template."
	if draft.SourceType == models.AISourceRecording {
		about = "This is a sample recorded call, 0:40 long, for trying out the summary template. Each line of the transcript starts with who was speaking."
	}
	start := time.Now()
	out, err := summarize(cctx, client, profile, tpl, about, transcript)
	if err != nil {
		return nil, previewError(err)
	}
	return &Preview{Fields: out.fields, CustomFields: draft.Fields, Transcript: transcript, Provider: profile.Name,
		Destination: llm.Host(profile), Model: out.model, FromParts: out.parts > 0, InputTokens: out.inputTokens,
		OutputTokens: out.outputTokens, ElapsedMs: int(time.Since(start).Milliseconds())}, nil
}

// PreviewFailed wraps a language model error, so the handler can tell it
// from a mistake in the draft.
type PreviewFailed struct{ Msg string }

func (e *PreviewFailed) Error() string { return e.Msg }

func previewError(err error) error {
	switch {
	case errors.Is(err, llm.ErrRefused):
		return &PreviewFailed{"The language model declined to summarize the sample"}
	case errors.Is(err, llm.ErrTruncated):
		return &PreviewFailed{"The summary was cut off at the model's answer limit"}
	case errors.Is(err, llm.ErrNotJSON):
		return &PreviewFailed{"The language model didn't answer in the form asked for; try again, or simplify the fields"}
	}
	return &PreviewFailed{"The language model didn't answer: " + err.Error()}
}
