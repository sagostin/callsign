package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AI jobs: background work that sends a tenant's audio or text to a
// provider (SPEECH_PROVIDERS_DESIGN.md sections 4 and 11.3). Transcription
// is the first kind; summaries are the second.

// AI job kinds.
const (
	AIJobTranscribe = "transcribe"
	AIJobSummarize  = "summarize"
)

// What an AI job works on.
const (
	AISourceVoicemail = "voicemail"
	AISourceRecording = "recording"
	// AISourceLive is a call transcribed while it's up (live
	// transcription). Its job counts the minutes; SourceID is 0.
	AISourceLive = "live"
)

// How a job was started.
const (
	AITriggerAutomatic = "automatic"
	AITriggerOnDemand  = "on_demand"
	AITriggerLive      = "live" // transcribed while the call was up
)

// AI job states. A source's own status (VoicemailMessage.TranscriptionStatus)
// uses the same words, with "" for never transcribed.
const (
	AIJobQueued  = "queued"
	AIJobRunning = "running"
	AIJobDone    = "done"
	AIJobFailed  = "failed"
	AIJobSkipped = "skipped"
)

// AIJob is one piece of AI work.
type AIJob struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	TenantID   uint   `json:"tenant_id" gorm:"index;not null"`
	Kind       string `json:"kind" gorm:"size:16;not null"`
	SourceType string `json:"source_type" gorm:"size:16;not null;index:idx_ai_job_source"`
	SourceID   uint   `json:"source_id" gorm:"not null;index:idx_ai_job_source"`
	// ProfileID is the profile chosen when the job was made, kept for the
	// audit trail. A job whose profile has gone takes the current default.
	ProfileID   *uint  `json:"profile_id,omitempty"`
	Trigger     string `json:"trigger" gorm:"size:16"`
	RequestedBy *uint  `json:"requested_by,omitempty"`

	State        string     `json:"state" gorm:"size:16;not null;index"`
	Attempts     int        `json:"attempts"`
	NextRunAt    *time.Time `json:"next_run_at,omitempty" gorm:"index"`
	ClaimedUntil *time.Time `json:"-"`
	Error        string     `json:"error,omitempty"`
	// BilledSec is the audio length counted against the plan's minutes
	// (0 for a tenant's own provider).
	BilledSec float64 `json:"billed_sec"`
	// BYOK: the job uses the tenant's own provider, so the plan's quotas
	// don't count it. FellBack: the tenant's provider failed and the job
	// moved to the system's.
	BYOK       bool       `json:"byok" gorm:"column:byok"`
	FellBack   bool       `json:"fell_back"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// TableName keeps the name readable.
func (AIJob) TableName() string { return "ai_jobs" }

// BeforeCreate generates the UUID.
func (j *AIJob) BeforeCreate(tx *gorm.DB) error {
	if j.UUID == uuid.Nil {
		j.UUID = uuid.New()
	}
	return nil
}

// AIJobFinished reports whether a state is final.
func AIJobFinished(state string) bool {
	return state == AIJobDone || state == AIJobFailed || state == AIJobSkipped
}
