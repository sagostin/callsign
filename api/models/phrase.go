package models

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// AudioPhrase is one message made of pieces: recordings, text a voice
// reads, values filled in during the call ("You are caller", 3, "in line")
// and pauses. It's chosen wherever a recording is, as "phrase:<id>". With
// no tenant (0) it's one the system admin shares with every tenant.
type AudioPhrase struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	TenantID    uint          `json:"tenant_id" gorm:"index;not null"`
	Name        string        `json:"name" gorm:"not null"`
	Description string        `json:"description"`
	Pieces      []PhrasePiece `json:"pieces" gorm:"serializer:json;type:text"`

	// Shared is a system admin's phrase, seen from a tenant. Not stored.
	Shared bool `json:"shared" gorm:"-"`
}

// PhrasePiece is one part of a phrase. Which fields it has depends on Type.
type PhrasePiece struct {
	Type   string `json:"type"`
	Sound  string `json:"sound,omitempty"`  // an audio reference, not another phrase
	Text   string `json:"text,omitempty"`   // may hold ${names}
	Voice  string `json:"voice,omitempty"`  // "" = the tenant's
	Value  string `json:"value,omitempty"`  // ${name}, or something fixed
	Format string `json:"format,omitempty"` // how the value is read
	MS     int    `json:"ms,omitempty"`     // a pause's length
}

// The kinds of piece.
const (
	PhraseSound = "sound"
	PhraseText  = "text"
	PhraseValue = "value"
	PhrasePause = "pause"
)

// How a value is read.
const (
	SayDigits   = "digits"
	SayNumber   = "number"
	SaySpelled  = "spelled"
	SayCurrency = "currency"
	SayDate     = "date"
	SayTime     = "time"
	SayDateTime = "datetime"
)

var phraseFormats = map[string]bool{SayDigits: true, SayNumber: true, SaySpelled: true, SayCurrency: true, SayDate: true, SayTime: true, SayDateTime: true}

const (
	// AudioRefPhrase starts a reference to a phrase.
	AudioRefPhrase  = "phrase:"
	maxPhrasePieces = 30
	maxPhraseText   = 1000
)

// PhraseRef is how a phrase is written where it's chosen.
func PhraseRef(id uint) string { return AudioRefPhrase + strconv.FormatUint(uint64(id), 10) }

// PhraseByRef is the phrase a reference names, if the tenant can use it:
// its own, or a shared one.
func PhraseByRef(db *gorm.DB, tenantID uint, ref string) (*AudioPhrase, error) {
	id, err := strconv.ParseUint(strings.TrimPrefix(ref, AudioRefPhrase), 10, 32)
	if err != nil || id == 0 || !strings.HasPrefix(ref, AudioRefPhrase) {
		return nil, fmt.Errorf("%q is not a phrase", ref)
	}
	var p AudioPhrase
	if db.Where("id = ? AND tenant_id IN ?", id, []uint{tenantID, 0}).First(&p).Error != nil {
		return nil, errors.New("that phrase doesn't exist any more")
	}
	return &p, nil
}

var phraseName = regexp.MustCompile(`\$\{([^}]*)\}`)

// CheckPhrasePieces checks a phrase's pieces before they're saved or
// listened to, and drops the fields a piece's type doesn't use.
func CheckPhrasePieces(db *gorm.DB, tenantID uint, pieces []PhrasePiece) error {
	if len(pieces) == 0 {
		return errors.New("Add at least one piece")
	}
	if len(pieces) > maxPhrasePieces {
		return fmt.Errorf("A phrase can have at most %d pieces", maxPhrasePieces)
	}
	for i := range pieces {
		p := pieces[i]
		if err := checkPhrasePiece(db, tenantID, &p); err != nil {
			return fmt.Errorf("Piece %d: %w", i+1, err)
		}
		pieces[i] = p
	}
	return nil
}

func checkPhrasePiece(db *gorm.DB, tenantID uint, p *PhrasePiece) error {
	switch p.Type {
	case PhraseSound:
		*p = PhrasePiece{Type: p.Type, Sound: strings.TrimSpace(p.Sound)}
		switch {
		case p.Sound == "":
			return errors.New("choose a recording")
		case strings.HasPrefix(p.Sound, AudioRefPhrase):
			return errors.New("a phrase can't be part of another")
		case strings.ContainsAny(p.Sound, "!'"): // between the files of a list, and around it
			return errors.New("that sound's file name has ! or ' in it: rename the file")
		}
		return ValidateIVRAudio(db, tenantID, p.Sound)
	case PhraseText:
		*p = PhrasePiece{Type: p.Type, Text: strings.TrimSpace(p.Text), Voice: StepVoice(p.Voice)}
		if p.Text == "" {
			return errors.New("enter the text to read")
		}
		if len([]rune(p.Text)) > maxPhraseText {
			return fmt.Errorf("the text can be up to %d characters", maxPhraseText)
		}
		return checkStepVoice(db, tenantID, p.Voice)
	case PhraseValue:
		*p = PhrasePiece{Type: p.Type, Value: strings.TrimSpace(p.Value), Format: p.Format}
		if p.Value == "" {
			return errors.New("choose the value to read")
		}
		if len(p.Value) > 200 {
			return errors.New("the value is too long")
		}
		if !phraseFormats[p.Format] {
			return errors.New("choose how the value is read")
		}
		return nil
	case PhrasePause:
		*p = PhrasePiece{Type: p.Type, MS: p.MS}
		if p.MS < 100 || p.MS > 10000 {
			return errors.New("a pause can be 0.1 to 10 seconds")
		}
		return nil
	}
	return fmt.Errorf("unknown kind %q", p.Type)
}

// PhraseNow is the value for the moment the phrase is heard.
const PhraseNow = "now"

// FillPhrase puts a call's values in a phrase's text or value: value gives
// one by name. A name nothing has a value for is left out.
func FillPhrase(s string, value func(name string) string) string {
	return phraseName.ReplaceAllStringFunc(s, func(v string) string {
		if value == nil {
			return ""
		}
		return value(v[2 : len(v)-1])
	})
}

// ParseSayTime reads a value as a moment, in the tenant's time zone unless
// it names its own: 2026-03-01, 2026-03-01 15:30, 15:30, or seconds since
// 1970.
func ParseSayTime(v string, loc *time.Location) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && len(v) >= 9 && len(v) <= 11 {
		return time.Unix(n, 0).In(loc), true
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.In(loc), true
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, true
		}
	}
	if t, err := time.Parse("15:04", v); err == nil {
		n := time.Now().In(loc)
		return time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, loc), true
	}
	return time.Time{}, false
}

// PhraseSpokenTexts are the texts a phrase always says the same way.
func PhraseSpokenTexts(pieces []PhrasePiece) []SpokenText {
	var out []SpokenText
	for _, p := range pieces {
		if p.Type == PhraseText && !strings.Contains(p.Text, "${") {
			out = append(out, SpokenText{StepVoice(p.Voice), p.Text})
		}
	}
	return out
}
