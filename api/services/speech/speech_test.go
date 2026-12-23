package speech

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"
)

type seen struct {
	path, query, auth, apiKey, xi, ctype string
	form                                 map[string]string
	file                                 []byte
	body                                 []byte
}

func fake(t *testing.T, status int, answer string, got *seen) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.query, got.ctype = r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type")
		got.auth, got.apiKey, got.xi = r.Header.Get("Authorization"), r.Header.Get("api-key"), r.Header.Get("xi-api-key")
		if strings.HasPrefix(got.ctype, "multipart/") {
			r.ParseMultipartForm(1 << 20)
			got.form = map[string]string{}
			for k, v := range r.MultipartForm.Value {
				got.form[k] = v[0]
			}
			if f, _, err := r.FormFile("file"); err == nil {
				got.file, _ = io.ReadAll(f)
			}
		} else {
			got.body, _ = io.ReadAll(r.Body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
}

func profile(format, base string) *models.SpeechProfile {
	return &models.SpeechProfile{Format: format, BaseURL: base, APIKeyEncrypted: models.SealSecret("k123"), TimeoutSec: 10, MaxFileMB: 1}
}

var audio = Audio{Name: "msg.wav", ContentType: "audio/wav", Data: []byte("RIFFdata")}

func TestOpenAIFormat(t *testing.T) {
	var got seen
	srv := fake(t, 200, `{"text":" Call me back. ","language":"english","duration":4.7,"segments":[{"start":0,"end":2.1,"text":" Call me"},{"start":2.1,"end":4.7,"text":" back."}]}`, &got)
	defer srv.Close()
	tr, _ := New(profile(models.SpeechFormatOpenAI, srv.URL+"/v1/"))
	r, err := tr.Transcribe(context.Background(), audio)
	if err != nil || r.Text != "Call me back." || r.Language != "english" || r.DurationSec != 4.7 || len(r.Segments) != 2 || r.Segments[0].Text != "Call me" {
		t.Fatalf("%+v %v", r, err)
	}
	if got.path != "/v1/audio/transcriptions" || got.auth != "Bearer k123" || got.form["model"] != "whisper-1" ||
		got.form["response_format"] != "verbose_json" || string(got.file) != "RIFFdata" || got.form["language"] != "" {
		t.Fatalf("request %+v", got)
	}

	// Azure's header, a language and model, and the error body.
	p := profile(models.SpeechFormatOpenAI, srv.URL)
	p.AuthHeader, p.Language, p.Model = "api-key", "en", "gpt-4o-transcribe"
	tr, _ = New(p)
	tr.Transcribe(context.Background(), audio)
	if got.apiKey != "k123" || got.auth != "" || got.form["language"] != "en" || got.form["model"] != "gpt-4o-transcribe" {
		t.Fatalf("azure %+v", got)
	}
	srv2 := fake(t, 401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`, &got)
	defer srv2.Close()
	tr, _ = New(profile(models.SpeechFormatOpenAI, srv2.URL))
	_, err = tr.Transcribe(context.Background(), audio)
	e, ok := err.(*Error)
	if !ok || e.Status != 401 || !e.Permanent() || !strings.Contains(err.Error(), "Incorrect API key") {
		t.Fatalf("error %v", err)
	}
}

func TestDeepgramFormat(t *testing.T) {
	var got seen
	srv := fake(t, 200, `{"metadata":{"duration":4.7},"results":{"channels":[{"detected_language":"en","alternatives":[{"transcript":"Call me back."}]}],
		"utterances":[{"start":0.1,"end":4.6,"speaker":0,"transcript":"Call me back."}]}}`, &got)
	defer srv.Close()
	tr, _ := New(profile(models.SpeechFormatDeepgram, srv.URL))
	r, err := tr.Transcribe(context.Background(), audio)
	if err != nil || r.Text != "Call me back." || r.Language != "en" || r.DurationSec != 4.7 || len(r.Segments) != 1 || r.Segments[0].Speaker != "speaker 1" {
		t.Fatalf("%+v %v", r, err)
	}
	if got.path != "/listen" || got.auth != "Token k123" || got.ctype != "audio/wav" || string(got.body) != "RIFFdata" ||
		!strings.Contains(got.query, "model=nova-3") || !strings.Contains(got.query, "detect_language=true") {
		t.Fatalf("request %+v", got)
	}
	srv2 := fake(t, 429, `{"err_code":"TOO_MANY_REQUESTS","err_msg":"Too many requests"}`, &got)
	defer srv2.Close()
	tr, _ = New(profile(models.SpeechFormatDeepgram, srv2.URL))
	_, err = tr.Transcribe(context.Background(), audio)
	if e, ok := err.(*Error); !ok || e.Permanent() || !strings.Contains(err.Error(), "Too many requests") {
		t.Fatalf("error %v", err)
	}
}

func TestElevenLabsFormat(t *testing.T) {
	var got seen
	srv := fake(t, 200, `{"language_code":"eng","text":"Hello there. Call me back.","words":[
		{"text":"Hello","start":0,"end":0.4,"type":"word","speaker_id":"speaker_0"},{"text":" ","type":"spacing","speaker_id":"speaker_0"},
		{"text":"there.","start":0.5,"end":0.9,"type":"word","speaker_id":"speaker_0"},{"text":" ","type":"spacing"},
		{"text":"(laughs)","start":1,"end":1.2,"type":"audio_event"},
		{"text":"Call","start":1.3,"end":1.5,"type":"word","speaker_id":"speaker_1"},{"text":" ","type":"spacing"},
		{"text":"me","start":1.5,"end":1.6,"type":"word","speaker_id":"speaker_1"},{"text":" ","type":"spacing"},
		{"text":"back.","start":1.6,"end":2,"type":"word","speaker_id":"speaker_1"}]}`, &got)
	defer srv.Close()
	tr, _ := New(profile(models.SpeechFormatElevenLabs, srv.URL))
	r, err := tr.Transcribe(context.Background(), audio)
	if err != nil || r.Text != "Hello there. Call me back." || r.Language != "eng" || r.DurationSec != 2 || len(r.Segments) != 2 ||
		r.Segments[0].Text != "Hello there." || r.Segments[1].Text != "Call me back." || r.Segments[1].Speaker != "speaker 1" || r.Segments[1].Start != 1.3 {
		t.Fatalf("%+v %v", r, err)
	}
	if got.path != "/speech-to-text" || got.xi != "k123" || got.form["model_id"] != "scribe_v1" || string(got.file) != "RIFFdata" {
		t.Fatalf("request %+v", got)
	}
	srv2 := fake(t, 422, `{"detail":{"status":"invalid_file","message":"The file is not audio"}}`, &got)
	defer srv2.Close()
	tr, _ = New(profile(models.SpeechFormatElevenLabs, srv2.URL))
	if _, err = tr.Transcribe(context.Background(), audio); err == nil || !strings.Contains(err.Error(), "not audio") {
		t.Fatalf("error %v", err)
	}
}

func TestLimitsAndDefaults(t *testing.T) {
	tr, _ := New(profile(models.SpeechFormatOpenAI, "http://127.0.0.1:1"))
	if _, err := tr.Transcribe(context.Background(), Audio{Data: make([]byte, 2<<20)}); err != ErrTooLarge {
		t.Fatalf("size: %v", err)
	}
	if _, err := tr.Transcribe(context.Background(), Audio{}); err == nil {
		t.Fatal("empty audio")
	}
	if _, err := tr.Transcribe(context.Background(), audio); err == nil || !strings.Contains(err.Error(), "couldn't reach") {
		t.Fatalf("unreachable: %v", err)
	}
	if _, err := tr.Transcribe(context.Background(), audio); strings.Contains(err.Error(), "Post ") {
		t.Fatalf("raw error: %v", err)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(1500 * time.Millisecond) }))
	defer slow.Close()
	p := profile(models.SpeechFormatOpenAI, slow.URL)
	p.TimeoutSec = 1
	tr, _ = New(p)
	if _, err := tr.Transcribe(context.Background(), audio); err == nil || err.Error() != "the provider didn't answer within 1 seconds" {
		t.Fatalf("timeout: %v", err)
	}
	if _, err := New(&models.SpeechProfile{Format: "nope"}); err == nil {
		t.Fatal("unknown format")
	}
	if len(Sample) < 10000 || string(Sample[:4]) != "RIFF" {
		t.Fatal("sample missing")
	}
	if contentType("a.MP3") != "audio/mpeg" || contentType("a.wav") != "audio/wav" {
		t.Fatal("content types")
	}
}
