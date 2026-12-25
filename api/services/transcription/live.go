package transcription

// Live transcription, phase 1 (docs/LIVE_TRANSCRIPTION_DESIGN.md section 4):
// each track of a call's stream is cut into utterances at pauses, and each
// utterance goes to the tenant's speech profile like a short recording.
// That works with every profile format, including self-hosted servers that
// can't stream, at the cost of a few seconds' delay.

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/livemedia"
	"callsign/services/speech"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// liveInFlight is how many utterances of one track are with the
	// provider at once.
	liveInFlight = 2
	// liveBacklogSecs is how much audio may wait per track; past it the
	// oldest utterances are dropped, so a slow provider can't hold memory.
	liveBacklogSecs = 30.0
	// liveFinishWithin bounds how long a stream's last utterances may take
	// after the call ends.
	liveFinishWithin = 3 * time.Minute
)

// LiveSegment is a line of a live transcript.
type LiveSegment struct {
	CallUUID string  `json:"call_uuid"`
	Track    int     `json:"track"` // livemedia.TrackLeft or TrackRight
	Start    float64 `json:"start"` // seconds from the start of the stream
	End      float64 `json:"end"`
	Text     string  `json:"text"`
}

// LiveSink gets live transcripts as they're made.
type LiveSink interface {
	// Segment is a new line, as soon as the provider answers. Lines of the
	// two tracks, and of one track, can arrive out of order.
	Segment(tenantID uint, seg LiveSegment)
	// Ended is the stream's whole transcript, in time order, once its last
	// utterance is done.
	Ended(tenantID uint, callUUID string, segs []LiveSegment)
}

// Live is the livemedia.Consumer that transcribes streams.
type Live struct {
	DB   *gorm.DB
	Sink LiveSink // nil: lines are only logged
	// newTranscriber is speech.New (tests replace it).
	newTranscriber func(*models.SpeechProfile) (speech.Transcriber, error)
	now            func() time.Time
}

// NewLive makes the live transcriber.
func NewLive(db *gorm.DB, sink LiveSink) *Live {
	return &Live{DB: db, Sink: sink, newTranscriber: speech.New, now: time.Now}
}

// Begin starts transcribing a stream: it picks the tenant's profile now,
// so a stream keeps one provider throughout.
func (l *Live) Begin(s *livemedia.Stream) livemedia.Tracks {
	ls := &liveStream{l: l, s: s}
	p, err := SpeechProfileFor(l.DB, s.TenantID)
	if err == nil {
		ls.tr, err = l.newTranscriber(p)
	}
	if err != nil {
		log.WithField("call", s.CallUUID).Warnf("Live transcription has no speech provider: %v", err)
		return discard{}
	}
	ls.byok = p.TenantID != nil
	now := l.now()
	ls.job = &models.AIJob{TenantID: s.TenantID, Kind: models.AIJobTranscribe, SourceType: models.AISourceLive,
		ProfileID: &p.ID, Trigger: models.AITriggerLive, State: models.AIJobRunning, BYOK: ls.byok, StartedAt: &now}
	if err := l.DB.Create(ls.job).Error; err != nil {
		log.WithField("call", s.CallUUID).Warnf("Live transcription couldn't record its job: %v", err)
		return discard{}
	}
	for t := range ls.vads {
		t := t
		ls.queues[t] = newUttQueue()
		ls.vads[t] = newVAD(func(u utterance) { ls.queues[t].push(u) })
		for i := 0; i < liveInFlight; i++ {
			ls.wg.Add(1)
			go ls.work(t)
		}
	}
	return ls
}

// discard takes a stream nothing can transcribe.
type discard struct{}

func (discard) Audio(int, []int16) {}
func (discard) End()               {}

// liveStream transcribes one stream.
type liveStream struct {
	l      *Live
	s      *livemedia.Stream
	tr     speech.Transcriber
	byok   bool
	job    *models.AIJob // written only by Begin; updates go by id
	vads   [2]*vad
	queues [2]*uttQueue
	wg     sync.WaitGroup

	mu        sync.Mutex
	segs      []LiveSegment
	billed    float64
	overQuota bool
	failures  int
}

// Audio runs on the socket's goroutine: cutting is cheap and queueing
// doesn't block.
func (ls *liveStream) Audio(track int, pcm []int16) {
	if track == livemedia.TrackLeft || track == livemedia.TrackRight {
		ls.vads[track].write(pcm)
	}
}

// End flushes the last utterances; the stream finishes in the background.
func (ls *liveStream) End() {
	for t := range ls.vads {
		ls.vads[t].flush()
		ls.queues[t].close()
	}
	go ls.finish()
}

