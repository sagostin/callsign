package transcription

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
)

// stereoWAV makes a 16-bit stereo PCM file of secs seconds; a side with
// voice true carries a tone, the other silence.
func stereoWAV(t *testing.T, secs float64, left, right bool) []byte {
	t.Helper()
	const rate = 8000
	frames := int(secs * rate)
	var buf bytes.Buffer
	writeWAVHeader(&buf, 2, rate, frames*4)
	for i := 0; i < frames; i++ {
		v := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/rate))
		l, r := int16(0), int16(0)
		if left {
			l = v
		}
		if right {
			r = v
		}
		binary.Write(&buf, binary.LittleEndian, l)
		binary.Write(&buf, binary.LittleEndian, r)
	}
	return buf.Bytes()
}

func TestWAV(t *testing.T) {
	b := stereoWAV(t, 2.5, true, false)
	w, err := parseWAV(b)
	if err != nil || w.channels != 2 || w.sampleRate != 8000 {
		t.Fatalf("parse: %+v %v", w, err)
	}
	if math.Abs(w.seconds()-2.5) > 0.001 {
		t.Errorf("seconds %v", w.seconds())
	}
	sides := splitStereo(b, w)
	for i, side := range sides {
		m, err := parseWAV(side)
		if err != nil || m.channels != 1 || math.Abs(m.seconds()-2.5) > 0.001 {
			t.Fatalf("side %d: %+v %v", i, m, err)
		}
	}
	if silent(sides[0]) || !silent(sides[1]) {
		t.Error("the left side has the tone, the right is silent")
	}
	// A header that claims more data than the file has (still being
	// written) uses what is there.
	cut := b[:len(b)-1001]
	if w, err := parseWAV(cut); err != nil || w.dataLen%4 != 0 || w.seconds() >= 2.5 {
		t.Errorf("cut file: %+v %v", w, err)
	}
	if _, err := parseWAV([]byte("ID3 mp3 data")); err != errNotPCM {
		t.Error("not a WAV")
	}
}

// recordingFixture adds call recordings, and a provider that answers per
// side, to the voicemail fixture.
type recordingFixture struct {
	*fixture
	mu    sync.Mutex
	names []string
	fail  bool
}

func newRecordingFixture(t *testing.T) *recordingFixture {
	f := &recordingFixture{fixture: newFixture(t)}
	if err := f.db.AutoMigrate(&models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, hdr, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		io.Copy(io.Discard, file)
		f.mu.Lock()
		f.names = append(f.names, hdr.Filename)
		fail := f.fail
		f.mu.Unlock()
		if fail {
			w.WriteHeader(503)
			return
		}
		switch {
		case strings.HasSuffix(hdr.Filename, "-left.wav"):
			w.Write([]byte(`{"text":"Hello, accounts please. My invoice is wrong.","language":"en","segments":[{"start":0.2,"end":1.5,"text":"Hello, accounts please."},{"start":4.0,"end":5.5,"text":"My invoice is wrong."}]}`))
		case strings.HasSuffix(hdr.Filename, "-right.wav"):
			w.Write([]byte(`{"text":"Accounts, Dana speaking.","language":"en","segments":[{"start":1.8,"end":3.2,"text":"Accounts, Dana speaking."}]}`))
		default:
			w.Write([]byte(`{"text":"Mixed audio.","language":"en"}`))
		}
	}))
	t.Cleanup(srv.Close)
	f.db.Create(&models.SpeechProfile{Name: "Per side", Format: models.SpeechFormatOpenAI, BaseURL: srv.URL + "/v1",
		APIKeyEncrypted: models.SealSecret("k"), TimeoutSec: 5, MaxFileMB: 25, IsDefault: true, Enabled: true})
	return f
}

func (f *recordingFixture) recording(t *testing.T, audio []byte, ext *uint) *models.CallRecording {
	t.Helper()
	path := filepath.Join(f.dir, "call.wav")
	if err := os.WriteFile(path, audio, 0o600); err != nil {
		t.Fatal(err)
	}
	r := &models.CallRecording{TenantID: 1, CallUUID: "call-9", Direction: "inbound", CallerNumber: "+15125550100",
		CallerName: "Sam Lee", CalleeNumber: "1003", CalleeName: "Dana", ExtensionID: ext, Duration: 6,
		FilePath: path, FileFormat: "wav", Channels: 2, StartTime: time.Now()}
	f.db.Create(r)
	return r
}

func (f *recordingFixture) reloadRec(r *models.CallRecording) *models.CallRecording {
	var out models.CallRecording
	f.db.First(&out, r.ID)
	return &out
}

