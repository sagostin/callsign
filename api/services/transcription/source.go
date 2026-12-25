package transcription

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/events"
	"callsign/services/speech"

	"gorm.io/gorm"
)

var (
	errGone          = errors.New("The message was deleted before it was transcribed")
	errRecordingGone = errors.New("The recording was deleted before it was transcribed")
)

// source is something with audio to transcribe: a voicemail message or a
// call recording.
type source interface {
	mode(db *gorm.DB) string
	// offErr is the refusal when the source's mode is off.
	offErr() error
	// autoOK reports whether automatic transcription may take this one
	// (the extension's switch, a confidential recording).
	autoOK(db *gorm.DB) bool
	audioSecs() int
	// estimatedSecs is what the provider will bill, for the quota check
	// before the audio is read: both sides of a stereo recording.
	estimatedSecs() float64
	// tracks reads the audio to send: one per speaker where the sides are
	// on separate channels. None means there's nothing to hear.
	tracks() ([]track, error)
	// setStatus records the job's progress on the source.
	setStatus(db *gorm.DB, state, errMsg string)
	// saveResult stores the transcript and marks the source done.
	saveResult(db *gorm.DB, job *models.AIJob, profile *models.SpeechProfile, res *speech.Result) error
	// published raises the source's "transcribed" event.
	published(db *gorm.DB, publicURL string, job *models.AIJob, res *speech.Result)
}

// track is one piece of audio for the provider.
type track struct {
	audio   speech.Audio
	speaker string // "" for a single mixed track
	secs    float64
}

func sourceFor(db *gorm.DB, typ string, id, tenantID uint) (source, error) {
	switch typ {
	case models.AISourceVoicemail:
		var m models.VoicemailMessage
		if err := db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&m).Error; err != nil {
			return nil, errGone
		}
		return &voicemailSource{m: &m}, nil
	case models.AISourceRecording:
		var r models.CallRecording
		if err := db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&r).Error; err != nil {
			return nil, errRecordingGone
		}
		return &recordingSource{r: &r}, nil
	}
	return nil, errors.New("unknown source type " + typ)
}

func profileName(db *gorm.DB, job *models.AIJob) string {
	if job.ProfileID == nil {
		return ""
	}
	var p models.SpeechProfile
	if db.Select("id", "name").First(&p, *job.ProfileID).Error != nil {
		return ""
	}
	return p.Name
}

// fileTrack reads a whole file as one track.
func fileTrack(path string, secs float64) ([]track, error) {
	if path == "" {
		return nil, ErrNoAudio
	}
	a, err := speech.FileAudio(path)
	if err != nil {
		return nil, ErrNoAudio
	}
	if w, err := parseWAV(a.Data); err == nil {
		secs = w.seconds()
	}
	return []track{{audio: a, secs: secs}}, nil
}

// ---- Voicemail ----

type voicemailSource struct{ m *models.VoicemailMessage }

func (v *voicemailSource) mode(db *gorm.DB) string {
	return models.TranscriptionSettingsFor(db, v.m.TenantID).VoicemailMode
}
func (v *voicemailSource) offErr() error          { return ErrModeOff }
func (v *voicemailSource) autoOK(*gorm.DB) bool   { return true }
func (v *voicemailSource) audioSecs() int         { return v.m.Duration }
func (v *voicemailSource) estimatedSecs() float64 { return float64(v.m.Duration) }
func (v *voicemailSource) tracks() ([]track, error) {
	return fileTrack(v.m.FilePath, float64(v.m.Duration))
}

func (v *voicemailSource) setStatus(db *gorm.DB, state, errMsg string) {
	db.Model(&models.VoicemailMessage{}).Where("id = ?", v.m.ID).
		Updates(map[string]interface{}{"transcription_status": state, "transcription_error": errMsg})
}

func (v *voicemailSource) saveResult(db *gorm.DB, _ *models.AIJob, _ *models.SpeechProfile, res *speech.Result) error {
	now := time.Now()
	segs := ""
	if len(res.Segments) > 0 {
		b, _ := json.Marshal(res.Segments)
		segs = string(b)
	}
	return db.Model(&models.VoicemailMessage{}).Where("id = ?", v.m.ID).Updates(map[string]interface{}{
		"transcription_status": models.AIJobDone, "transcription_error": "",
		"transcription": strings.TrimSpace(res.Text), "transcription_language": res.Language,
		"transcription_segments": segs, "transcribed_at": &now,
	}).Error
}

