package models

import "time"

// BackupSettings is the system backup schedule (one row, id 1). With no
// row the defaults apply (DefaultBackupSettings).
type BackupSettings struct {
	ID                uint      `json:"-" gorm:"primaryKey"`
	UpdatedAt         time.Time `json:"updated_at"`
	Enabled           bool      `json:"enabled"`
	Hour              int       `json:"hour"`               // 0–23, server time
	Keep              int       `json:"keep"`               // finished backups kept, newest first
	IncludeRecordings bool      `json:"include_recordings"` // call and conference recordings
}

// DefaultBackupSettings: nightly at 02:00, the last 7 kept, recordings in.
func DefaultBackupSettings() BackupSettings {
	return BackupSettings{ID: 1, Enabled: true, Hour: 2, Keep: 7, IncludeRecordings: true}
}

// Backup statuses.
const (
	BackupRunning = "running"
	BackupDone    = "done"
	BackupFailed  = "failed"
)

// Backup is one system backup: the database and files in one archive in
// the backup folder.
type Backup struct {
	ID                 uint       `json:"id" gorm:"primaryKey"`
	CreatedAt          time.Time  `json:"created_at"`
	FinishedAt         *time.Time `json:"finished_at"`
	Status             string     `json:"status" gorm:"size:16;index;not null"` // running, done, failed
	StartedBy          string     `json:"started_by" gorm:"size:16;not null"`   // schedule, manual
	FileName           string     `json:"file_name" gorm:"size:128"`
	Size               int64      `json:"size"`
	Files              int        `json:"files"` // audio files in it (voicemail, recordings, faxes, tenant audio)
	IncludesRecordings bool       `json:"includes_recordings"`
	Error              string     `json:"error,omitempty" gorm:"type:text"`
}
