package transcription

import (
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
