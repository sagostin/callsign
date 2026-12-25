package transcription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/livemedia"
	"callsign/services/speech"
)

// tone is secs of a 300 Hz tone in syllables: 40 ms of near silence every
// 300 ms, as speech has (speech, as far as the detector knows).
func tone(secs float64, amp float64) []int16 {
	n := int(secs * vadRate)
	out := make([]int16, n)
	syllable, gap := vadRate*3/10, vadRate*4/100
	for i := range out {
		if i%syllable >= syllable-gap {
			continue
		}
		out[i] = int16(amp * math.Sin(2*math.Pi*300*float64(i)/vadRate))
	}
	return out
}

func quiet(secs float64, amp int16) []int16 {
	out := make([]int16, int(secs*vadRate))
	for i := range out { // a little noise
		if i%2 == 0 {
			out[i] = amp
		} else {
			out[i] = -amp
		}
	}
	return out
}

func cutAll(chunks ...[]int16) []utterance {
	var got []utterance
	v := newVAD(func(u utterance) { got = append(got, u) })
	for _, c := range chunks {
		for len(c) > 0 { // in uneven pieces, as frames arrive
			n := 517
			if n > len(c) {
				n = len(c)
			}
			v.write(c[:n])
			c = c[n:]
		}
	}
	v.flush()
	return got
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.05 }

func TestVADCutsAtPauses(t *testing.T) {
	got := cutAll(quiet(1, 50), tone(1.2, 3000), quiet(1, 50), tone(0.1, 3000), quiet(1, 50), tone(2, 3000))
	if len(got) != 2 {
		t.Fatalf("%d utterances, want 2 (the 100 ms click dropped): %+v", len(got), got)
	}
	// 200 ms kept before the speech, 200 ms of the pause after it.
	if !near(got[0].start, 0.8) || !near(got[0].end, 2.4) {
		t.Errorf("first utterance %.2f-%.2f, want 0.80-2.40", got[0].start, got[0].end)
	}
	// The last one ends with the stream.
	if !near(got[1].start, 4.1) || !near(got[1].end, 6.3) {
		t.Errorf("last utterance %.2f-%.2f, want 4.10-6.30", got[1].start, got[1].end)
	}
}

func TestVADLengthLimitAndQuiet(t *testing.T) {
	got := cutAll(tone(20, 3000))
	if len(got) != 2 || !near(got[0].secs(), 15) || !near(got[1].start, 15) {
		t.Fatalf("20 s of speech: %d utterances, first %.2f s", len(got), got[0].secs())
	}
	if got := cutAll(quiet(10, 120)); len(got) != 0 {
		t.Fatalf("background noise made %d utterances", len(got))
	}
	// A stream that starts in a loud room settles: after it, speech must
	// stand out from the room.
	talk := tone(1, 600)
	for i, x := range quiet(1, 400) { // the room goes on under the voice
		talk[i] += x
	}
	for _, u := range cutAll(quiet(4, 400), talk, quiet(1, 400)) {
		if u.start > 2 {
			t.Fatalf("speech barely over a loud room was cut at %.2f s", u.start)
		}
	}
}

func TestUttQueueDropsOldest(t *testing.T) {
	q := newUttQueue()
	for i := 0; i < 5; i++ {
		q.push(utterance{start: float64(i * 10), pcm: make([]int16, 10*vadRate)})
	}
	q.close()
	var starts []float64
	for {
		u, ok := q.pop()
		if !ok {
			break
		}
		starts = append(starts, u.start)
	}
	if fmt.Sprint(starts) != "[20 30 40]" || q.dropped != 2 {
		t.Fatalf("kept %v, dropped %d", starts, q.dropped)
	}
}

type sinkRec struct {
	mu    sync.Mutex
	segs  []LiveSegment
	ended chan []LiveSegment
}

func (s *sinkRec) Segment(_ uint, seg LiveSegment) {
	s.mu.Lock()
	s.segs = append(s.segs, seg)
	s.mu.Unlock()
}
func (s *sinkRec) Ended(_ uint, _ string, segs []LiveSegment) { s.ended <- segs }

