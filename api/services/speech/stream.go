package speech

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	"github.com/gorilla/websocket"
)

// Streaming transcription: audio goes to the provider as it's spoken and
// text comes back while it's said. A session is one utterance of one
// speaker (16 kHz mono): Write its audio as it comes, Commit when it ends,
// and read Events until one is Final. Checked against each provider's
// documentation in December 2026 (docs/LIVE_TRANSCRIPTION_DESIGN.md L6).

// StreamRate is the sample rate sessions take.
const StreamRate = 16000

// Streamer opens streaming sessions.
type Streamer interface {
	Open(ctx context.Context) (StreamSession, error)
}

// StreamSession is one utterance's connection.
type StreamSession interface {
	// Write sends audio: 16 kHz mono samples.
	Write(pcm []int16) error
	// Commit says the utterance has ended; its final text follows.
	Commit() error
	// Events gives the text so far (the whole utterance's, each time) and
	// then a Final one; it's closed after that, or on an error.
	Events() <-chan StreamEvent
	// Close ends the session, whatever its state.
	Close() error
}

// StreamEvent is the utterance's text as the provider has it.
type StreamEvent struct {
	Text  string
	Final bool
	Err   error
}

// CanStream reports whether a format has a streaming interface.
func CanStream(format string) bool {
	switch format {
	case models.SpeechFormatDeepgram, models.SpeechFormatOpenAI, models.SpeechFormatElevenLabs:
		return true
	}
	return false
}

// LiveFormat is the API format a profile streams live calls in.
func LiveFormat(p *models.SpeechProfile) string {
	if p.LiveFormat != "" {
		return p.LiveFormat
	}
	return p.Format
}

// NewStreamer makes the streamer for a profile set to stream live calls.
func NewStreamer(p *models.SpeechProfile) (Streamer, error) {
	format := LiveFormat(p)
	if !CanStream(format) {
		return nil, fmt.Errorf("the %s format can't stream", format)
	}
	base, model := defaults(format)
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	if p.LiveModel != "" {
		model = p.LiveModel
	} else if p.Model != "" && format == p.Format {
		model = p.Model // another format's models have other names
	}
	authHeader := p.AuthHeader
	if format != models.SpeechFormatOpenAI {
		authHeader = ""
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("the profile's address isn't a URL")
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	d := &websocket.Dialer{HandshakeTimeout: 10 * time.Second, Proxy: nil}
	if p.TenantID != nil {
		d.NetDialContext = egress.DialContext // a tenant's own provider can't reach our network
	} else {
		d.Proxy = http.ProxyFromEnvironment
	}
	c := streamConfig{base: u, key: models.OpenSecret(p.APIKeyEncrypted), authHeader: authHeader,
		model: model, language: p.Language, dialer: d}
	switch format {
	case models.SpeechFormatDeepgram:
		return &deepgramStream{streamConfig: c, own: p.BaseURL != ""}, nil
	case models.SpeechFormatOpenAI:
		return &openAIStream{c}, nil
	}
	return &elevenLabsStream{c}, nil
}

type streamConfig struct {
	base                             *url.URL
	key, authHeader, model, language string
	dialer                           *websocket.Dialer
}

// dial opens the provider's socket at path with query q, with auth (the
// profile's own header, if it names one, else the format's).
func (c *streamConfig) dial(ctx context.Context, path string, q url.Values, header, scheme string) (*websocket.Conn, error) {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = q.Encode()
	h := http.Header{}
	if c.key != "" {
		switch {
		case c.authHeader != "":
			h.Set(c.authHeader, c.key)
		case header != "":
			h.Set(header, scheme+c.key)
		}
	}
	conn, resp, err := c.dialer.DialContext(ctx, u.String(), h)
	if err != nil {
		if resp != nil {
			msg := resp.Status
			if e := resp.Header.Get("dg-error"); e != "" {
				msg += ": " + e
			}
			return nil, &Error{Status: resp.StatusCode, Msg: "the provider refused the stream: " + msg}
		}
		return nil, &Error{Msg: "couldn't reach the provider: " + err.Error()}
	}
	conn.SetReadLimit(1 << 20)
	return conn, nil
}

func le16(pcm []int16) []byte {
	b := make([]byte, len(pcm)*2)
	for i, x := range pcm {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(x))
	}
	return b
}

// session is what the formats share: a socket, a writer lock, and the
// events channel fed by a reader goroutine.
type session struct {
	conn   *websocket.Conn
	wmu    sync.Mutex
	events chan StreamEvent
	once   sync.Once
}

func newSession(conn *websocket.Conn) *session {
	return &session{conn: conn, events: make(chan StreamEvent, 32)}
}

func (s *session) send(kind int, b []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteMessage(kind, b)
}

func (s *session) sendJSON(v interface{}) error {
	b, _ := json.Marshal(v)
	return s.send(websocket.TextMessage, b)
}

func (s *session) Events() <-chan StreamEvent { return s.events }

func (s *session) Close() error {
	var err error
	s.once.Do(func() { err = s.conn.Close() })
	return err
}