func (ls *liveStream) finish() {
	done := make(chan struct{})
	go func() { ls.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(liveFinishWithin):
		log.WithField("call", ls.s.CallUUID).Warn("Live transcription gave up waiting for the provider's last answers")
	}
	ls.mu.Lock()
	segs := append([]LiveSegment(nil), ls.segs...)
	billed := ls.billed
	ls.mu.Unlock()
	sortSegments(segs)
	now := ls.l.now()
	ls.l.DB.Model(&models.AIJob{}).Where("id = ?", ls.job.ID).Updates(map[string]interface{}{"state": models.AIJobDone, "billed_sec": billed, "finished_at": now})
	if ls.l.Sink != nil {
		ls.l.Sink.Ended(ls.s.TenantID, ls.s.CallUUID, segs)
	}
}

func (ls *liveStream) work(track int) {
	defer ls.wg.Done()
	for {
		u, ok := ls.queues[track].pop()
		if !ok {
			return
		}
		ls.transcribe(track, u)
	}
}

func (ls *liveStream) transcribe(track int, u utterance) {
	if !ls.byok {
		ls.mu.Lock()
		stop := ls.overQuota
		ls.mu.Unlock()
		if stop {
			return
		}
		if overQuota(ls.l.DB, ls.s.TenantID, u.secs(), ls.l.now()) {
			ls.mu.Lock()
			first := !ls.overQuota
			ls.overQuota = true
			ls.mu.Unlock()
			if first {
				log.WithField("call", ls.s.CallUUID).Info("Live transcription stopped: the tenant's transcription minutes are used up")
			}
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := ls.tr.Transcribe(ctx, speech.Audio{Name: "utterance.wav", ContentType: "audio/wav", Data: monoWAV(u.pcm)})
	if err != nil {
		ls.mu.Lock()
		ls.failures++
		n := ls.failures
		ls.mu.Unlock()
		if n == 1 || n%20 == 0 {
			log.WithField("call", ls.s.CallUUID).Warnf("Live transcription: the provider failed (%d so far): %v", n, err)
		}
		return
	}

	seg := LiveSegment{CallUUID: ls.s.CallUUID, Track: track, Start: round2(u.start), End: round2(u.end),
		Text: strings.TrimSpace(res.Text)}
	ls.mu.Lock()
	if !ls.byok {
		ls.billed += u.secs()
	}
	billed := ls.billed
	if seg.Text != "" {
		ls.segs = append(ls.segs, seg)
	}
	ls.mu.Unlock()
	if !ls.byok {
		ls.l.DB.Model(&models.AIJob{}).Where("id = ?", ls.job.ID).Update("billed_sec", billed)
	}
	if seg.Text == "" {
		return
	}
	if ls.l.Sink != nil {
		ls.l.Sink.Segment(ls.s.TenantID, seg)
	} else {
		log.WithFields(log.Fields{"call": seg.CallUUID, "track": seg.Track}).Debugf("Live transcript: %s", seg.Text)
	}
}

// uttQueue holds one track's utterances for its workers.
type uttQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	items   []utterance
	secs    float64
	closed  bool
	dropped int
}

func newUttQueue() *uttQueue {
	q := &uttQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// push adds an utterance; past the backlog limit the oldest are dropped.
func (q *uttQueue) push(u utterance) {
	q.mu.Lock()
	q.items = append(q.items, u)
	q.secs += u.secs()
	for q.secs > liveBacklogSecs && len(q.items) > 1 {
		q.secs -= q.items[0].secs()
		q.items = q.items[1:]
		q.dropped++
	}
	q.mu.Unlock()
	q.cond.Signal()
}

// pop waits for an utterance; false once closed and empty.
func (q *uttQueue) pop() (utterance, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && !q.closed {
		q.cond.Wait()
	}
	if len(q.items) == 0 {
		return utterance{}, false
	}
	u := q.items[0]
	q.items = q.items[1:]
	q.secs -= u.secs()
	return u, true
}

func (q *uttQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

// monoWAV wraps 16 kHz mono samples in a WAV file.
func monoWAV(pcm []int16) []byte {
	var buf bytes.Buffer
	buf.Grow(44 + len(pcm)*2)
	writeWAVHeader(&buf, 1, vadRate, len(pcm)*2)
	b := make([]byte, len(pcm)*2)
	for i, x := range pcm {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(x))
	}
	buf.Write(b)
	return buf.Bytes()
}

func sortSegments(segs []LiveSegment) {
	for i := 1; i < len(segs); i++ {
		for j := i; j > 0 && (segs[j].Start < segs[j-1].Start ||
			(segs[j].Start == segs[j-1].Start && segs[j].Track < segs[j-1].Track)); j-- {
			segs[j], segs[j-1] = segs[j-1], segs[j]
		}
	}
}

func round2(f float64) float64 {
	return float64(int64(f*100+0.5)) / 100
}
