// Package transcription turns a tenant's voicemail and call recordings
// into text with the system's speech provider.
//
// A job is made automatically when a message arrives or a recorded call
// ends (the tenant's mode is "automatic"), or when someone asks (Transcribe in the portal, or the public
// API). The worker runs queued jobs, retries what a provider couldn't do yet,
// and writes the transcript back to its source. SPEECH_PROVIDERS_DESIGN.md
// sections 4 and 10 describe the design.
package transcription

import (
	"errors"
	"time"

	"callsign/models"
	"callsign/services/speech"

	"gorm.io/gorm"
)

// Why a job couldn't be made. The messages are shown to people as they are.
var (
	ErrModuleOff = errors.New("Transcription isn't turned on for this tenant")
	ErrModeOff   = errors.New("Voicemail transcription is turned off in this tenant's settings")
	// ErrRecordingModeOff is ErrModeOff for call recordings.
	ErrRecordingModeOff = errors.New("Call recording transcription is turned off in this tenant's settings")
	ErrNoProvider       = errors.New("No speech provider is set up. A system administrator adds one under Speech Providers")
	ErrQuota            = errors.New("This month's transcription minutes are used up")
	ErrNoAudio          = errors.New("The recording isn't stored any more")
	ErrTooShort         = errors.New("The audio is too short to transcribe")
	// ErrNoSpeech is a transcript that came back empty.
	ErrNoSpeech = errors.New("No speech was heard")
)

// minAudioSecs is the shortest audio worth sending: a hang-up after the
// beep has nothing to say.
const minAudioSecs = 1

// DefaultProfile is the system's default speech provider, if one is on.
func DefaultProfile(db *gorm.DB) (*models.SpeechProfile, error) {
	var p models.SpeechProfile
	err := db.Where("tenant_id IS NULL AND is_default = ? AND enabled = ?", true, true).First(&p).Error
	if err != nil {
		return nil, ErrNoProvider
	}
	return &p, nil
}

// Availability says whether a tenant can transcribe voicemail, for the
// portal's Transcribe button.
type Availability struct {
	// Available is true when a person may ask for a transcript.
	Available bool   `json:"available"`
	Mode      string `json:"mode"`
	// Reason is why not, when Available is false.
	Reason string `json:"reason,omitempty"`
	// Provider names where the audio goes ("Deepgram"), for the button.
	Provider string `json:"provider,omitempty"`
	// Destination is the provider's host ("api.deepgram.com"), for the
	// pages that say where calls go.
	Destination string `json:"destination,omitempty"`
}

// VoicemailAvailability reports what the tenant's voicemail can do.
func VoicemailAvailability(db *gorm.DB, tenantID uint) Availability {
	if !models.ModuleEnabled(db, tenantID, models.ModuleTranscription) {
		return Availability{Mode: models.TranscribeOff, Reason: ErrModuleOff.Error()}
	}
	set := models.TranscriptionSettingsFor(db, tenantID)
	if set.VoicemailMode == models.TranscribeOff {
		return Availability{Mode: set.VoicemailMode, Reason: ErrModeOff.Error()}
	}
	p, err := SpeechProfileFor(db, tenantID)
	if err != nil {
		return Availability{Mode: set.VoicemailMode, Reason: err.Error()}
	}
	return Availability{Available: true, Mode: set.VoicemailMode, Provider: p.Name, Destination: speech.Host(p)}
}

// RecordingAvailability reports what the tenant's call recordings can do.
func RecordingAvailability(db *gorm.DB, tenantID uint) Availability {
	if !models.ModuleEnabled(db, tenantID, models.ModuleTranscription) {
		return Availability{Mode: models.TranscribeOff, Reason: ErrModuleOff.Error()}
	}
	set := models.TranscriptionSettingsFor(db, tenantID)
	if set.RecordingMode == models.TranscribeOff {
		return Availability{Mode: set.RecordingMode, Reason: ErrRecordingModeOff.Error()}
	}
	p, err := SpeechProfileFor(db, tenantID)
	if err != nil {
		return Availability{Mode: set.RecordingMode, Reason: err.Error()}
	}
	return Availability{Available: true, Mode: set.RecordingMode, Provider: p.Name, Destination: speech.Host(p)}
}