// read runs fn on each text message until it says the session is done or
// the socket ends, then closes events. Text so far is passed on (latest
// wins when the reader is slow).
func (s *session) read(fn func(msg []byte) (ev *StreamEvent, done bool)) {
	defer close(s.events)
	defer s.Close()
	for {
		s.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		kind, msg, err := s.conn.ReadMessage()
		if err != nil {
			s.emit(StreamEvent{Err: &Error{Msg: "the stream ended: " + err.Error()}})
			return
		}
		if kind != websocket.TextMessage {
			continue
		}
		ev, done := fn(msg)
		if ev != nil {
			s.emit(*ev)
		}
		if done {
			return
		}
	}
}

func (s *session) emit(ev StreamEvent) {
	if ev.Final || ev.Err != nil {
		select { // the last event: wait for the reader, but not forever
		case s.events <- ev:
		case <-time.After(30 * time.Second):
		}
		return
	}
	select {
	case s.events <- ev:
	default: // a slow reader misses partial text, never the final
	}
}

func joinText(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// ---- Deepgram: wss {base}/listen, binary linear16 ----

type deepgramStream struct {
	streamConfig
	own    bool        // a server of the operator's, which may want the key as a Bearer token
	bearer atomic.Bool // it does
}

type deepgramSession struct{ *session }

func (d *deepgramStream) Open(ctx context.Context) (StreamSession, error) {
	q := url.Values{"model": {d.model}, "encoding": {"linear16"}, "sample_rate": {fmt.Sprint(StreamRate)},
		"channels": {"1"}, "interim_results": {"true"}, "punctuate": {"true"}, "smart_format": {"true"}}
	if d.language != "" {
		q.Set("language", d.language)
	}
	scheme := "Token "
	if d.bearer.Load() {
		scheme = "Bearer "
	}
	conn, err := d.dial(ctx, "/listen", q, "Authorization", scheme)
	var refused *Error
	if d.own && scheme == "Token " && errors.As(err, &refused) && refused.Status == http.StatusUnauthorized {
		if conn, err = d.dial(ctx, "/listen", q, "Authorization", "Bearer "); err == nil {
			d.bearer.Store(true)
		}
	}
	if err != nil {
		return nil, err
	}
	s := &deepgramSession{newSession(conn)}
	var final []string // is_final pieces so far
	go s.read(func(msg []byte) (*StreamEvent, bool) {
		var m struct {
			Type    string `json:"type"`
			IsFinal bool   `json:"is_final"`
			Channel struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
				} `json:"alternatives"`
			} `json:"channel"`
			Description string `json:"description"`
		}
		if json.Unmarshal(msg, &m) != nil {
			return nil, false
		}
		switch m.Type {
		case "Results":
			text := ""
			if len(m.Channel.Alternatives) > 0 {
				text = m.Channel.Alternatives[0].Transcript
			}
			if m.IsFinal {
				final = append(final, text)
				return &StreamEvent{Text: joinText(final...)}, false
			}
			return &StreamEvent{Text: joinText(append(append([]string(nil), final...), text)...)}, false
		case "Metadata": // sent after CloseStream, once the last results are out
			return &StreamEvent{Text: joinText(final...), Final: true}, true
		case "Error":
			return &StreamEvent{Err: &Error{Msg: "the provider said: " + m.Description}}, true
		}
		return nil, false
	})
	return s, nil
}

func (s *deepgramSession) Write(pcm []int16) error {
	return s.send(websocket.BinaryMessage, le16(pcm))
}

// Commit asks for the rest: Deepgram finishes the audio it has, sends the
// last results and Metadata, and closes.
func (s *deepgramSession) Commit() error {
	return s.sendJSON(map[string]string{"type": "CloseStream"})
}

// ---- ElevenLabs: wss {base}/speech-to-text/realtime, base64 JSON chunks ----

type elevenLabsStream struct{ streamConfig }

type elevenLabsSession struct {
	*session
	held []int16 // the last chunk, sent with commit when the utterance ends
}

func (e *elevenLabsStream) Open(ctx context.Context) (StreamSession, error) {
	model := e.model
	if !strings.Contains(model, "realtime") && !strings.Contains(model, "live") {
		model = "scribe_v2_realtime" // the batch models don't stream
	}
	q := url.Values{"model_id": {model}, "audio_format": {fmt.Sprintf("pcm_%d", StreamRate)}, "commit_strategy": {"manual"}}
	if e.language != "" {
		q.Set("language_code", e.language)
	}
	conn, err := e.dial(ctx, "/speech-to-text/realtime", q, "xi-api-key", "")
	if err != nil {
		return nil, err
	}
	s := &elevenLabsSession{session: newSession(conn)}
	go s.read(func(msg []byte) (*StreamEvent, bool) {
		var m struct {
			Type  string `json:"message_type"`
			Text  string `json:"text"`
			Error string `json:"error"`
		}
		if json.Unmarshal(msg, &m) != nil {
			return nil, false
		}
		switch m.Type {
		case "partial_transcript":
			return &StreamEvent{Text: strings.TrimSpace(m.Text)}, false
		case "committed_transcript", "committed_transcript_with_timestamps":
			return &StreamEvent{Text: strings.TrimSpace(m.Text), Final: true}, true
		case "session_started", "warning", "keyterms_updated":
			return nil, false
		}
		if m.Error != "" {
			return &StreamEvent{Err: &Error{Msg: "the provider said (" + m.Type + "): " + m.Error}}, true
		}
		return nil, false
	})
	return s, nil
}

