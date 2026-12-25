package transcription

import "math"

// Utterance cutting for live transcription: a simple energy detector per
// track. Speech is a 20 ms frame well above the track's noise floor; an
// utterance ends after a pause or at a length limit, and keeps a little
// audio either side so words aren't clipped.
const (
	vadRate        = 16000
	vadFrame       = vadRate / 50 // 20 ms
	vadPauseFrames = 30           // 600 ms of quiet ends an utterance
	vadMaxFrames   = 15 * 50      // 15 s at most
	vadMinSpeech   = 15           // 300 ms of speech, or it's a click or a cough
	vadPreRoll     = 10           // 200 ms kept before the first speech frame
	vadMinRMS      = 300.0        // never speech below this (about -40 dBFS)
	vadOverFloor   = 3.0          // speech is this many times the noise floor
)

// utterance is a stretch of speech in one track, with its place in the
// stream in seconds.
type utterance struct {
	start, end float64
	pcm        []int16
}

func (u utterance) secs() float64 { return float64(len(u.pcm)) / vadRate }

// vad cuts one track into utterances.
type vad struct {
	floor   float64
	pos     int64   // samples seen
	frame   []int16 // the frame being filled
	pre     [][]int16
	cur     []int16 // the utterance so far (nil when none)
	curAt   int64   // sample where it starts
	speech  int     // speech frames in it
	quiet   int     // quiet frames since the last speech frame
	frames  int     // frames in it
	emitted func(utterance)

	// For streaming: began gets an utterance's audio so far once it has
	// enough speech to count (so a click never opens a session), and more
	// each frame after that, until emitted ends it.
	began func(start float64, pcm []int16)
	more  func(pcm []int16)
	begun bool
}

func newVAD(emit func(utterance)) *vad {
	return &vad{emitted: emit, frame: make([]int16, 0, vadFrame)}
}

// write takes samples; complete utterances go to emit.
func (v *vad) write(pcm []int16) {
	for len(pcm) > 0 {
		n := vadFrame - len(v.frame)
		if n > len(pcm) {
			n = len(pcm)
		}
		v.frame = append(v.frame, pcm[:n]...)
		pcm = pcm[n:]
		if len(v.frame) == vadFrame {
			v.onFrame(v.frame)
			v.frame = make([]int16, 0, vadFrame)
		}
	}
}

func rms(f []int16) float64 {
	var s float64
	for _, x := range f {
		s += float64(x) * float64(x)
	}
	return math.Sqrt(s / float64(len(f)))
}

func (v *vad) onFrame(f []int16) {
	at := v.pos
	v.pos += int64(len(f))
	r := rms(f)
	speech := r >= vadMinRMS && (v.floor == 0 || r >= v.floor*vadOverFloor)
	// The floor drops to any quieter frame at once. It rises with louder
	// quiet quickly, and under "speech" slowly (about 7 s to halve the
	// gap): speech dips between syllables and so keeps pulling the floor
	// down, while steady noise or a loud room soon becomes the floor.
	switch {
	case v.floor == 0 && speech:
		v.floor = vadMinRMS / vadOverFloor // the stream began loud
	case v.floor == 0 || r < v.floor:
		v.floor = math.Max(r, 30)
	case !speech:
		v.floor += (r - v.floor) * 0.05
	default:
		v.floor += (r - v.floor) * 0.002
	}

	if v.cur == nil {
		if !speech {
			v.pre = append(v.pre, f)
			if len(v.pre) > vadPreRoll {
				v.pre = v.pre[1:]
			}
			return
		}
		v.curAt = at - int64(len(v.pre)*vadFrame)
		v.cur = make([]int16, 0, vadRate*2)
		for _, p := range v.pre {
			v.cur = append(v.cur, p...)
		}
		v.pre = nil
		v.speech, v.quiet, v.frames = 0, 0, len(v.cur)/vadFrame
	}
	v.cur = append(v.cur, f...)
	v.frames++
	if speech {
		v.speech++
		v.quiet = 0
	} else {
		v.quiet++
	}
	switch {
	case v.began == nil:
	case v.begun:
		v.more(f)
	case v.speech >= vadMinSpeech:
		v.begun = true
		v.began(float64(v.curAt)/vadRate, append([]int16(nil), v.cur...))
	}
	if v.quiet >= vadPauseFrames || v.frames >= vadMaxFrames {
		v.cut()
	}
}

// cut ends the current utterance, if it had enough speech.
func (v *vad) cut() {
	if v.cur == nil {
		return
	}
	u := utterance{start: float64(v.curAt) / vadRate, pcm: v.cur}
	// Keep a third of the pause after the last word; drop the rest.
	if drop := (v.quiet - vadPauseFrames/3) * vadFrame; drop > 0 && drop < len(u.pcm) {
		u.pcm = u.pcm[:len(u.pcm)-drop]
	}
	u.end = u.start + u.secs()
	ok := v.speech >= vadMinSpeech
	v.cur, v.speech, v.quiet, v.frames, v.begun = nil, 0, 0, 0, false
	if ok {
		v.emitted(u)
	}
}

// flush ends the track: what's left becomes a last utterance.
func (v *vad) flush() {
	if len(v.frame) > 0 && v.cur != nil {
		v.cur = append(v.cur, v.frame...)
	}
	v.frame = v.frame[:0]
	v.cut()
}
