package models

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/services/audio"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MediaType represents the type of audio file
type MediaType string

const (
	MediaTypeGreeting  MediaType = "greeting"
	MediaTypeRecording MediaType = "recording"
	MediaTypeMusic     MediaType = "music"
	MediaTypeQueue     MediaType = "queue"
	MediaTypeSystem    MediaType = "system"
	MediaTypeCustom    MediaType = "custom"
)

// MediaFile is a recording in the Audio page: a tenant's, or with no tenant
// (0) one the system admin shares with every tenant.
type MediaFile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// Metadata
	Name        string    `json:"name" gorm:"not null"`
	Description string    `json:"description"`
	Type        MediaType `json:"type" gorm:"index;default:'custom'"`
	Category    string    `json:"category"` // Generic category tag (IVR, Voicemail, etc.)

	// File Info
	Filename string `json:"filename" gorm:"not null"`
	Path     string `json:"path" gorm:"not null"` // Relative to storage root
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`

	Seconds float64 `json:"seconds"`

	// A recording made from text keeps what it says and who says it, so it
	// can be changed and made again in the same place.
	Text      string  `json:"text,omitempty"`
	VoiceID   string  `json:"voice_id,omitempty"`
	ProfileID *uint   `json:"profile_id,omitempty"` // the speech profile that speaks, nil for the built-in voice
	Speed     float64 `json:"speed,omitempty"`
	// Status is MediaMaking while the voice speaks, or MediaFailed (Error
	// says why; an earlier version still plays), else "".
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`

	// Shared is a system admin's recording, seen from a tenant. Not stored.
	Shared bool `json:"shared" gorm:"-"`

	// PlaybackPath is the absolute path FreeSWITCH plays the file from
	// (what an IVR greeting or playback action takes). Not stored.
	PlaybackPath string `json:"playback_path" gorm:"-"`
}

// MediaFile.Status.
const (
	MediaMaking = "making"
	MediaFailed = "failed"
)

// SharedMediaDir holds the recordings every tenant can use, under the
// storage root.
const SharedMediaDir = "shared/media"

// MediaDir is where a tenant's recordings go (0: the shared ones), under
// the storage root.
func MediaDir(tenantID uint) string {
	if tenantID == 0 {
		return SharedMediaDir
	}
	return fmt.Sprintf("tenants/%d/media/recording", tenantID)
}

// MediaStorageRoot is FreeSWITCH's sounds directory, which the API mounts
// too. MediaFile.Path is relative to it. A var so tests can move it.
var MediaStorageRoot = "/usr/share/freeswitch/sounds"

// AfterFind fills PlaybackPath.
func (m *MediaFile) AfterFind(tx *gorm.DB) error {
	m.fillPlaybackPath()
	return nil
}

// AfterCreate fills PlaybackPath on a new row.
func (m *MediaFile) AfterCreate(tx *gorm.DB) error {
	m.fillPlaybackPath()
	return nil
}

func (m *MediaFile) fillPlaybackPath() {
	m.PlaybackPath = ""
	if m.Path != "" {
		m.PlaybackPath = filepath.Join(MediaStorageRoot, m.Path)
	}
}

// BeforeCreate generates UUID
func (m *MediaFile) BeforeCreate(tx *gorm.DB) error {
	m.UUID = uuid.New()
	return nil
}

// MoveGreetingsToRecordings brings greetings made from text on the old AI
// Greetings page into the recordings, where everything a menu can play now
// is. People's own voicemail greetings stay as they are.
func MoveGreetingsToRecordings(db *gorm.DB) error {
	var old []GreetingScript
	if err := db.Where("tenant_id IS NOT NULL AND user_id IS NULL AND extension_id IS NULL").Find(&old).Error; err != nil {
		return err
	}
	for _, g := range old {
		m := MediaFile{TenantID: *g.TenantID, Name: g.Name, Description: g.Description, Type: MediaTypeRecording,
			Text: g.ScriptText, VoiceID: g.VoiceID, ProfileID: g.ProfileID, Speed: g.Speed, Seconds: audio.Seconds(g.FilePath)}
		if st, err := os.Stat(g.FilePath); err == nil && strings.HasPrefix(g.FilePath, MediaStorageRoot+"/") {
			m.Path, m.Filename = strings.TrimPrefix(g.FilePath, MediaStorageRoot+"/"), filepath.Base(g.FilePath)
			m.Size, m.MimeType = st.Size(), "audio/wav"
		} else {
			m.Status, m.Error = MediaFailed, "It was never made. Edit and save it to make it now"
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&m).Error; err != nil {
				return err
			}
			return tx.Delete(&g).Error
		})
		if err != nil {
			return err
		}
	}
	return nil
}
