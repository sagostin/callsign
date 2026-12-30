package transcription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fixture struct {
	db  *gorm.DB
	box *models.VoicemailBox
	dir string
	// status is what the stand-in provider answers (200 = the text).
	status atomic.Int32
	calls  atomic.Int32
	srv    *httptest.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.SpeechProfile{}, &models.AIJob{}, &models.VoicemailBox{}, &models.VoicemailMessage{}, &models.Extension{},
		&models.EventSubscription{}, &models.EventOutbox{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	f := &fixture{db: db, dir: t.TempDir()}
	f.box = &models.VoicemailBox{TenantID: 1, Extension: "1003"}
	db.Create(f.box)
	f.status.Store(200)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if st := int(f.status.Load()); st != 200 {
			w.WriteHeader(st)
			w.Write([]byte(`{"error":{"message":"provider says no"}}`))
			return
		}
		w.Write([]byte(`{"text":" Hi, it's John. Call me back. ","language":"en","segments":[{"start":0,"end":2.5,"text":"Hi, it's John."}]}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) moduleOn(t *testing.T) {
	on := true
	if err := models.SetTenantModule(f.db, 1, models.ModuleTranscription, &on); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) provider() *models.SpeechProfile {
	p := &models.SpeechProfile{Name: "Stand-in", Format: models.SpeechFormatOpenAI, BaseURL: f.srv.URL + "/v1",
		APIKeyEncrypted: models.SealSecret("k"), TimeoutSec: 5, MaxFileMB: 25, IsDefault: true, Enabled: true}
	f.db.Create(p)
	return p
}

func (f *fixture) set(t *testing.T, scope models.SettingScope, id uint, key string, v interface{}) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := models.SetSettingValue(f.db, scope, id, models.ModuleTranscription, key, models.SettingSet{Value: raw}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) message(t *testing.T, secs int) *models.VoicemailMessage {
	t.Helper()
	path := filepath.Join(f.dir, fmt.Sprintf("msg%d.wav", time.Now().UnixNano()))
	os.WriteFile(path, []byte("RIFF....WAVE"), 0o600)
	m := &models.VoicemailMessage{TenantID: 1, BoxID: f.box.ID, CallerIDNumber: "+15125559001", Duration: secs,
		FilePath: path, RecordedAt: time.Now(), ChannelUUID: "call-1"}
	f.db.Create(m)
	return m
}

func (f *fixture) reload(m *models.VoicemailMessage) *models.VoicemailMessage {
	var out models.VoicemailMessage
	f.db.First(&out, m.ID)
	return &out
}

// runDue claims and runs every due job, one at a time.
func (f *fixture) runDue(w *Worker) int {
	var due []models.AIJob
	f.db.Where("state = ? AND (next_run_at IS NULL OR next_run_at <= ?)", models.AIJobQueued, w.Now()).Find(&due)
	for i := range due {
		if w.claim(&due[i], w.Now()) {
			w.Run(context.Background(), &due[i])
		}
	}
	return len(due)
}

func auto(id uint) Request {
	return Request{TenantID: 1, SourceType: models.AISourceVoicemail, SourceID: id, Trigger: models.AITriggerAutomatic}
}

func onDemand(id uint) Request {
	r := auto(id)
	r.Trigger = models.AITriggerOnDemand
	return r
}

func TestEnqueueRules(t *testing.T) {
	f := newFixture(t)
	m := f.message(t, 10)

	// Module off (its default): automatic does nothing, a person is told why.
	if j, err := Enqueue(f.db, auto(m.ID)); j != nil || err != nil {
		t.Fatalf("module off, automatic: %v %v", j, err)
	}
	if _, err := Enqueue(f.db, onDemand(m.ID)); !errors.Is(err, ErrModuleOff) {
		t.Fatalf("module off, on demand: %v", err)
	}
	if a := VoicemailAvailability(f.db, 1, 0); a.Available || a.Reason != ErrModuleOff.Error() {
		t.Fatalf("availability: %+v", a)
	}

	// Module on, no provider: the message says why, quietly.
	f.moduleOn(t)
	if j, err := Enqueue(f.db, auto(m.ID)); j != nil || err != nil {
		t.Fatalf("no provider, automatic: %v %v", j, err)
	}
	if got := f.reload(m); got.TranscriptionStatus != models.AIJobSkipped || got.TranscriptionError != ErrNoProvider.Error() {
		t.Fatalf("no provider: %+v", got)
	}
	if _, err := Enqueue(f.db, onDemand(m.ID)); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("no provider, on demand: %v", err)
	}

	p := f.provider()
	if a := VoicemailAvailability(f.db, 1, 0); !a.Available || a.Mode != models.TranscribeAutomatic || a.Provider != "Stand-in" {
		t.Fatalf("availability: %+v", a)
	}
	j, err := Enqueue(f.db, auto(m.ID))
	if err != nil || j == nil || j.State != models.AIJobQueued || *j.ProfileID != p.ID || j.Trigger != models.AITriggerAutomatic {
		t.Fatalf("automatic: %+v %v", j, err)
	}
	if got := f.reload(m); got.TranscriptionStatus != models.AIJobQueued || got.TranscriptionError != "" {
		t.Fatalf("queued: %+v", got)
	}
	// Asking again joins the waiting job.
	if j2, _ := Enqueue(f.db, onDemand(m.ID)); j2 == nil || j2.ID != j.ID {
		t.Fatalf("not joined: %+v", j2)
	}

	// On demand only: messages aren't sent by themselves, but a person can ask.
	f.set(t, models.SettingScopeTenant, 1, models.SetTRVoicemailMode, models.TranscribeOnDemand)
	m2 := f.message(t, 10)
	if j, err := Enqueue(f.db, auto(m2.ID)); j != nil || err != nil {
		t.Fatalf("on-demand mode, automatic: %v %v", j, err)
	}
	if j, err := Enqueue(f.db, onDemand(m2.ID)); err != nil || j.Trigger != models.AITriggerOnDemand {
		t.Fatalf("on-demand mode, asked: %+v %v", j, err)
	}

	// Off: nobody can.
	f.set(t, models.SettingScopeTenant, 1, models.SetTRVoicemailMode, models.TranscribeOff)
	if _, err := Enqueue(f.db, onDemand(f.message(t, 10).ID)); !errors.Is(err, ErrModeOff) {
		t.Fatalf("mode off: %v", err)
	}
	f.set(t, models.SettingScopeTenant, 1, models.SetTRVoicemailMode, nil)

	// Too short: skipped, or refused when asked.
	short := f.message(t, 0)
	if j, _ := Enqueue(f.db, auto(short.ID)); j == nil || j.State != models.AIJobSkipped || j.Error != ErrTooShort.Error() {
		t.Fatalf("short, automatic: %+v", j)
	}
	if _, err := Enqueue(f.db, onDemand(f.message(t, 0).ID)); err == nil || err.Error() != ErrTooShort.Error() {
		t.Fatalf("short, on demand: %v", err)
	}

	// A deleted message.
	if _, err := Enqueue(f.db, onDemand(99999)); err == nil {
		t.Fatal("no error for a missing message")
	}
}

func TestQuota(t *testing.T) {
	f := newFixture(t)
	f.moduleOn(t)
	f.provider()
	// The system gives each tenant 1 minute a month; 50 s are used.
	f.set(t, models.SettingScopeSystem, 0, models.SetTRMinutesPerMonth, 1)
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: models.AISourceVoicemail, SourceID: 1,
		State: models.AIJobDone, BilledSec: 50})
	// A job from last month doesn't count.
	old := &models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: models.AISourceVoicemail, SourceID: 2,
		State: models.AIJobDone, BilledSec: 600}
	f.db.Create(old)
	f.db.Model(old).UpdateColumn("created_at", time.Now().AddDate(0, -2, 0))

	if j, err := Enqueue(f.db, onDemand(f.message(t, 9).ID)); err != nil || j.State != models.AIJobQueued {
		t.Fatalf("within the minutes: %+v %v", j, err)
	}
	f.db.Model(&models.AIJob{}).Where("state = ?", models.AIJobQueued).Updates(map[string]interface{}{"state": models.AIJobDone, "billed_sec": 9})
	if _, err := Enqueue(f.db, onDemand(f.message(t, 5).ID)); err == nil || err.Error() != ErrQuota.Error() {
		t.Fatalf("over, on demand: %v", err)
	}
	if j, _ := Enqueue(f.db, auto(f.message(t, 5).ID)); j == nil || j.State != models.AIJobSkipped || j.Error != ErrQuota.Error() {
		t.Fatalf("over, automatic: %+v", j)
	}
	if used := MinutesUsed(f.db, 1, time.Now()); used < 0.98 || used > 0.99 {
		t.Fatalf("used %v minutes", used)
	}
	// The tenant can't raise its own limit.
	raw, _ := json.Marshal(100)
	if err := models.SetSettingValue(f.db, models.SettingScopeTenant, 1, models.ModuleTranscription, models.SetTRMinutesPerMonth,
		models.SettingSet{Value: raw}); err == nil {
		t.Fatal("a tenant set its own minutes")
	}
}

func TestWorker(t *testing.T) {
	f := newFixture(t)
	f.moduleOn(t)
	f.provider()
	f.db.Create(&models.EventSubscription{TenantID: 1, ConnectorID: 1, Events: []string{"voicemail.*"}, Enabled: true})
	now := time.Now().Add(time.Second) // jobs are due when made
	w := NewWorker(f.db, "https://pbx.example.com")
	w.Now = func() time.Time { return now }

	m := f.message(t, 12)
	Enqueue(f.db, auto(m.ID))
	if n := f.runDue(w); n != 1 {
		t.Fatalf("ran %d", n)
	}
	got := f.reload(m)
	if got.TranscriptionStatus != models.AIJobDone || got.Transcription != "Hi, it's John. Call me back." ||
		got.TranscriptionLanguage != "en" || got.TranscribedAt == nil || !strings.Contains(got.TranscriptionSegments, "Hi, it's John.") {
		t.Fatalf("done: %+v", got)
	}
	var job models.AIJob
	f.db.First(&job)
	if job.State != models.AIJobDone || job.BilledSec != 12 || job.Attempts != 1 || job.FinishedAt == nil {
		t.Fatalf("job: %+v", job)
	}
	var row models.EventOutbox
	f.db.Where("type = ?", "voicemail.transcribed").First(&row)
	var env struct {
		Data voicemailTranscribed
	}
	json.Unmarshal([]byte(row.Envelope), &env)
	if d := env.Data; d.MessageID != m.UUID.String() || d.Text != "Hi, it's John. Call me back." || d.Mailbox != "1003" ||
		d.Trigger != models.AITriggerAutomatic || d.Provider != "Stand-in" || len(d.Segments) != 1 ||
		d.AudioURL != "https://pbx.example.com/api/v1/voicemails/"+m.UUID.String()+"/audio" {
		t.Fatalf("event: %+v", env)
	}
	if b := models.TranscriptEmailBlock(got); b != "Transcript (automatic):\nHi, it's John. Call me back.\n\n" {
		t.Fatalf("email block %q", b)
	}

	// The provider is down: retried after a wait, then failed.
	f.status.Store(503)
	m2 := f.message(t, 12)
	Enqueue(f.db, auto(m2.ID))
	f.runDue(w)
	got = f.reload(m2)
	if got.TranscriptionStatus != models.AIJobQueued || !strings.Contains(got.TranscriptionError, "503") {
		t.Fatalf("retry: %+v", got)
	}
	if f.runDue(w) != 0 {
		t.Fatal("ran before its retry time")
	}
	for i := 0; i < 3; i++ {
		now = now.Add(time.Hour)
		f.runDue(w)
	}
	got = f.reload(m2)
	job = models.AIJob{}
	f.db.Where("source_id = ?", m2.ID).First(&job)
	if got.TranscriptionStatus != models.AIJobFailed || job.State != models.AIJobFailed || job.Attempts != 4 || job.BilledSec != 0 {
		t.Fatalf("failed: %+v %+v", got, job)
	}

	// A wrong key fails at once.
	f.status.Store(401)
	m3 := f.message(t, 12)
	Enqueue(f.db, onDemand(m3.ID))
	f.runDue(w)
	if got := f.reload(m3); got.TranscriptionStatus != models.AIJobFailed || !strings.Contains(got.TranscriptionError, "provider says no") {
		t.Fatalf("401: %+v", got)
	}

	// The audio has gone, or the message has.
	f.status.Store(200)
	m4 := f.message(t, 12)
	Enqueue(f.db, auto(m4.ID))
	os.Remove(m4.FilePath)
	m5 := f.message(t, 12)
	Enqueue(f.db, auto(m5.ID))
	f.db.Delete(&models.VoicemailMessage{}, m5.ID)
	calls := f.calls.Load()
	f.runDue(w)
	if got := f.reload(m4); got.TranscriptionStatus != models.AIJobSkipped || got.TranscriptionError != ErrNoAudio.Error() {
		t.Fatalf("no audio: %+v", got)
	}
	job = models.AIJob{}
	f.db.Where("source_id = ?", m5.ID).First(&job)
	if job.State != models.AIJobSkipped || job.Error != errGone.Error() || f.calls.Load() != calls {
		t.Fatalf("deleted: %+v", job)
	}

	// A node died mid-job: the job is queued again.
	m6 := f.message(t, 12)
	j, _ := Enqueue(f.db, auto(m6.ID))
	w.claim(j, now)
	now = now.Add(time.Hour)
	w.Tick(context.Background())
	for w.running.Load() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := f.reload(m6); got.TranscriptionStatus != models.AIJobDone {
		t.Fatalf("reclaimed: %+v", got)
	}
}

func TestWaitVoicemail(t *testing.T) {
	f := newFixture(t)
	m := f.message(t, 5)
	f.db.Model(m).Update("transcription_status", models.AIJobQueued)
	go func() {
		time.Sleep(200 * time.Millisecond)
		f.db.Model(&models.VoicemailMessage{}).Where("id = ?", m.ID).
			Updates(map[string]interface{}{"transcription_status": models.AIJobDone, "transcription": "hello"})
	}()
	start := time.Now()
	got := WaitVoicemail(f.db, m.ID, 5*time.Second)
	if got == nil || got.Transcription != "hello" || time.Since(start) > 3*time.Second {
		t.Fatalf("wait: %+v after %v", got, time.Since(start))
	}
	// Never finishing: it gives up at the deadline.
	m2 := f.message(t, 5)
	f.db.Model(m2).Update("transcription_status", models.AIJobRunning)
	start = time.Now()
	if got := WaitVoicemail(f.db, m2.ID, 700*time.Millisecond); got == nil || got.TranscriptionStatus != models.AIJobRunning ||
		time.Since(start) < 600*time.Millisecond {
		t.Fatalf("deadline: %+v", got)
	}
	if b := models.TranscriptEmailBlock(f.reload(m2)); b != "" {
		t.Fatalf("block for an unfinished transcript: %q", b)
	}
}