// liveServer answers like an OpenAI-format server, naming the length of
// the audio it got.
func liveServer(t *testing.T, delay time.Duration, calls *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		b, _ := io.ReadAll(f)
		time.Sleep(delay)
		fmt.Fprintf(w, `{"text":" %.1f seconds of speech "}`, float64(len(b)-44)/2/vadRate)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func liveProvider(f *fixture, url string, tenantID *uint) *models.SpeechProfile {
	p := &models.SpeechProfile{TenantID: tenantID, Name: "Stand-in", Format: models.SpeechFormatOpenAI, BaseURL: url + "/v1",
		APIKeyEncrypted: models.SealSecret("k"), TimeoutSec: 5, MaxFileMB: 25, IsDefault: true, Enabled: true}
	f.db.Create(p)
	return p
}

func TestLiveTranscribesBothTracks(t *testing.T) {
	f := newFixture(t)
	var calls atomic.Int32
	liveProvider(f, liveServer(t, 0, &calls).URL, nil)
	sink := &sinkRec{ended: make(chan []LiveSegment, 1)}
	l := NewLive(f.db, sink)

	s := &livemedia.Stream{TenantID: 1, CallUUID: "call-live-1"}
	tr := l.Begin(s)
	// Left speaks, then right answers.
	left := append(append(tone(1.5, 3000), quiet(2.5, 40)...), quiet(1, 40)...)
	right := append(append(quiet(2, 40), tone(1, 3000)...), quiet(2, 40)...)
	for i := 0; i < len(left); i += 320 {
		tr.Audio(livemedia.TrackLeft, left[i:i+320])
		tr.Audio(livemedia.TrackRight, right[i:i+320])
	}
	tr.End()

	var segs []LiveSegment
	select {
	case segs = <-sink.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream didn't finish")
	}
	if len(segs) != 2 || segs[0].Track != livemedia.TrackLeft || segs[1].Track != livemedia.TrackRight ||
		segs[0].Text != "1.7 seconds of speech" || segs[1].Text != "1.4 seconds of speech" || !near(segs[1].Start, 1.8) {
		t.Fatalf("transcript: %+v", segs)
	}
	if len(sink.segs) != 2 {
		t.Fatalf("%d lines sent as they came", len(sink.segs))
	}
	var job models.AIJob
	f.db.Where("source_type = ?", models.AISourceLive).First(&job)
	if job.State != models.AIJobDone || job.FinishedAt == nil || !near(job.BilledSec, 3.1) || job.Trigger != models.AITriggerLive {
		t.Fatalf("job: %+v", job)
	}
	// Live minutes count with the rest.
	if used := MinutesUsed(f.db, 1, time.Now()); !near(used*60, 3.1) {
		t.Fatalf("minutes used = %v", used)
	}
}

func TestLiveStopsAtTheMinutes(t *testing.T) {
	f := newFixture(t)
	var calls atomic.Int32
	liveProvider(f, liveServer(t, 0, &calls).URL, nil)
	f.set(t, models.SettingScopeSystem, 0, models.SetTRMinutesPerMonth, 1)
	// 59 s already used this month.
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: models.AISourceVoicemail, SourceID: 1,
		State: models.AIJobDone, BilledSec: 59})
	sink := &sinkRec{ended: make(chan []LiveSegment, 1)}
	tr := NewLive(f.db, sink).Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-live-2"})
	for _, c := range [][]int16{tone(1.5, 3000), quiet(1, 40), tone(1.5, 3000), quiet(1, 40)} {
		tr.Audio(livemedia.TrackLeft, c)
		tr.Audio(livemedia.TrackRight, quiet(float64(len(c))/vadRate, 40))
	}
	tr.End()
	segs := <-sink.ended
	if len(segs) != 0 || calls.Load() != 0 {
		t.Fatalf("over the minutes: %d lines, %d provider calls", len(segs), calls.Load())
	}
}

func TestLiveOwnProviderIsntBilled(t *testing.T) {
	f := newFixture(t)
	f.set(t, models.SettingScopeSystem, 0, models.SetTRMinutesPerMonth, 1)
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: models.AISourceVoicemail, SourceID: 1,
		State: models.AIJobDone, BilledSec: 60})
	var calls atomic.Int32
	one := uint(1)
	liveProvider(f, liveServer(t, 0, &calls).URL, &one) // the tenant's own
	sink := &sinkRec{ended: make(chan []LiveSegment, 1)}
	l := NewLive(f.db, sink)
	// The egress guard keeps a tenant's provider off private addresses,
	// like this stand-in's; build it without the guard.
	l.newTranscriber = func(p *models.SpeechProfile) (speech.Transcriber, error) {
		q := *p
		q.TenantID = nil
		return speech.New(&q)
	}
	tr := l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-live-3"})
	tr.Audio(livemedia.TrackLeft, append(tone(1, 3000), quiet(1, 40)...))
	tr.End()
	segs := <-sink.ended
	var job models.AIJob
	f.db.Where("source_type = ?", models.AISourceLive).First(&job)
	if len(segs) != 1 || !job.BYOK || job.BilledSec != 0 {
		t.Fatalf("own provider: %d lines, job %+v", len(segs), job)
	}
}

