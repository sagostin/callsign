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
	"encoding/json"
	"errors"
	"fmt"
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
	// ID names the utterance, so a caption's partial text can be replaced
	// by later text of the same utterance; Final is its last text.
	ID    string `json:"id"`
	Final bool   `json:"final"`
}

// LiveSink gets live transcripts as they're made.
type LiveSink interface {
	// Segment is a new line, as soon as the provider answers. Lines of the
	// two tracks, and of one track, can arrive out of order. With a
	// streaming profile, an utterance's partial text comes first (Final
	// false), each time replacing the last, then its final text.
	Segment(tenantID uint, seg LiveSegment)
	// Ended is the stream's whole transcript, in time order, once its last
	// utterance is done.
	Ended(tenantID uint, callUUID string, segs []LiveSegment)
}

// Live is the livemedia.Consumer that transcribes streams.
type Live struct {
	DB   *gorm.DB
	Sink LiveSink // nil: lines are only logged
	// Speakers names a call's two tracks for the saved transcript; nil
	// uses "Caller" and "Called party".
	Speakers func(tenantID uint, callUUID string) [2]string
	// newTranscriber is speech.New (tests replace it).
	newTranscriber func(*models.SpeechProfile) (speech.Transcriber, error)
	newStreamer    func(*models.SpeechProfile) (speech.Streamer, error)
	now            func() time.Time
}

