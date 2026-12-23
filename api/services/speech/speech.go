// Package speech turns audio into text through a speech provider
// profile. There is one adapter per API format (OpenAI, Deepgram,
// ElevenLabs); a profile's base URL points it at the vendor or at a
// self-hosted server that speaks the same API.
package speech

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"callsign/models"
	"callsign/utils/egress"
)

// Sample is a short spoken sentence for the Test button.
//
//go:embed sample.wav
var Sample []byte

// SampleText is what Sample says.
const SampleText = "This is a CallSign transcription test. Please call me back about room twelve."

// Segment is a stretch of speech.
type Segment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker,omitempty"`
	Text    string  `json:"text"`
}

// Result is a transcript.
type Result struct {
	Text        string    `json:"text"`
	Language    string    `json:"language,omitempty"`
	DurationSec float64   `json:"duration_sec,omitempty"`
	Segments    []Segment `json:"segments,omitempty"`
}

// Audio is the audio to transcribe.
type Audio struct {
	Name        string // file name sent to the provider ("message.wav")
	ContentType string
	Data        []byte
}

// FileAudio reads a local audio file.
func FileAudio(path string) (Audio, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Audio{}, err
	}
	return Audio{Name: filepath.Base(path), ContentType: contentType(path), Data: b}, nil
}

func contentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	}
	return "audio/wav"
}

// Transcriber is one API format.
type Transcriber interface {
	Transcribe(ctx context.Context, a Audio) (*Result, error)
}

// Error is a provider's refusal: its HTTP status and message.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return e.Msg
	}
	return fmt.Sprintf("the provider answered %d: %s", e.Status, e.Msg)
}

// Permanent reports whether retrying can't help (bad key, bad request).
func (e *Error) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != 408 && e.Status != 429
}

// ErrTooLarge is audio over the profile's size limit.
var ErrTooLarge = errors.New("the audio is larger than the profile's size limit")

// Formats are the API formats, with their default address and model.
var Formats = []struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	DefaultURL   string `json:"default_url"`
	DefaultModel string `json:"default_model"`
	Covers       string `json:"covers"`
}{
	{models.SpeechFormatOpenAI, "OpenAI-compatible", "https://api.openai.com/v1", "whisper-1",
		"OpenAI, Azure OpenAI, and self-hosted Whisper servers (faster-whisper, Speaches, LocalAI)"},
	{models.SpeechFormatDeepgram, "Deepgram", "https://api.deepgram.com/v1", "nova-3", "Deepgram cloud or self-hosted"},
	{models.SpeechFormatElevenLabs, "ElevenLabs", "https://api.elevenlabs.io/v1", "scribe_v1", "ElevenLabs Scribe"},
}

// KnownFormat reports whether f is a format.
func KnownFormat(f string) bool {
	for _, x := range Formats {
		if x.Key == f {
			return true
		}
	}
	return false
}

func defaults(format string) (url, model string) {
	for _, x := range Formats {
		if x.Key == format {
			return x.DefaultURL, x.DefaultModel
		}
	}
	return "", ""
}

// Host is where a profile sends audio ("api.deepgram.com"), for the pages
// that say so.
func Host(p *models.SpeechProfile) string {
	base, _ := defaults(p.Format)
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return base
}

// httpClient is a profile's HTTP client. A tenant's own provider goes
// through the egress guard, so it can't reach the operator's network.
func httpClient(tenantOwned bool, timeout time.Duration) *http.Client {
	if tenantOwned {
		return egress.Client(timeout)
	}
	return &http.Client{Timeout: timeout}
}

// config is a profile ready to call.
type config struct {
	base, key, authHeader, model, language string
	maxBytes                               int
	client                                 *http.Client
}

// New makes the transcriber for a profile.
func New(p *models.SpeechProfile) (Transcriber, error) {
	base, model := defaults(p.Format)
	if base == "" {
		return nil, fmt.Errorf("unknown format %q", p.Format)
	}
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	if p.Model != "" {
		model = p.Model
	}
	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	c := config{base: strings.TrimRight(base, "/"), key: models.OpenSecret(p.APIKeyEncrypted), authHeader: p.AuthHeader,
		model: model, language: p.Language, maxBytes: p.MaxFileMB << 20, client: httpClient(p.TenantID != nil, timeout)}
	switch p.Format {
	case models.SpeechFormatOpenAI:
		return &openAI{c}, nil
	case models.SpeechFormatDeepgram:
		return &deepgram{c}, nil
	}
	return &elevenLabs{c}, nil
}

func (c *config) check(a Audio) error {
	if len(a.Data) == 0 {
		return errors.New("the audio is empty")
	}
	if c.maxBytes > 0 && len(a.Data) > c.maxBytes {
		return ErrTooLarge
	}
	return nil
}

// do sends a request and decodes a 2xx JSON answer into out.
func (c *config) do(req *http.Request, out interface{}) error {
	resp, err := c.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			if ue.Timeout() {
				return &Error{Msg: fmt.Sprintf("the provider didn't answer within %d seconds", int(c.client.Timeout.Seconds()))}
			}
			err = ue.Err
		}
		return &Error{Msg: "couldn't reach the provider: " + err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		return &Error{Status: resp.StatusCode, Msg: errorMessage(body, resp.Status)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &Error{Status: resp.StatusCode, Msg: "the answer isn't the expected JSON"}
	}
	return nil
}

// errorMessage pulls the message out of the formats' error bodies:
// {"error":{"message"}}, {"err_msg"}, {"detail":{"message"}} or text.
func errorMessage(body []byte, status string) string {
	var e struct {
		Error  json.RawMessage `json:"error"`
		ErrMsg string          `json:"err_msg"`
		Detail json.RawMessage `json:"detail"`
		Msg    string          `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil {
		for _, raw := range []json.RawMessage{e.Error, e.Detail} {
			var o struct {
				Message string `json:"message"`
			}
			var s string
			if json.Unmarshal(raw, &o) == nil && o.Message != "" {
				return o.Message
			}
			if json.Unmarshal(raw, &s) == nil && s != "" {
				return s
			}
		}
		if e.ErrMsg != "" {
			return e.ErrMsg
		}
		if e.Msg != "" {
			return e.Msg
		}
	}
	if t := strings.TrimSpace(string(body)); t != "" && len(t) < 300 && !strings.HasPrefix(t, "<") {
		return t
	}
	return status
}
