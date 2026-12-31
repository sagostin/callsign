package models

import (
	"time"

	"gorm.io/gorm"
)

// BackupSettings is the system backup schedule (one row, id 1). With no
// row the defaults apply (DefaultBackupSettings).
type BackupSettings struct {
	ID                uint      `json:"-" gorm:"primaryKey"`
	UpdatedAt         time.Time `json:"updated_at"`
	Enabled           bool      `json:"enabled"`
	Hour              int       `json:"hour"`               // 0–23, server time
	Keep              int       `json:"keep"`               // finished backups kept, newest first
	IncludeRecordings bool      `json:"include_recordings"` // call and conference recordings

	// Off-site copies: each finished backup is uploaded to S3-compatible
	// storage, encrypted to AgeRecipient when one is set.
	OffsiteEnabled bool   `json:"offsite_enabled"`
	S3Endpoint     string `json:"s3_endpoint" gorm:"size:255"`
	S3Region       string `json:"s3_region" gorm:"size:64"`
	S3Bucket       string `json:"s3_bucket" gorm:"size:128"`
	S3Prefix       string `json:"s3_prefix" gorm:"size:255"`
	S3PathStyle    bool   `json:"s3_path_style"`
	S3AccessKey    string `json:"s3_access_key" gorm:"size:255"`
	S3SecretKey    string `json:"-" gorm:"type:text"`             // sealed (SealSecret)
	OffsiteKeep    int    `json:"offsite_keep"`                   // copies kept there, newest first
	AgeRecipient   string `json:"age_recipient" gorm:"type:text"` // age public key(s), one per line
}

// DefaultBackupSettings: nightly at 02:00, the last 7 kept, recordings in.
func DefaultBackupSettings() BackupSettings {
	return BackupSettings{ID: 1, Enabled: true, Hour: 2, Keep: 7, IncludeRecordings: true, S3Region: "us-east-1", S3PathStyle: true, OffsiteKeep: 30}
}

// Backup statuses.
const (
	BackupRunning = "running"
	BackupDone    = "done"
	BackupFailed  = "failed"
	// BackupOffsiteOnly: the local archive was pruned; its off-site copy
	// is still there.
	BackupOffsiteOnly = "offsite_only"
)

// Backup is one system backup: the database and files in one archive in
// the backup folder.
type Backup struct {
	ID uint `json:"id" gorm:"primaryKey"`
	// Server has the file, when several share the load.
	Server             string     `json:"server" gorm:"size:255;not null;default:''"`
	CreatedAt          time.Time  `json:"created_at"`
	FinishedAt         *time.Time `json:"finished_at"`
	Status             string     `json:"status" gorm:"size:16;index;not null"` // running, done, failed
	StartedBy          string     `json:"started_by" gorm:"size:16;not null"`   // schedule, manual
	FileName           string     `json:"file_name" gorm:"size:128"`
	Size               int64      `json:"size"`
	Files              int        `json:"files"` // audio files in it (voicemail, recordings, faxes, tenant audio)
	IncludesRecordings bool       `json:"includes_recordings"`
	Error              string     `json:"error,omitempty" gorm:"type:text"`

	// The off-site copy: "" (none), uploading, uploaded, failed.
	OffsiteStatus string     `json:"offsite_status" gorm:"size:16"`
	OffsiteKey    string     `json:"offsite_key,omitempty" gorm:"size:512"`
	OffsiteSize   int64      `json:"offsite_size,omitempty"`
	OffsiteAt     *time.Time `json:"offsite_at,omitempty"`
	OffsiteError  string     `json:"offsite_error,omitempty" gorm:"type:text"`
	Encrypted     bool       `json:"encrypted"` // the off-site copy is age-encrypted
}

// TenantExport is one tenant's data exported to an archive, for moving
// it to another server or keeping a copy. Exports are removed after a
// few days.
type TenantExport struct {
	ID uint `json:"id" gorm:"primaryKey"`
	// Server has the file, when several share the load.
	Server     string     `json:"server" gorm:"size:255;not null;default:''"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	TenantID   uint       `json:"tenant_id" gorm:"index;not null"`
	CreatedBy  uint       `json:"created_by"`
	Status     string     `json:"status" gorm:"size:16;not null"` // running, done, failed
	History    bool       `json:"history"`                        // calls, texts, faxes and voicemail, with their files
	Recordings bool       `json:"recordings"`                     // call recording files (with history)
	FileName   string     `json:"file_name" gorm:"size:160"`
	Size       int64      `json:"size"`
	Rows       int        `json:"rows"`
	FileCount  int        `json:"file_count"`
	Error      string     `json:"error,omitempty" gorm:"type:text"`
}

// TenantImport is an export file uploaded to create a tenant from:
// uploading (in pieces), uploaded, ready or blocked (after a preview),
// running, done or failed. The file is removed a day after upload.
type TenantImport struct {
	ID uint `json:"id" gorm:"primaryKey"`
	// Server has the file, when several share the load.
	Server     string     `json:"server" gorm:"size:255;not null;default:''"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	CreatedBy  uint       `json:"created_by"`
	Status     string     `json:"status" gorm:"size:16;not null"`
	FileName   string     `json:"-" gorm:"size:160"`
	Size       int64      `json:"size"`
	Received   int64      `json:"received"`
	Domain     string     `json:"domain" gorm:"size:255"`
	Name       string     `json:"name" gorm:"size:255"`
	Preview    string     `json:"-" gorm:"type:text"` // JSON of the last preview
	TenantID   *uint      `json:"tenant_id"`          // the tenant it created
	Error      string     `json:"error,omitempty" gorm:"type:text"`
}

func (b *Backup) BeforeCreate(*gorm.DB) error       { b.Server = thisServer; return nil }
func (e *TenantExport) BeforeCreate(*gorm.DB) error { e.Server = thisServer; return nil }
func (i *TenantImport) BeforeCreate(*gorm.DB) error { i.Server = thisServer; return nil }