// voicemailTranscribed is the data of a voicemail.transcribed event.
type voicemailTranscribed struct {
	MessageID   string           `json:"message_id"`
	CallID      string           `json:"call_id,omitempty"`
	Mailbox     string           `json:"mailbox"`
	MailboxName string           `json:"mailbox_name,omitempty"`
	From        string           `json:"from"`
	FromName    string           `json:"from_name,omitempty"`
	Duration    int              `json:"duration"`
	RecordedAt  time.Time        `json:"recorded_at"`
	Text        string           `json:"text"`
	Language    string           `json:"language,omitempty"`
	Segments    []speech.Segment `json:"segments,omitempty"`
	// Trigger is "automatic" or "on_demand".
	Trigger  string `json:"trigger"`
	Provider string `json:"provider,omitempty"`
	AudioURL string `json:"audio_url"`
}

func (v *voicemailSource) published(db *gorm.DB, publicURL string, job *models.AIJob, res *speech.Result) {
	var box models.VoicemailBox
	if db.First(&box, v.m.BoxID).Error != nil {
		return
	}
	name := models.ExtensionDisplayName(db, box.TenantID, box.Extension)
	events.Publish(db, v.m.TenantID, events.VoicemailTranscribed, voicemailTranscribed{
		MessageID: v.m.UUID.String(), CallID: v.m.ChannelUUID, Mailbox: box.Extension, MailboxName: name,
		From: v.m.CallerIDNumber, FromName: v.m.CallerIDName, Duration: v.m.Duration, RecordedAt: v.m.RecordedAt.UTC(),
		Text: strings.TrimSpace(res.Text), Language: res.Language, Segments: res.Segments,
		Trigger: job.Trigger, Provider: profileName(db, job),
		AudioURL: strings.TrimRight(publicURL, "/") + "/api/v1/voicemails/" + v.m.UUID.String() + "/audio",
	}, events.Options{})
}

// ---- Call recordings ----

type recordingSource struct{ r *models.CallRecording }

func (s *recordingSource) mode(db *gorm.DB) string {
	return models.TranscriptionSettingsFor(db, s.r.TenantID).RecordingMode
}
func (s *recordingSource) offErr() error  { return ErrRecordingModeOff }
func (s *recordingSource) audioSecs() int { return s.r.Duration }

func (s *recordingSource) autoOK(db *gorm.DB) bool {
	if s.r.IsConfidential {
		return false
	}
	// A call transcribed live isn't billed for a second pass; someone can
	// still ask for one.
	if _, live := models.LiveTranscriptFor(db, s.r.TenantID, s.r.CallUUID); live {
		return false
	}
	var ext *models.Extension
	if s.r.ExtensionID != nil {
		var e models.Extension
		if db.First(&e, *s.r.ExtensionID).Error == nil {
			ext = &e
		}
	}
	return models.RecordingAutoTranscribe(db, s.r.TenantID, ext)
}

func (s *recordingSource) estimatedSecs() float64 {
	ch := s.r.Channels
	if ch < 1 || ch > 2 {
		ch = 1
	}
	return float64(s.r.Duration * ch)
}

// speakers names the two sides: the recorded channel's party (the caller,
// for the calls the PBX records) on the left, the far end on the right.
func (s *recordingSource) speakers() (string, string) {
	caller, callee := s.r.CallerName, s.r.CalleeName
	if caller == "" {
		caller = s.r.CallerNumber
	}
	if callee == "" {
		callee = s.r.CalleeNumber
	}
	if caller == "" || callee == "" || caller == callee {
		return "Caller", "Called party"
	}
	return caller, callee
}

func (s *recordingSource) tracks() ([]track, error) {
	if s.r.FilePath == "" {
		return nil, ErrNoAudio
	}
	b, err := os.ReadFile(s.r.FilePath)
	if err != nil {
		return nil, ErrNoAudio
	}
	w, err := parseWAV(b)
	if err != nil || w.channels != 2 {
		return fileTrack(s.r.FilePath, float64(s.r.Duration))
	}
	left, right := s.speakers()
	base := strings.TrimSuffix(filepath.Base(s.r.FilePath), filepath.Ext(s.r.FilePath))
	var out []track
	for i, mono := range splitStereo(b, w) {
		if silent(mono) {
			continue
		}
		name, speaker := base+"-left.wav", left
		if i == 1 {
			name, speaker = base+"-right.wav", right
		}
		out = append(out, track{audio: speech.Audio{Name: name, ContentType: "audio/wav", Data: mono},
			speaker: speaker, secs: w.seconds()})
	}
	return out, nil
}