func (s *elevenLabsSession) chunk(pcm []int16, commit bool) error {
	return s.sendJSON(map[string]interface{}{"message_type": "input_audio_chunk",
		"audio_base_64": base64.StdEncoding.EncodeToString(le16(pcm)), "commit": commit, "sample_rate": StreamRate})
}

func (s *elevenLabsSession) Write(pcm []int16) error {
	prev := s.held
	s.held = append([]int16(nil), pcm...)
	if prev == nil {
		return nil
	}
	return s.chunk(prev, false)
}

func (s *elevenLabsSession) Commit() error {
	if s.held == nil {
		return errors.New("no audio to commit")
	}
	err := s.chunk(s.held, true)
	s.held = nil
	return err
}

// ---- OpenAI: wss {base}/realtime?intent=transcription, 24 kHz PCM ----

type openAIStream struct{ streamConfig }

type openAISession struct {
	*session
	up resampler
}

// openAIRate is the only PCM rate a transcription session takes.
const openAIRate = 24000

func (o *openAIStream) Open(ctx context.Context) (StreamSession, error) {
	model := o.model
	if model == "" || model == "whisper-1" {
		model = "gpt-live-transcribe" // whisper-1 is the batch model
	}
	conn, err := o.dial(ctx, "/realtime", url.Values{"intent": {"transcription"}}, "Authorization", "Bearer ")
	if err != nil {
		return nil, err
	}
	s := &openAISession{session: newSession(conn)}
	tr := map[string]interface{}{"model": model}
	if o.language != "" {
		if model == "gpt-live-transcribe" {
			tr["languages"] = []string{o.language}
		} else {
			tr["language"] = o.language
		}
	}
	if err := s.sendJSON(map[string]interface{}{"type": "session.update", "session": map[string]interface{}{
		"type": "transcription", "audio": map[string]interface{}{"input": map[string]interface{}{
			"format":         map[string]interface{}{"type": "audio/pcm", "rate": openAIRate},
			"transcription":  tr,
			"turn_detection": nil, // we say where the utterance ends
		}}}}); err != nil {
		s.Close()
		return nil, &Error{Msg: "couldn't set up the stream: " + err.Error()}
	}
	text := ""
	go s.read(func(msg []byte) (*StreamEvent, bool) {
		var m struct {
			Type       string `json:"type"`
			Delta      string `json:"delta"`
			Transcript string `json:"transcript"`
			Error      struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msg, &m) != nil {
			return nil, false
		}
		switch m.Type {
		case "conversation.item.input_audio_transcription.delta":
			text += m.Delta
			return &StreamEvent{Text: strings.TrimSpace(text)}, false
		case "conversation.item.input_audio_transcription.completed":
			return &StreamEvent{Text: strings.TrimSpace(m.Transcript), Final: true}, true
		case "conversation.item.input_audio_transcription.failed", "error":
			return &StreamEvent{Err: &Error{Msg: "the provider said: " + m.Error.Message}}, true
		}
		return nil, false
	})
	return s, nil
}

func (s *openAISession) Write(pcm []int16) error {
	return s.sendJSON(map[string]string{"type": "input_audio_buffer.append",
		"audio": base64.StdEncoding.EncodeToString(le16(s.up.up(pcm)))})
}

func (s *openAISession) Commit() error {
	return s.sendJSON(map[string]string{"type": "input_audio_buffer.commit"})
}

// resampler turns 16 kHz into 24 kHz by linear interpolation, carrying the
// last sample across calls so frames join without a click.
type resampler struct {
	last  int16
	phase int // output samples so far, mod 3
	have  bool
}

// up makes three samples for every two: at each output point j (in input
// samples, j*2/3) it interpolates between the input samples either side.
func (r *resampler) up(in []int16) []int16 {
	if len(in) == 0 {
		return nil
	}
	src := in
	if r.have {
		src = append([]int16{r.last}, in...)
	}
	out := make([]int16, 0, len(in)*3/2+2)
	// pos counts in thirds of an input sample, from src[0].
	start := 0
	if r.have {
		start = r.phase
	}
	pos := start
	for ; pos/3+1 < len(src); pos += 2 {
		i, frac := pos/3, pos%3
		a, b := float64(src[i]), float64(src[i+1])
		out = append(out, int16(a+(b-a)*float64(frac)/3))
	}
	// Carry the last input sample, and where the next output falls past it.
	r.last, r.have = src[len(src)-1], true
	r.phase = pos - 3*(len(src)-1)
	return out
}