func TestRecordingEnqueueRules(t *testing.T) {
	f := newRecordingFixture(t)
	f.moduleOn(t)
	ext := models.Extension{TenantID: 1, Extension: "1003"}
	f.db.Create(&ext)
	rec := f.recording(t, stereoWAV(t, 6, true, true), &ext.ID)
	auto := Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerAutomatic}
	asked := Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerOnDemand}
	clearJobs := func() { f.db.Where("1 = 1").Delete(&models.AIJob{}) }

	// The default is on demand: nothing automatic, the button works.
	if j, err := Enqueue(f.db, auto); j != nil || err != nil {
		t.Fatalf("automatic with on_demand: %v %v", j, err)
	}
	if j, err := Enqueue(f.db, asked); j == nil || err != nil || j.State != models.AIJobQueued {
		t.Fatalf("on demand: %v %v", j, err)
	} else if j.SourceType != models.AISourceRecording {
		t.Error(j.SourceType)
	}
	if s := f.reloadRec(rec).TranscriptionStatus; s != models.AIJobQueued {
		t.Errorf("recording status %q", s)
	}
	clearJobs()

	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingMode, models.TranscribeAutomatic)
	if j, _ := Enqueue(f.db, auto); j == nil {
		t.Fatal("automatic, every recording")
	}
	clearJobs()

	// Only chosen extensions: the tenant's switch off, the extension's on.
	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingAuto, false)
	if j, _ := Enqueue(f.db, auto); j != nil {
		t.Fatal("left out by the tenant's switch")
	}
	on := true
	f.db.Model(&ext).Update("transcribe_recordings", &on)
	if j, _ := Enqueue(f.db, auto); j == nil {
		t.Fatal("the extension's own switch takes it")
	}
	clearJobs()
	// A call with no extension of ours follows the tenant.
	noExt := f.recording(t, stereoWAV(t, 6, true, true), nil)
	if j, _ := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: noExt.ID,
		Trigger: models.AITriggerAutomatic}); j != nil {
		t.Fatal("no extension, tenant switch off")
	}

	// Confidential recordings are never automatic; on demand still works
	// (the handler checks it's an admin asking).
	f.db.Model(rec).Update("is_confidential", true)
	if j, _ := Enqueue(f.db, auto); j != nil {
		t.Fatal("confidential, automatic")
	}
	if j, err := Enqueue(f.db, asked); j == nil || err != nil {
		t.Fatalf("confidential, on demand: %v", err)
	}
	clearJobs()

	// Off refuses the button with the recording message.
	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingMode, models.TranscribeOff)
	if _, err := Enqueue(f.db, asked); err != ErrRecordingModeOff {
		t.Fatalf("off: %v", err)
	}

	// Quota counts both sides: 6 s of stereo is 12 s.
	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingMode, models.TranscribeOnDemand)
	f.set(t, models.SettingScopeSystem, 0, models.SetTRMinutesPerMonth, 1)
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: models.AISourceVoicemail, SourceID: 99,
		State: models.AIJobDone, BilledSec: 50})
	if _, err := Enqueue(f.db, asked); err != ErrQuota {
		t.Fatalf("50 s used + 12 s > 60 s: %v", err)
	}
}