// MinutesUsed is the audio the tenant had transcribed this calendar month
// (UTC), in minutes, counting jobs that are running or done.
func MinutesUsed(db *gorm.DB, tenantID uint, now time.Time) float64 {
	start := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	var secs float64
	db.Model(&models.AIJob{}).Where("tenant_id = ? AND kind = ? AND created_at >= ? AND state IN ? AND byok = ?",
		tenantID, models.AIJobTranscribe, start, []string{models.AIJobRunning, models.AIJobDone}, false).
		Select("COALESCE(SUM(billed_sec), 0)").Scan(&secs)
	return secs / 60
}

// overQuota reports whether adding secs of audio would pass the plan's
// monthly minutes.
func overQuota(db *gorm.DB, tenantID uint, secs float64, now time.Time) bool {
	limit := models.TranscriptionSettingsFor(db, tenantID).MinutesPerMonth
	if limit <= 0 {
		return false
	}
	return MinutesUsed(db, tenantID, now)+secs/60 > float64(limit)
}

// Request asks for a transcript of one source.
type Request struct {
	TenantID   uint
	SourceType string
	SourceID   uint
	Trigger    string
	// RequestedBy is the user who pressed Transcribe, if any.
	RequestedBy *uint
}

// Enqueue makes a job for a source, or returns the one already waiting or
// running for it. An automatic request does nothing (nil, nil) when the
// tenant's mode isn't "automatic" or the source is left out of automatic
// transcription (an extension's switch, a confidential recording); an
// on-demand one works in either mode that isn't "off". Who may ask is the
// caller's to check.
func Enqueue(db *gorm.DB, r Request) (*models.AIJob, error) {
	src, err := sourceFor(db, r.SourceType, r.SourceID, r.TenantID)
	if err != nil {
		return nil, err
	}
	if !models.ModuleEnabled(db, r.TenantID, models.ModuleTranscription) {
		if r.Trigger == models.AITriggerAutomatic {
			return nil, nil
		}
		return nil, ErrModuleOff
	}
	mode := src.mode(db)
	switch {
	case mode == models.TranscribeOff:
		if r.Trigger == models.AITriggerAutomatic {
			return nil, nil
		}
		return nil, src.offErr()
	case r.Trigger == models.AITriggerAutomatic && (mode != models.TranscribeAutomatic || !src.autoOK(db)):
		return nil, nil
	}

	var running models.AIJob
	if db.Where("source_type = ? AND source_id = ? AND kind = ? AND state IN ?", r.SourceType, r.SourceID,
		models.AIJobTranscribe, []string{models.AIJobQueued, models.AIJobRunning}).First(&running).Error == nil {
		return &running, nil
	}

	profile, err := SpeechProfileFor(db, r.TenantID)
	if err != nil {
		if r.Trigger == models.AITriggerAutomatic {
			// Nothing to send it to: say so on the message, quietly.
			src.setStatus(db, models.AIJobSkipped, err.Error())
			return nil, nil
		}
		return nil, err
	}

	now := time.Now()
	job := &models.AIJob{TenantID: r.TenantID, Kind: models.AIJobTranscribe, SourceType: r.SourceType,
		SourceID: r.SourceID, ProfileID: &profile.ID, Trigger: r.Trigger, RequestedBy: r.RequestedBy,
		State: models.AIJobQueued, NextRunAt: &now, BYOK: profile.TenantID != nil}

	var refusal error
	switch {
	case src.audioSecs() < minAudioSecs:
		refusal = ErrTooShort
	case !job.BYOK && overQuota(db, r.TenantID, src.estimatedSecs(), now):
		refusal = ErrQuota
	}
	if refusal != nil {
		if r.Trigger == models.AITriggerOnDemand {
			return nil, refusal
		}
		job.State, job.Error, job.NextRunAt, job.FinishedAt = models.AIJobSkipped, refusal.Error(), nil, &now
	}
	if err := db.Create(job).Error; err != nil {
		return nil, err
	}
	src.setStatus(db, job.State, job.Error)
	return job, nil
}

// WaitVoicemail waits up to d for a message's transcript, and its AI
// summary when one is coming, to finish, and returns the message as it
// then is. It polls, so it works whichever API
// node's worker runs the job.
func WaitVoicemail(db *gorm.DB, messageID uint, d time.Duration) *models.VoicemailMessage {
	deadline := time.Now().Add(d)
	for {
		var m models.VoicemailMessage
		if db.First(&m, messageID).Error != nil {
			return nil
		}
		open := func(s string) bool { return s == models.AIJobQueued || s == models.AIJobRunning }
		if !(open(m.TranscriptionStatus) || open(m.SummaryStatus)) || !time.Now().Before(deadline) {
			return &m
		}
		time.Sleep(500 * time.Millisecond)
	}
}
