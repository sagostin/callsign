package speech

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"

	"github.com/gorilla/websocket"
)

// standIn is a provider's streaming socket: serve gets each connection, and
// what it saw is kept for the test.
type standIn struct {
	mu      sync.Mutex
	path    string
	query   string
	header  http.Header
	texts   []string // text frames from the client
	binary  int      // bytes of binary frames
	samples int      // samples sent, by any format
}

func (si *standIn) start(t *testing.T, serve func(c *websocket.Conn, si *standIn)) string {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		si.mu.Lock()
		si.path, si.query, si.header = r.URL.Path, r.URL.RawQuery, r.Header.Clone()
		si.mu.Unlock()
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		serve(c, si)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (si *standIn) saw(kind int, msg []byte) {
	si.mu.Lock()
	defer si.mu.Unlock()
	if kind == websocket.BinaryMessage {
		si.binary += len(msg)
	} else {
		si.texts = append(si.texts, string(msg))
	}
}

func streamProfile(format, base string) *models.SpeechProfile {
	return &models.SpeechProfile{Format: format, BaseURL: base + "/v1", APIKeyEncrypted: models.SealSecret("sekret"),
		Language: "en", Enabled: true}
}

// run streams 200 ms of audio in 20 ms frames, commits, and returns the
// events until the session ends.
func run(t *testing.T, p *models.SpeechProfile) []StreamEvent {
	t.Helper()
	st, err := NewStreamer(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := st.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 10; i++ {
		if err := s.Write(make([]int16, 320)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
	var out []StreamEvent
	for ev := range s.Events() {
		out = append(out, ev)
	}
	return out
}

func last(evs []StreamEvent) StreamEvent {
	if len(evs) == 0 {
		return StreamEvent{}
	}
	return evs[len(evs)-1]
}

func TestDeepgramStream(t *testing.T) {
	si := &standIn{}
	base := si.start(t, func(c *websocket.Conn, si *standIn) {
		for {
			kind, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			si.saw(kind, msg)
			if kind == websocket.BinaryMessage && si.binary == 640*3 {
				c.WriteJSON(map[string]interface{}{"type": "Results", "is_final": false,
					"channel": map[string]interface{}{"alternatives": []map[string]string{{"transcript": "hello"}}}})
				c.WriteJSON(map[string]interface{}{"type": "Results", "is_final": true,
					"channel": map[string]interface{}{"alternatives": []map[string]string{{"transcript": "Hello there."}}}})
			}
			if strings.Contains(string(msg), `"CloseStream"`) {
				c.WriteJSON(map[string]interface{}{"type": "Results", "is_final": true, "from_finalize": true,
					"channel": map[string]interface{}{"alternatives": []map[string]string{{"transcript": "How are you?"}}}})
				c.WriteJSON(map[string]interface{}{"type": "Metadata", "duration": 0.2, "channels": 1})
				return
			}
		}
	})
	evs := run(t, streamProfile(models.SpeechFormatDeepgram, base))
	if f := last(evs); !f.Final || f.Text != "Hello there. How are you?" {
		t.Fatalf("events: %+v", evs)
	}
	if evs[0].Text != "hello" || evs[0].Final {
		t.Fatalf("first partial: %+v", evs[0])
	}
	q := si.query
	for _, want := range []string{"encoding=linear16", "sample_rate=16000", "channels=1", "interim_results=true", "model=nova-3", "language=en"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %s", q, want)
		}
	}
	if si.path != "/v1/listen" || si.header.Get("Authorization") != "Token sekret" || si.binary != 6400 {
		t.Fatalf("path %s, auth %q, %d bytes", si.path, si.header.Get("Authorization"), si.binary)
	}
}

func TestElevenLabsStream(t *testing.T) {
	si := &standIn{}
	base := si.start(t, func(c *websocket.Conn, si *standIn) {
		c.WriteJSON(map[string]string{"message_type": "session_started", "session_id": "s1"})
		for {
			kind, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			si.saw(kind, msg)
			var m struct {
				Audio  string `json:"audio_base_64"`
				Commit bool   `json:"commit"`
				Rate   int    `json:"sample_rate"`
			}
			json.Unmarshal(msg, &m)
			b, _ := base64.StdEncoding.DecodeString(m.Audio)
			si.mu.Lock()
			si.samples += len(b) / 2
			n := len(si.texts)
			si.mu.Unlock()
			if n == 2 {
				c.WriteJSON(map[string]string{"message_type": "partial_transcript", "text": "Hel"})
			}
			if m.Commit {
				c.WriteJSON(map[string]string{"message_type": "committed_transcript", "text": " Hello. "})
				return
			}
		}
	})
	p := streamProfile(models.SpeechFormatElevenLabs, base)
	p.Model = "scribe_v1" // the batch model: streaming uses the realtime one
	evs := run(t, p)
	if f := last(evs); !f.Final || f.Text != "Hello." || evs[0].Text != "Hel" {
		t.Fatalf("events: %+v", evs)
	}
	if si.path != "/v1/speech-to-text/realtime" || si.header.Get("xi-api-key") != "sekret" || si.samples != 3200 ||
		!strings.Contains(si.query, "model_id=scribe_v2_realtime") || !strings.Contains(si.query, "audio_format=pcm_16000") ||
		!strings.Contains(si.query, "commit_strategy=manual") || !strings.Contains(si.query, "language_code=en") {
		t.Fatalf("path %s, key %q, %d samples, query %s", si.path, si.header.Get("xi-api-key"), si.samples, si.query)
	}
	for _, m := range si.texts[:len(si.texts)-1] {
		if strings.Contains(m, `"commit":true`) {
			t.Fatal("committed before the end")
		}
	}
}

func TestOpenAIStream(t *testing.T) {
	si := &standIn{}
	base := si.start(t, func(c *websocket.Conn, si *standIn) {
		for {
			kind, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			si.saw(kind, msg)
			var m struct {
				Type  string `json:"type"`
				Audio string `json:"audio"`
			}
			json.Unmarshal(msg, &m)
			switch m.Type {
			case "input_audio_buffer.append":
				b, _ := base64.StdEncoding.DecodeString(m.Audio)
				si.mu.Lock()
				si.samples += len(b) / 2
				si.mu.Unlock()
			case "input_audio_buffer.commit":
				c.WriteJSON(map[string]string{"type": "input_audio_buffer.committed", "item_id": "i1"})
				c.WriteJSON(map[string]string{"type": "conversation.item.input_audio_transcription.delta", "item_id": "i1", "delta": "Good"})
				c.WriteJSON(map[string]string{"type": "conversation.item.input_audio_transcription.delta", "item_id": "i1", "delta": " morning"})
				c.WriteJSON(map[string]string{"type": "conversation.item.input_audio_transcription.completed", "item_id": "i1", "transcript": "Good morning."})
				return
			}
		}
	})
	p := streamProfile(models.SpeechFormatOpenAI, base) // model empty: whisper-1 by default
	evs := run(t, p)
	if f := last(evs); !f.Final || f.Text != "Good morning." || evs[len(evs)-2].Text != "Good morning" {
		t.Fatalf("events: %+v", evs)
	}
	var setup struct {
		Type    string `json:"type"`
		Session struct {
			Type  string `json:"type"`
			Audio struct {
				Input struct {
					Format struct {
						Type string `json:"type"`
						Rate int    `json:"rate"`
					} `json:"format"`
					Transcription struct {
						Model     string   `json:"model"`
						Languages []string `json:"languages"`
					} `json:"transcription"`
					TurnDetection *json.RawMessage `json:"turn_detection"`
				} `json:"input"`
			} `json:"audio"`
		} `json:"session"`
	}
	json.Unmarshal([]byte(si.texts[0]), &setup)
	in := setup.Session.Audio.Input
	if setup.Type != "session.update" || setup.Session.Type != "transcription" || in.Format.Rate != 24000 ||
		in.Format.Type != "audio/pcm" || in.Transcription.Model != "gpt-live-transcribe" || len(in.Transcription.Languages) != 1 ||
		!strings.Contains(si.texts[0], `"turn_detection":null`) {
		t.Fatalf("setup: %s", si.texts[0])
	}
	// 200 ms at 24 kHz.
	if si.path != "/v1/realtime" || si.query != "intent=transcription" || si.header.Get("Authorization") != "Bearer sekret" ||
		si.samples < 4790 || si.samples > 4800 {
		t.Fatalf("path %s?%s, auth %q, %d samples", si.path, si.query, si.header.Get("Authorization"), si.samples)
	}
}

func TestStreamRefusedAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("dg-error", "Invalid credentials.")
		w.WriteHeader(401)
	}))
	t.Cleanup(srv.Close)
	st, _ := NewStreamer(streamProfile(models.SpeechFormatDeepgram, srv.URL))
	_, err := st.Open(context.Background())
	var se *Error
	if err == nil || !strings.Contains(err.Error(), "Invalid credentials") || !errorsAs(err, &se) || se.Status != 401 {
		t.Fatalf("refused: %v", err)
	}

	si := &standIn{}
	base := si.start(t, func(c *websocket.Conn, _ *standIn) {
		c.WriteJSON(map[string]string{"message_type": "quota_exceeded", "error": "No credits left."})
	})
	st, _ = NewStreamer(streamProfile(models.SpeechFormatElevenLabs, base))
	s, err := st.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ev := <-s.Events()
	if ev.Err == nil || !strings.Contains(ev.Err.Error(), "No credits left.") {
		t.Fatalf("error event: %+v", ev)
	}

	// A tenant's own provider can't be on a private address.
	p := streamProfile(models.SpeechFormatDeepgram, base)
	one := uint(1)
	p.TenantID = &one
	st, _ = NewStreamer(p)
	if _, err := st.Open(context.Background()); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("egress: %v", err)
	}
}