// NewLive makes the live transcriber.
func NewLive(db *gorm.DB, sink LiveSink) *Live {
	return &Live{DB: db, Sink: sink, newTranscriber: speech.New, newStreamer: speech.NewStreamer, now: time.Now}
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
	if p.LiveStreaming && speech.CanStream(speech.LiveFormat(p)) {
		if st, err := l.newStreamer(p); err == nil {
			ls.streamer = st
		} else {
			log.WithField("call", s.CallUUID).Warnf("Live transcription can't stream, sending utterances instead: %v", err)
		}
	}
	now := l.now()
	ls.job = &models.AIJob{TenantID: s.TenantID, Kind: models.AIJobTranscribe, SourceType: models.AISourceLive,
		ProfileID: &p.ID, Trigger: models.AITriggerLive, State: models.AIJobRunning, BYOK: ls.byok, StartedAt: &now}
	if err := l.DB.Create(ls.job).Error; err != nil {
		log.WithField("call", s.CallUUID).Warnf("Live transcription couldn't record its job: %v", err)
		return discard{}
	}
	// The call's transcript exists from the start, so a recording that
	// finishes first isn't sent for transcription as well. A stream that
	// restarts adds to the same one.
	if t, ok := models.LiveTranscriptFor(l.DB, s.TenantID, s.CallUUID); ok {
		ls.transcript = t.ID
		ls.offset = s.StartedAt.Sub(t.CreatedAt).Seconds()
		if ls.offset < 0 || s.StartedAt.IsZero() {
			ls.offset = 0
		}
		l.DB.Model(&models.Transcription{}).Where("id = ?", t.ID).Update("status", models.AIJobRunning)
	} else {
		t := models.Transcription{TenantID: s.TenantID, Source: models.TranscriptSourceLive, CallUUID: s.CallUUID,
			Status: models.AIJobRunning, Provider: models.TranscriptionProvider(p.Format)}
		var rec models.CallRecording
		if l.DB.Select("id").Where("tenant_id = ? AND call_uuid = ?", s.TenantID, s.CallUUID).First(&rec).Error == nil {
			t.CallRecordingID = rec.ID
		}
		if err := l.DB.Create(&t).Error; err != nil {
			log.WithField("call", s.CallUUID).Warnf("Live transcription couldn't record its transcript: %v", err)
		}
		ls.transcript = t.ID
	}
	for t := range ls.vads {
		t := t
		ls.queues[t] = newUttQueue()
		ls.vads[t] = newVAD(func(u utterance) { ls.queues[t].push(u) })
		if ls.streamer != nil {
			ls.vads[t].emitted = func(u utterance) { ls.ended(t, u) }
			ls.vads[t].began = func(start float64, pcm []int16) { ls.began(t, start, pcm) }
			ls.vads[t].more = func(pcm []int16) { ls.cur[t].push(pcm) }
		}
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
	l  *Live
	s  *livemedia.Stream
	tr speech.Transcriber
	// streamer is set for a streaming profile; cur is each track's
	// utterance streaming now (used on Audio's goroutine only).
	streamer speech.Streamer
	cur      [2]*uttStream
	byok     bool
	job      *models.AIJob // written only by Begin; updates go by id
	// transcript is the call's Transcription; offset is where this stream
	// starts in it, in seconds (a restarted stream's lines follow the
	// first's).
	transcript uint
	offset     float64
	vads       [2]*vad
	queues     [2]*uttQueue
	wg         sync.WaitGroup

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
	ls.save(segs)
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

// minutesLeft reports whether secs more audio may go to the provider: the
// tenant's own provider always, the system's while the minutes last.
func (ls *liveStream) minutesLeft(secs float64) bool {
	if ls.byok {
		return true
	}
	ls.mu.Lock()
	stop := ls.overQuota
	ls.mu.Unlock()
	if stop {
		return false
	}
	if overQuota(ls.l.DB, ls.s.TenantID, secs, ls.l.now()) {
		ls.mu.Lock()
		first := !ls.overQuota
		ls.overQuota = true
		ls.mu.Unlock()
		if first {
			log.WithField("call", ls.s.CallUUID).Info("Live transcription stopped: the tenant's transcription minutes are used up")
		}
		return false
	}
	return true
}

func (ls *liveStream) failed(err error) {
	ls.mu.Lock()
	ls.failures++
	n := ls.failures
	ls.mu.Unlock()
	if n == 1 || n%20 == 0 {
		log.WithField("call", ls.s.CallUUID).Warnf("Live transcription: the provider failed (%d so far): %v", n, err)
	}
}

func uttID(track int, u utterance) string { return fmt.Sprintf("%d-%d", track, int(u.start*1000)) }

// transcribe sends an utterance as an upload.
func (ls *liveStream) transcribe(track int, u utterance) {
	if !ls.minutesLeft(u.secs()) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := ls.tr.Transcribe(ctx, speech.Audio{Name: "utterance.wav", ContentType: "audio/wav", Data: monoWAV(u.pcm)})
	if err != nil {
		ls.failed(err)
		return
	}
	ls.record(track, u, res.Text)
}

// record bills an utterance the provider transcribed and passes its line on.
func (ls *liveStream) record(track int, u utterance, text string) {
	seg := LiveSegment{CallUUID: ls.s.CallUUID, Track: track, Start: round2(u.start), End: round2(u.end),
		Text: strings.TrimSpace(text), ID: uttID(track, u), Final: true}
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

// ---- Streaming ----

// uttStream is one utterance going to the provider's streaming interface.
// Its audio queues on frames while the session opens; the detector's cut
// closes frames, with the whole utterance in u for billing and for the
// upload if streaming fails.
type uttStream struct {
	frames  chan []int16
	u       utterance
	start   float64
	dropped bool
}

// uttStreamFrames is how much audio waits for a session: 20 s of frames.
const uttStreamFrames = 1000

func (us *uttStream) push(pcm []int16) {
	if us == nil {
		return
	}
	select {
	case us.frames <- append([]int16(nil), pcm...):
	default:
		us.dropped = true // the provider is too slow: the upload gets it all
	}
}

// began opens a session for an utterance that has enough speech to count.
func (ls *liveStream) began(track int, start float64, pcm []int16) {
	if !ls.minutesLeft(float64(len(pcm)) / vadRate) {
		return
	}
	us := &uttStream{frames: make(chan []int16, uttStreamFrames), start: start}
	us.push(pcm)
	ls.cur[track] = us
	ls.wg.Add(1)
	go ls.stream(track, us)
}

// ended hands the cut utterance to its session, or to the upload workers
// when none was opened (the minutes ran out, or it began before them).
func (ls *liveStream) ended(track int, u utterance) {
	us := ls.cur[track]
	ls.cur[track] = nil
	if us == nil {
		return // the minutes ran out when it began
	}
	us.u = u
	close(us.frames)
}

// streamWait is how long a session's final text may take after the
// utterance ends.
const streamWait = 15 * time.Second

func (ls *liveStream) stream(track int, us *uttStream) {
	defer ls.wg.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sess, err := ls.streamer.Open(ctx)
	if err != nil {
		ls.failed(err)
		ls.fallBack(track, us)
		return
	}
	defer sess.Close()

	// Partial text goes out while the audio is still being sent.
	type final struct {
		text string
		err  error
	}
	done := make(chan final, 1)
	go func() {
		id := ""
		for ev := range sess.Events() {
			switch {
			case ev.Err != nil:
				done <- final{err: ev.Err}
				return
			case ev.Final:
				done <- final{text: ev.Text}
				return
			case ev.Text != "" && ls.l.Sink != nil:
				if id == "" {
					id = fmt.Sprintf("%d-%d", track, int(us.start*1000))
				}
				ls.l.Sink.Segment(ls.s.TenantID, LiveSegment{CallUUID: ls.s.CallUUID, Track: track,
					Start: round2(us.start), Text: ev.Text, ID: id})
			}
		}
		done <- final{err: errors.New("the stream ended without its final text")}
	}()

	var werr error
	for pcm := range us.frames {
		if werr == nil {
			werr = sess.Write(pcm)
		}
	}
	if werr == nil && !us.dropped {
		werr = sess.Commit()
	}
	if werr != nil || us.dropped {
		if werr != nil {
			ls.failed(werr)
		}
		ls.fallBack(track, us)
		return
	}
	select {
	case f := <-done:
		if f.err != nil {
			ls.failed(f.err)
			ls.fallBack(track, us)
			return
		}
		ls.record(track, us.u, f.text)
	case <-time.After(streamWait):
		ls.failed(errors.New("no final text in time"))
		ls.fallBack(track, us)
	}
}

// fallBack uploads an utterance whose streaming failed, once it's cut.
func (ls *liveStream) fallBack(track int, us *uttStream) {
	for range us.frames { // wait for the cut
	}
	ls.transcribe(track, us.u)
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

// save adds the stream's lines to the call's transcript. A transcript left
// with no lines at all is removed, and the call's recording, if it has one,
// goes to automatic transcription as it would have without live.
func (ls *liveStream) save(segs []LiveSegment) {
	if ls.transcript == 0 {
		return
	}
	db, log := ls.l.DB, log.WithField("call", ls.s.CallUUID)
	speakers := [2]string{"Caller", "Called party"}
	if ls.l.Speakers != nil {
		speakers = ls.l.Speakers(ls.s.TenantID, ls.s.CallUUID)
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, sg := range segs {
			row := models.TranscriptionSegment{TranscriptionID: ls.transcript, Text: sg.Text,
				StartMs: int((sg.Start + ls.offset) * 1000), EndMs: int((sg.End + ls.offset) * 1000)}
			if sg.Track == livemedia.TrackLeft || sg.Track == livemedia.TrackRight {
				row.Speaker = speakers[sg.Track]
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		var rows []models.TranscriptionSegment
		if err := tx.Where("transcription_id = ?", ls.transcript).Order("start_ms, id").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return tx.Unscoped().Delete(&models.Transcription{}, ls.transcript).Error
		}
		var lines []string
		var out []speech.Segment
		who := map[string]bool{}
		words := 0
		for _, r := range rows {
			lines = append(lines, r.Speaker+": "+r.Text)
			out = append(out, speech.Segment{Start: float64(r.StartMs) / 1000, End: float64(r.EndMs) / 1000, Text: r.Text, Speaker: r.Speaker})
			who[r.Speaker] = true
			words += len(strings.Fields(r.Text))
		}
		js, _ := json.Marshal(out)
		return tx.Model(&models.Transcription{}).Where("id = ?", ls.transcript).Updates(map[string]interface{}{
			"status": models.AIJobDone, "full_text": strings.Join(lines, "\n"), "full_text_json": string(js),
			"word_count": words, "speaker_count": len(who)}).Error
	})
	if err != nil {
		log.Warnf("Live transcription couldn't save the transcript: %v", err)
		return
	}
	var rec models.CallRecording
	if db.Where("tenant_id = ? AND call_uuid = ?", ls.s.TenantID, ls.s.CallUUID).First(&rec).Error != nil {
		return // no recording (yet): the CDR links it when there is one
	}
	if models.LinkLiveTranscript(db, &rec) {
		return
	}
	if _, err := Enqueue(db, Request{TenantID: rec.TenantID, SourceType: models.AISourceRecording,
		SourceID: rec.ID, Trigger: models.AITriggerAutomatic}); err != nil {
		log.Warnf("Couldn't queue the recording's transcript: %v", err)
	}
}