func TestLiveWithoutProviderDiscards(t *testing.T) {
	f := newFixture(t) // no speech profile at all
	tr := NewLive(f.db, nil).Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-live-4"})
	tr.Audio(livemedia.TrackLeft, tone(1, 3000))
	tr.End()
	var n int64
	f.db.Model(&models.AIJob{}).Count(&n)
	if _, ok := tr.(discard); !ok || n != 0 {
		t.Fatalf("tracks %T, %d jobs", tr, n)
	}
}

func TestLiveSlowProviderKeepsUp(t *testing.T) {
	f := newFixture(t)
	var calls atomic.Int32
	liveProvider(f, liveServer(t, 300*time.Millisecond, &calls).URL, nil)
	sink := &sinkRec{ended: make(chan []LiveSegment, 1)}
	tr := NewLive(f.db, sink).Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-live-5"})
	start := time.Now()
	for i := 0; i < 6; i++ { // six short utterances on one track
		tr.Audio(livemedia.TrackLeft, append(tone(0.5, 3000), quiet(0.8, 40)...))
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("Audio blocked for %v while the provider was slow", d)
	}
	tr.End()
	segs := <-sink.ended
	if len(segs) != 6 || !strings.HasSuffix(segs[0].Text, "of speech") {
		t.Fatalf("%d lines", len(segs))
	}
	for i := 1; i < len(segs); i++ {
		if segs[i].Start < segs[i-1].Start {
			t.Fatalf("not in time order: %+v", segs)
		}
	}
}

// saveFixture is a fixture with the tables live transcripts are saved in.
func saveFixture(t *testing.T) (*fixture, *sinkRec, *Live) {
	t.Helper()
	f := newFixture(t)
	if err := f.db.AutoMigrate(&models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{}); err != nil {
		t.Fatal(err)
	}
	f.moduleOn(t)
	var calls atomic.Int32
	liveProvider(f, liveServer(t, 0, &calls).URL, nil)
	sink := &sinkRec{ended: make(chan []LiveSegment, 2)}
	l := NewLive(f.db, sink)
	l.Speakers = func(uint, string) [2]string { return [2]string{"Ann", "Bob"} }
	return f, sink, l
}

func talk(tr livemedia.Tracks) {
	left := append(tone(1, 3000), quiet(2, 40)...)
	right := append(quiet(1.5, 40), append(tone(1, 3000), quiet(0.5, 40)...)...)
	for i := 0; i+320 <= len(left); i += 320 {
		tr.Audio(livemedia.TrackLeft, left[i:i+320])
		tr.Audio(livemedia.TrackRight, right[i:i+320])
	}
	tr.End()
}

func (f *fixture) recordingOf(callUUID string) *models.CallRecording {
	r := &models.CallRecording{TenantID: 1, CallUUID: callUUID, Direction: "inbound", Duration: 30,
		FilePath: "/nowhere.wav", Channels: 2}
	f.db.Create(r)
	return r
}

func TestLiveTranscriptIsSavedAndLinked(t *testing.T) {
	f, sink, l := saveFixture(t)
	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingMode, models.TranscribeAutomatic)
	talk(l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-save-1", StartedAt: time.Now()}))
	<-sink.ended

	tr, ok := models.LiveTranscriptFor(f.db, 1, "call-save-1")
	if !ok || tr.Status != models.AIJobDone || tr.CallRecordingID != 0 || tr.SpeakerCount != 2 ||
		tr.FullText != "Ann: 1.2 seconds of speech\nBob: 1.4 seconds of speech" {
		t.Fatalf("transcript: %+v", tr)
	}
	var segs []models.TranscriptionSegment
	f.db.Where("transcription_id = ?", tr.ID).Order("start_ms").Find(&segs)
	if len(segs) != 2 || segs[0].Speaker != "Ann" || segs[1].Speaker != "Bob" || segs[1].StartMs < 1000 {
		t.Fatalf("segments: %+v", segs)
	}

	// The recording comes with the CDR: it gets the transcript, shows as
	// transcribed, and isn't sent for a second, billed pass.
	rec := f.recordingOf("call-save-1")
	if !models.LinkLiveTranscript(f.db, rec) {
		t.Fatal("not linked")
	}
	f.db.First(rec, rec.ID)
	if job, err := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID,
		Trigger: models.AITriggerAutomatic}); job != nil || err != nil || rec.TranscriptionStatus != models.AIJobDone {
		t.Fatalf("second pass: job %v, err %v, status %q", job, err, rec.TranscriptionStatus)
	}
	// Someone can still ask for one.
	if job, err := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceRecording, SourceID: rec.ID,
		Trigger: models.AITriggerOnDemand}); job == nil || err != nil {
		t.Fatalf("on demand: %v", err)
	}
}

