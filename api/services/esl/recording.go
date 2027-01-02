package esl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Recording on demand: someone asks for a call to be recorded while it's
// going on, with the code pressed during a call, the softphone's button or
// the API. The recording belongs to the leg that asked. It ends when that leg
// stops it or leaves the call, so a call transferred away isn't recorded for
// someone who is no longer on it. Stopping never touches an automatic
// recording.

var (
	ErrRecordingOff    = errors.New("Call recording is turned off for this tenant")
	ErrRecordingFull   = errors.New("Recording storage is full, so new recordings can't start")
	ErrAlreadyRecorded = errors.New("This call is already being recorded")
	ErrNotRecordable   = errors.New("There's no answered call to record")
)

const (
	RecordingStartedPrompt = "ivr/ivr-recording_started.wav"
	RecordingStoppedPrompt = "ivr/ivr-recording_stopped.wav"
)

// LegInfo is a live leg's variables, as "uuid_dump <leg> json" gives them.
type LegInfo map[string]string

// GetLegInfo reads a live leg; nil when there's no such leg.
func GetLegInfo(m apiCaller, leg string) LegInfo {
	if leg == "" || CheckCommand(leg) != nil || strings.ContainsAny(leg, " \t") {
		return nil
	}
	out, err := m.API("uuid_dump " + leg + " json")
	if err != nil {
		return nil
	}
	var raw map[string]interface{}
	if json.Unmarshal([]byte(out), &raw) != nil {
		return nil
	}
	info := LegInfo{}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			info[k] = s
		}
	}
	if info["Unique-ID"] == "" {
		return nil
	}
	return info
}

func (i LegInfo) v(name string) string { return i["variable_"+name] }

// Peer is the leg this one is talking to, "" when it's on its own.
func (i LegInfo) Peer() string {
	if p := i.v("bridge_uuid"); p != "" {
		return p
	}
	return i.v("signal_bond")
}

// CallUUID is the call this leg is part of: the one its call record is for. A
// queue rings its agent as a call of its own, which goes with the caller's.
func (i LegInfo) CallUUID() string {
	if member := i.v("cc_member_session_uuid"); member != "" && i.v("cc_side") == "agent" {
		return member
	}
	if call := i["Channel-Call-UUID"]; call != "" {
		return call
	}
	return i["Unique-ID"]
}

// Extension is the tenant's extension this leg is, "" when it's someone
// outside.
func (i LegInfo) Extension() string {
	if ext, _, _ := strings.Cut(i.v(models.InCallExtVar), "@"); ext != "" {
		return ext
	}
	if v := i.v("linked_extension"); v != "" {
		return v
	}
	if v := i.v("user_name"); v != "" && v == i.v("sip_from_user") {
		return v
	}
	// Once connected, the caller's leg also has who it called here.
	if i["Call-Direction"] == "outbound" {
		return i.v("dialed_user")
	}
	return ""
}

// recordingOf describes the recording of leg: whose call, between whom, and
// whether leg is the side that was called.
func recordingOf(db *gorm.DB, tenantID uint, leg string, info, peer LegInfo) (rec *models.CallRecording, called bool) {
	rec = &models.CallRecording{TenantID: tenantID, LegUUID: leg, CallUUID: info.CallUUID(), Trigger: models.RecordingOnDemand, InProgress: true}
	ext := info.Extension()
	agent := info.v("cc_side") == "agent"
	called = agent || rec.CallUUID != leg
	from, fromName := info["Caller-Caller-ID-Number"], info["Caller-Caller-ID-Name"]
	if called {
		rec.CallerNumber, rec.CallerName, rec.CalleeNumber = from, fromName, ext
		if ext == "" {
			rec.CalleeNumber = info["Caller-Destination-Number"]
		}
	} else {
		rec.CallerNumber, rec.CallerName, rec.CalleeNumber = from, fromName, info["Caller-Destination-Number"]
		if ext != "" {
			rec.CallerNumber = ext
		}
		if p := peer.Extension(); p != "" {
			rec.CalleeNumber = p
		}
	}
	if rec.CallerName == rec.CallerNumber || rec.CallerName == from {
		rec.CallerName = ""
	}
	rec.Direction = "local"
	for _, i := range []LegInfo{info, peer} {
		if d := i.v("call_direction"); d == "inbound" || d == "outbound" {
			rec.Direction = d
			break
		}
		if i.v("callsign_route") != "" {
			rec.Direction = "outbound"
		}
	}
	for _, n := range []string{ext, peer.Extension()} {
		var e models.Extension
		if n != "" && db.Select("id").Where("tenant_id = ? AND extension = ?", tenantID, n).First(&e).Error == nil {
			rec.ExtensionID = &e.ID
			break
		}
	}
	return rec, called
}