func TestResampler(t *testing.T) {
	var r resampler
	var out []int16
	in := make([]int16, 16000)
	for i := range in {
		in[i] = int16(i)
	}
	for i := 0; i < len(in); i += 317 { // uneven pieces
		end := i + 317
		if end > len(in) {
			end = len(in)
		}
		out = append(out, r.up(in[i:end])...)
	}
	if len(out) < 23990 || len(out) > 24000 {
		t.Fatalf("1 s became %d samples", len(out))
	}
	// A ramp stays a ramp across the pieces: each output step is two
	// thirds of an input step, so 0 or 1.
	for j := 1; j < len(out); j++ {
		d := int(out[j]) - int(out[j-1])
		if d < 0 || d > 1 {
			t.Fatalf("step %d at %d (%d -> %d)", d, j, out[j-1], out[j])
		}
	}
}

func errorsAs(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

// A server that takes uploads in one format and live audio in another, and
// wants its key as a Bearer token either way.
func TestStreamInAnotherFormat(t *testing.T) {
	var auths []string
	var path, model string
	heard := 0
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		path, model = r.URL.Path, r.URL.Query().Get("model")
		if r.Header.Get("Authorization") != "Bearer sekret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			kind, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage {
				heard += len(msg)
				continue
			}
			c.WriteJSON(map[string]interface{}{"type": "Results", "is_final": true,
				"channel": map[string]interface{}{"alternatives": []map[string]string{{"transcript": "Hello."}}}})
			c.WriteJSON(map[string]interface{}{"type": "Metadata"})
			return
		}
	}))
	defer srv.Close()
	p := streamProfile(models.SpeechFormatOpenAI, srv.URL)
	p.Model, p.AuthHeader, p.LiveFormat = "whisper-large", "api-key", models.SpeechFormatDeepgram
	text, err := StreamSample(context.Background(), p)
	if err != nil || text != "Hello." {
		t.Fatalf("%q, %v", text, err)
	}
	if path != "/v1/listen" || model != "nova-3" || strings.Join(auths, ",") != "Token sekret,Bearer sekret" {
		t.Fatalf("path %s, model %s, auth %v", path, model, auths)
	}
	if want := len(samplePCM()) * 2; heard != want || want < 32000*3 {
		t.Fatalf("heard %d bytes of %d", heard, want)
	}
	p.LiveModel = "parakeet"
	st, _ := NewStreamer(p)
	for i := 0; i < 2; i++ { // the second utterance doesn't ask twice
		s, err := st.Open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	if model != "parakeet" || len(auths) != 5 {
		t.Fatalf("model %s, auth %v", model, auths)
	}
	p.APIKeyEncrypted = models.SealSecret("wrong")
	if _, err := StreamSample(context.Background(), p); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong key: %v", err)
	}
}