func TestLiveTranscriptOfARecordedCall(t *testing.T) {
	f, sink, l := saveFixture(t)
	rec := f.recordingOf("call-save-2") // recording while the call goes on
	talk(l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-save-2", StartedAt: time.Now()}))
	<-sink.ended
	tr, _ := models.LiveTranscriptFor(f.db, 1, "call-save-2")
	f.db.First(rec, rec.ID)
	if tr == nil || tr.CallRecordingID != rec.ID || rec.TranscriptionStatus != models.AIJobDone {
		t.Fatalf("transcript %+v, recording status %q", tr, rec.TranscriptionStatus)
	}
	// A restarted stream adds to the same transcript, after the first.
	talk(l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-save-2", StartedAt: tr.CreatedAt.Add(10 * time.Second)}))
	<-sink.ended
	var n int64
	f.db.Model(&models.Transcription{}).Where("call_uuid = ?", "call-save-2").Count(&n)
	var last models.TranscriptionSegment
	f.db.Where("transcription_id = ?", tr.ID).Order("start_ms DESC").First(&last)
	if n != 1 || last.StartMs < 10000 {
		t.Fatalf("%d transcripts, last line at %d ms", n, last.StartMs)
	}
}

func TestSilentLiveStreamLeavesTheRecordingToBatch(t *testing.T) {
	f, sink, l := saveFixture(t)
	f.set(t, models.SettingScopeTenant, 1, models.SetTRRecordingMode, models.TranscribeAutomatic)
	rec := f.recordingOf("call-save-3")
	tr := l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-save-3", StartedAt: time.Now()})
	tr.Audio(livemedia.TrackLeft, quiet(2, 40))
	tr.End()
	<-sink.ended
	if _, ok := models.LiveTranscriptFor(f.db, 1, "call-save-3"); ok {
		t.Fatal("an empty live transcript was kept")
	}
	var n int64
	f.db.Model(&models.AIJob{}).Where("source_type = ? AND source_id = ?", models.AISourceRecording, rec.ID).Count(&n)
	if n != 1 {
		t.Fatalf("%d recording jobs, want the automatic one", n)
	}
}

func TestPurgeExpiredLiveTranscripts(t *testing.T) {
	f, _, _ := saveFixture(t)
	old := time.Now().AddDate(0, 0, -(models.DefaultRecordingRetentionDays + 1))
	mk := func(call string, rec uint, at time.Time) uint {
		tr := models.Transcription{TenantID: 1, Source: models.TranscriptSourceLive, CallUUID: call, CallRecordingID: rec,
			Status: models.AIJobDone}
		f.db.Create(&tr)
		f.db.Model(&tr).UpdateColumn("created_at", at)
		f.db.Create(&models.TranscriptionSegment{TranscriptionID: tr.ID, Text: "hi"})
		return tr.ID
	}
	gone := mk("old-unlinked", 0, old)
	mk("new-unlinked", 0, time.Now())
	mk("old-linked", 7, old) // goes with its recording instead
	n, err := models.PurgeExpiredLiveTranscripts(f.db, time.Now())
	var left, segs int64
	f.db.Unscoped().Model(&models.Transcription{}).Count(&left)
	f.db.Unscoped().Model(&models.TranscriptionSegment{}).Where("transcription_id = ?", gone).Count(&segs)
	if err != nil || n != 1 || left != 2 || segs != 0 {
		t.Fatalf("purged %d (%v), %d left, %d lines of the purged one", n, err, left, segs)
	}
}

// fakeStreamer stands in for a provider's streaming interface: each session
// answers a partial after its first audio and, on commit, the seconds it got.
type fakeStreamer struct {
	mu       sync.Mutex
	opened   int
	failOpen bool
	failText bool // the final is an error
	samples  []int
}

type fakeSession struct {
	f      *fakeStreamer
	n      int
	events chan speech.StreamEvent
	sent   bool
}

func (f *fakeStreamer) Open(context.Context) (speech.StreamSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened++
	if f.failOpen {
		return nil, &speech.Error{Status: 401, Msg: "no"}
	}
	return &fakeSession{f: f, events: make(chan speech.StreamEvent, 8)}, nil
}

func (s *fakeSession) Write(pcm []int16) error {
	s.n += len(pcm)
	if !s.sent {
		s.sent = true
		s.events <- speech.StreamEvent{Text: "partial"}
	}
	return nil
}

func (s *fakeSession) Commit() error {
	s.f.mu.Lock()
	s.f.samples = append(s.f.samples, s.n)
	fail := s.f.failText
	s.f.mu.Unlock()
	if fail {
		s.events <- speech.StreamEvent{Err: errors.New("provider went away")}
	} else {
		s.events <- speech.StreamEvent{Text: fmt.Sprintf("streamed %.1f s", float64(s.n)/vadRate), Final: true}
	}
	close(s.events)
	return nil
}

func (s *fakeSession) Events() <-chan speech.StreamEvent { return s.events }
func (s *fakeSession) Close() error                      { return nil }

func streamingLive(t *testing.T, fs *fakeStreamer) (*fixture, *sinkRec, *Live, *atomic.Int32) {
	t.Helper()
	f := newFixture(t)
	var calls atomic.Int32
	p := liveProvider(f, liveServer(t, 0, &calls).URL, nil)
	f.db.Model(p).Update("live_streaming", true)
	sink := &sinkRec{ended: make(chan []LiveSegment, 1)}
	l := NewLive(f.db, sink)
	l.newStreamer = func(*models.SpeechProfile) (speech.Streamer, error) { return fs, nil }
	return f, sink, l, &calls
}

func TestLiveStreamsUtterances(t *testing.T) {
	fs := &fakeStreamer{}
	f, sink, l, uploads := streamingLive(t, fs)
	tr := l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-stream-1"})
	// A click, then two utterances.
	for _, c := range [][]int16{quiet(0.5, 40), tone(0.1, 3000), quiet(1, 40), tone(1.5, 3000), quiet(1, 40), tone(1, 3000), quiet(1, 40)} {
		tr.Audio(livemedia.TrackLeft, c)
	}
	tr.End()
	segs := <-sink.ended
	if fs.opened != 2 || uploads.Load() != 0 {
		t.Fatalf("%d sessions (the click opened none), %d uploads", fs.opened, uploads.Load())
	}
	if len(segs) != 2 || !segs[0].Final || segs[0].ID == "" || !strings.HasPrefix(segs[0].Text, "streamed 2.") {
		t.Fatalf("final lines: %+v", segs)
	}
	var partials int
	sink.mu.Lock()
	for _, s := range sink.segs {
		if !s.Final {
			partials++
			if s.Text != "partial" || s.ID != segs[0].ID && s.ID != segs[1].ID {
				t.Fatalf("partial %+v doesn't name its utterance", s)
			}
		}
	}
	sink.mu.Unlock()
	if partials != 2 {
		t.Fatalf("%d partials", partials)
	}
	// Billed for the utterances sent, as with uploads.
	var job models.AIJob
	f.db.Where("source_type = ?", models.AISourceLive).First(&job)
	if job.BilledSec < 2.5 || job.BilledSec > 3.5 {
		t.Fatalf("billed %.2f s", job.BilledSec)
	}
}

func TestLiveStreamFallsBackToUploads(t *testing.T) {
	for name, fs := range map[string]*fakeStreamer{"open fails": {failOpen: true}, "final fails": {failText: true}} {
		t.Run(name, func(t *testing.T) {
			_, sink, l, uploads := streamingLive(t, fs)
			tr := l.Begin(&livemedia.Stream{TenantID: 1, CallUUID: "call-stream-2"})
			tr.Audio(livemedia.TrackLeft, append(tone(1, 3000), quiet(1, 40)...))
			tr.End()
			segs := <-sink.ended
			if uploads.Load() != 1 || len(segs) != 1 || !strings.HasSuffix(segs[0].Text, "seconds of speech") {
				t.Fatalf("%d uploads, lines %+v", uploads.Load(), segs)
			}
		})
	}
}