// StartRecording records the call leg is on, for leg. Asking again while it's
// being recorded returns the recording there is.
func StartRecording(db *gorm.DB, m apiCaller, tenantID uint, domain, leg string) (*models.CallRecording, error) {
	if !models.ModuleEnabled(db, tenantID, models.ModuleRecording) {
		return nil, ErrRecordingOff
	}
	info := GetLegInfo(m, leg)
	if info == nil || info["Answer-State"] != "answered" {
		return nil, ErrNotRecordable
	}
	var going models.CallRecording
	if db.Where("tenant_id = ? AND leg_uuid = ? AND in_progress = ?", tenantID, leg, true).First(&going).Error == nil {
		return &going, nil
	}
	if models.RecordingStorageFull(db, tenantID) {
		return nil, ErrRecordingFull
	}
	peer := GetLegInfo(m, info.Peer())
	// Automatic recording sets record_path on the caller's leg.
	if info.v("record_path") != "" || peer.v("record_path") != "" {
		return nil, ErrAlreadyRecorded
	}

	now := time.Now()
	rec, called := recordingOf(db, tenantID, leg, info, peer)
	rec.StartTime = now
	rec.FilePath = models.CallRecordingPath(domain, fmt.Sprintf("%s_%d", leg, now.UnixMilli()), now)
	rec.FileName = filepath.Base(rec.FilePath)
	rec.FileFormat, rec.SampleRate, rec.Channels, rec.StorageType = "wav", 8000, 2, "local"
	rec.RetentionDays = models.RecordingRetentionDays(db, tenantID)
	rec.ExpiresAt = now.AddDate(0, 0, rec.RetentionDays)
	// Stored first: a recording nobody could find must never be running.
	if err := db.Create(rec).Error; err != nil {
		return nil, err
	}
	// The caller goes on the left, as in automatic recordings, which
	// transcripts go by. Left is otherwise the leg being recorded.
	m.API("uuid_setvar " + leg + " RECORD_STEREO true")
	m.API(fmt.Sprintf("uuid_setvar %s RECORD_STEREO_SWAP %t", leg, called))
	out, err := m.API(fmt.Sprintf("uuid_record %s start %s", leg, rec.FilePath))
	if err == nil && !strings.HasPrefix(strings.TrimSpace(out), "+OK") {
		err = errors.New("FreeSWITCH: " + strings.TrimSpace(out))
	}
	if err != nil {
		db.Unscoped().Delete(rec)
		return nil, err
	}
	who := info.Extension()
	models.LogCallStep(db, tenantID, rec.CallUUID, models.StepRecording, "Recording started", who)
	log.WithFields(log.Fields{"leg": leg, "call": rec.CallUUID, "ext": who}).Info("Recording on demand: started")
	return rec, nil
}

// StopRecording ends the recordings leg asked for and returns how many there
// were.
func StopRecording(db *gorm.DB, m apiCaller, tenantID uint, leg string) (int, error) {
	var recs []models.CallRecording
	if err := db.Where("tenant_id = ? AND leg_uuid = ? AND in_progress = ?", tenantID, leg, true).Find(&recs).Error; err != nil {
		return 0, err
	}
	for i := range recs {
		out, err := m.API(fmt.Sprintf("uuid_record %s stop %s", leg, recs[i].FilePath))
		if err != nil {
			return i, err
		}
		if s := strings.TrimSpace(out); strings.HasPrefix(s, "-ERR") {
			// Not running any more: whatever ended it, it's over.
			log.WithFields(log.Fields{"leg": leg, "reply": s}).Info("Recording on demand: was already over")
		}
		FinishRecording(db, leg, recs[i].FilePath, time.Now())
		models.LogCallStep(db, tenantID, recs[i].CallUUID, models.StepRecording, "Recording stopped", "")
	}
	return len(recs), nil
}

// FinishRecording closes the row of a recording on demand that has ended, once.
func FinishRecording(db *gorm.DB, leg, path string, at time.Time) {
	var rec models.CallRecording
	if leg == "" || path == "" || db.Where("leg_uuid = ? AND file_path = ? AND in_progress = ?", leg, path, true).Limit(1).Find(&rec).RowsAffected == 0 {
		return
	}
	up := map[string]interface{}{"in_progress": false, "end_time": at, "duration": seconds(at.Sub(rec.StartTime))}
	if fi, err := os.Stat(path); err == nil {
		up["file_size"] = fi.Size()
	}
	if err := db.Model(&models.CallRecording{}).Where("id = ? AND in_progress = ?", rec.ID, true).Updates(up).Error; err != nil {
		log.WithError(err).WithField("recording", rec.ID).Warn("Recording on demand: couldn't store its end")
	}
}

// startRecordingEvents finishes recordings when FreeSWITCH says they ended,
// whatever ended them: a hangup, a transfer or a stop.
func (m *Manager) startRecordingEvents() {
	m.Processor.On("RECORD_STOP", func(ev *eventsocket.Event, _ *CallSession) {
		// Not the event's own time: the start was taken from this clock, and
		// FreeSWITCH's can be off from it.
		go FinishRecording(m.DB, ev.Get("Unique-Id"), ev.Get("Record-File-Path"), time.Now())
	})
}

// AnnounceRecording tells the person on leg that recording started or
// stopped, and the other side too when the tenant wants that.
func AnnounceRecording(db *gorm.DB, m apiCaller, tenantID uint, leg string, started bool) {
	sound := RecordingStoppedPrompt
	if started {
		sound = RecordingStartedPrompt
	}
	info := GetLegInfo(m, leg)
	sound = models.PromptFile(tenantID, models.ExtensionLanguage(db, tenantID, info.Extension()), sound)
	m.API(fmt.Sprintf("uuid_broadcast %s %s aleg", leg, sound))
	AnnounceRecordingTo(db, m, tenantID, info.Peer(), started)
}

// AnnounceRecordingTo tells the other side only, when the tenant wants that.
func AnnounceRecordingTo(db *gorm.DB, m apiCaller, tenantID uint, peer string, started bool) {
	if peer == "" || !models.AnnounceRecordings(db, tenantID) {
		return
	}
	sound := RecordingStoppedPrompt
	if started {
		sound = RecordingStartedPrompt
	}
	if out, err := m.API(fmt.Sprintf("uuid_broadcast %s %s aleg", peer, sound)); err != nil || strings.HasPrefix(out, "-ERR") {
		log.WithFields(log.Fields{"leg": peer, "reply": strings.TrimSpace(out)}).Warn("Recording on demand: couldn't tell the other side")
	}
}