func (s *recordingSource) setStatus(db *gorm.DB, state, errMsg string) {
	db.Model(&models.CallRecording{}).Where("id = ?", s.r.ID).
		Updates(map[string]interface{}{"transcription_status": state, "transcription_error": errMsg})
}

// saveResult replaces the recording's transcript: the old one stays until
// the new one is stored.
func (s *recordingSource) saveResult(db *gorm.DB, job *models.AIJob, profile *models.SpeechProfile, res *speech.Result) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := models.DeleteRecordingTranscripts(tx, s.r.ID); err != nil {
			return err
		}
		segJSON := ""
		if len(res.Segments) > 0 {
			b, _ := json.Marshal(res.Segments)
			segJSON = string(b)
		}
		speakers := map[string]bool{}
		for _, sg := range res.Segments {
			if sg.Speaker != "" {
				speakers[sg.Speaker] = true
			}
		}
		text := strings.TrimSpace(res.Text)
		t := models.Transcription{TenantID: s.r.TenantID, CallRecordingID: s.r.ID, Status: models.AIJobDone,
			FullText: text, FullTextJSON: segJSON, Language: res.Language, WordCount: len(strings.Fields(text)),
			SpeakerCount: len(speakers)}
		if profile != nil {
			t.Provider = models.TranscriptionProvider(profile.Format)
		}
		if job.StartedAt != nil {
			t.ProcessingTimeMs = int(time.Since(*job.StartedAt).Milliseconds())
		}
		if err := tx.Create(&t).Error; err != nil {
			return err
		}
		for _, sg := range res.Segments {
			row := models.TranscriptionSegment{TranscriptionID: t.ID, StartMs: int(sg.Start * 1000), EndMs: int(sg.End * 1000),
				Text: strings.TrimSpace(sg.Text), Speaker: sg.Speaker}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return tx.Model(&models.CallRecording{}).Where("id = ?", s.r.ID).
			Updates(map[string]interface{}{"transcription_status": models.AIJobDone, "transcription_error": ""}).Error
	})
}

// recordingTranscribed is the data of a recording.transcribed event.
type recordingTranscribed struct {
	RecordingID string           `json:"recording_id"`
	CallID      string           `json:"call_id"`
	Direction   string           `json:"direction"`
	From        string           `json:"from"`
	FromName    string           `json:"from_name,omitempty"`
	To          string           `json:"to"`
	ToName      string           `json:"to_name,omitempty"`
	Extension   string           `json:"extension,omitempty"`
	Duration    int              `json:"duration"`
	StartedAt   time.Time        `json:"started_at"`
	Text        string           `json:"text"`
	Language    string           `json:"language,omitempty"`
	Segments    []speech.Segment `json:"segments,omitempty"`
	Trigger     string           `json:"trigger"`
	Provider    string           `json:"provider,omitempty"`
}

func (s *recordingSource) published(db *gorm.DB, _ string, job *models.AIJob, res *speech.Result) {
	ext := ""
	numbers := []string{s.r.CallerNumber, s.r.CalleeNumber}
	if s.r.ExtensionID != nil {
		var e models.Extension
		if db.Select("id", "extension").First(&e, *s.r.ExtensionID).Error == nil {
			ext = e.Extension
		}
	}
	events.Publish(db, s.r.TenantID, events.RecordingTranscribed, recordingTranscribed{
		RecordingID: s.r.UUID.String(), CallID: s.r.CallUUID, Direction: s.r.Direction,
		From: s.r.CallerNumber, FromName: s.r.CallerName, To: s.r.CalleeNumber, ToName: s.r.CalleeName,
		Extension: ext, Duration: s.r.Duration, StartedAt: s.r.StartTime.UTC(),
		Text: strings.TrimSpace(res.Text), Language: res.Language, Segments: res.Segments,
		Trigger: job.Trigger, Provider: profileName(db, job),
	}, events.Options{Numbers: numbers, Internal: s.r.Direction == "local"})
}