func TestRecordingTranscribe(t *testing.T) {
	f := newRecordingFixture(t)
	f.moduleOn(t)
	f.db.Create(&models.EventSubscription{TenantID: 1, Name: "all", Enabled: true, Events: []string{"recording.*"}})
	rec := f.recording(t, stereoWAV(t, 6, true, true), nil)
	w := NewWorker(f.db, "https://pbx.test")
	w.Now = func() time.Time { return time.Now().Add(time.Second) }

	job, err := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerOnDemand})
	if err != nil {
		t.Fatal(err)
	}
	if n := f.runDue(w); n != 1 {
		t.Fatalf("ran %d", n)
	}
	if len(f.names) != 2 {
		t.Fatalf("both sides sent separately: %v", f.names)
	}
	got := f.reloadRec(rec)
	if got.TranscriptionStatus != models.AIJobDone || got.TranscriptionError != "" {
		t.Fatalf("status %q %q", got.TranscriptionStatus, got.TranscriptionError)
	}
	var tr models.Transcription
	if err := f.db.Preload("Segments").Where("call_recording_id = ?", rec.ID).First(&tr).Error; err != nil {
		t.Fatal(err)
	}
	want := "Sam Lee: Hello, accounts please.\nDana: Accounts, Dana speaking.\nSam Lee: My invoice is wrong."
	if tr.FullText != want {
		t.Errorf("text:\n%s\nwant:\n%s", tr.FullText, want)
	}
	if len(tr.Segments) != 3 || tr.Segments[1].Speaker != "Dana" || tr.Segments[1].StartMs != 1800 || tr.SpeakerCount != 2 {
		t.Errorf("segments %+v", tr.Segments)
	}
	if tr.Language != "en" || tr.Provider != models.TranscriptionProvider(models.SpeechFormatOpenAI) {
		t.Errorf("language %q provider %q", tr.Language, tr.Provider)
	}
	f.db.First(job, job.ID)
	if job.BilledSec < 11.9 || job.BilledSec > 12.1 {
		t.Errorf("billed %v, want both sides (12 s)", job.BilledSec)
	}
	var ev models.EventOutbox
	if err := f.db.Where("type = ?", "recording.transcribed").First(&ev).Error; err != nil {
		t.Fatal("no recording.transcribed event")
	}
	var env struct {
		Data recordingTranscribed `json:"data"`
	}
	json.Unmarshal([]byte(ev.Envelope), &env)
	if env.Data.RecordingID != rec.UUID.String() || env.Data.Text != want || len(env.Data.Segments) != 3 ||
		env.Data.Trigger != models.AITriggerOnDemand || env.Data.Provider != "Per side" {
		t.Errorf("event %+v", env.Data)
	}

	// A re-run that fails keeps the transcript it had.
	f.mu.Lock()
	f.fail, f.names = true, nil
	f.mu.Unlock()
	job2, _ := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerOnDemand})
	f.db.Model(job2).Update("attempts", len(retryAfter))
	f.runDue(w)
	if s := f.reloadRec(rec).TranscriptionStatus; s != models.AIJobFailed {
		t.Fatalf("status after failed re-run %q", s)
	}
	var count int64
	f.db.Model(&models.Transcription{}).Where("call_recording_id = ?", rec.ID).Count(&count)
	if count != 1 {
		t.Fatalf("transcripts %d", count)
	}

	// A re-run that works replaces it, segments and all.
	f.mu.Lock()
	f.fail = false
	f.mu.Unlock()
	Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerOnDemand})
	f.runDue(w)
	f.db.Model(&models.Transcription{}).Where("call_recording_id = ?", rec.ID).Count(&count)
	var segs int64
	f.db.Model(&models.TranscriptionSegment{}).Count(&segs)
	if count != 1 || segs != 3 {
		t.Fatalf("after re-run: %d transcripts, %d segments", count, segs)
	}
}

func TestRecordingOneSide(t *testing.T) {
	f := newRecordingFixture(t)
	f.moduleOn(t)
	w := NewWorker(f.db, "")
	w.Now = func() time.Time { return time.Now().Add(time.Second) }

	// Only the caller spoke (a message left on hold, say): one side is
	// sent and billed.
	rec := f.recording(t, stereoWAV(t, 4, true, false), nil)
	job, _ := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID, Trigger: models.AITriggerOnDemand})
	f.runDue(w)
	if len(f.names) != 1 || !strings.HasSuffix(f.names[0], "-left.wav") {
		t.Fatalf("sent %v", f.names)
	}
	f.db.First(job, job.ID)
	if job.State != models.AIJobDone || job.BilledSec > 4.1 {
		t.Errorf("job %s billed %v", job.State, job.BilledSec)
	}
	var tr models.Transcription
	f.db.Where("call_recording_id = ?", rec.ID).First(&tr)
	if !strings.HasPrefix(tr.FullText, "Sam Lee: Hello") {
		t.Errorf("text %q", tr.FullText)
	}

	// Silence on both sides: nothing is sent.
	f.names = nil
	quiet := f.recording(t, stereoWAV(t, 4, false, false), nil)
	job, _ = Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: quiet.ID, Trigger: models.AITriggerOnDemand})
	f.runDue(w)
	f.db.First(job, job.ID)
	if len(f.names) != 0 || job.State != models.AIJobSkipped || job.Error != ErrNoSpeech.Error() || job.BilledSec != 0 {
		t.Errorf("silent call: sent %v, job %s %q billed %v", f.names, job.State, job.Error, job.BilledSec)
	}

	// A file that isn't PCM WAV goes as it is, as one track.
	f.names = nil
	other := f.recording(t, []byte("ID3 some mp3"), nil)
	Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: other.ID, Trigger: models.AITriggerOnDemand})
	f.runDue(w)
	if len(f.names) != 1 || f.names[0] != "call.wav" {
		t.Errorf("sent %v", f.names)
	}
	if s := f.reloadRec(other).TranscriptionStatus; s != models.AIJobDone {
		t.Errorf("mixed track status %q", s)
	}

	// Deleted before its job ran.
	gone := f.recording(t, stereoWAV(t, 4, true, true), nil)
	job, _ = Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: gone.ID, Trigger: models.AITriggerOnDemand})
	f.db.Delete(gone)
	f.runDue(w)
	f.db.First(job, job.ID)
	if job.State != models.AIJobSkipped || job.Error != errRecordingGone.Error() {
		t.Errorf("deleted: %s %q", job.State, job.Error)
	}
}
