package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"callsign/models"
)

// Speaking: the same profiles turn text into audio, for greetings and
// spoken prompts. Every format answers with WAV (16-bit PCM), which
// FreeSWITCH plays as it is.

// Voice is one of a profile's voices.
type Voice struct {
	ID     string `json:"voice_id"`
	Name   string `json:"name"`
	Gender string `json:"gender,omitempty"`
}

// SpeakFormat is what a format needs to speak: its default model and
// voice, its longest text, and the voices it lists when it can't be asked.
type SpeakFormat struct {
	Model    string  `json:"model"`
	Voice    string  `json:"voice"`
	MaxChars int     `json:"max_chars"`
	Voices   []Voice `json:"voices"`
}

// SpeakFormats are the formats' speaking defaults.
var SpeakFormats = map[string]SpeakFormat{
	models.SpeechFormatOpenAI: {Model: "gpt-4o-mini-tts", Voice: "alloy", MaxChars: 4000, Voices: []Voice{
		{"alloy", "Alloy", "neutral"}, {"ash", "Ash", "male"}, {"ballad", "Ballad", "male"}, {"coral", "Coral", "female"},
		{"echo", "Echo", "male"}, {"fable", "Fable", "neutral"}, {"nova", "Nova", "female"}, {"onyx", "Onyx", "male"},
		{"sage", "Sage", "female"}, {"shimmer", "Shimmer", "female"}, {"verse", "Verse", "male"},
	}},
	// Deepgram's voice is its model.
	models.SpeechFormatDeepgram: {Voice: "aura-2-thalia-en", MaxChars: 2000, Voices: []Voice{
		{"aura-2-thalia-en", "Thalia", "female"}, {"aura-2-andromeda-en", "Andromeda", "female"},
		{"aura-2-helena-en", "Helena", "female"}, {"aura-2-apollo-en", "Apollo", "male"},
		{"aura-2-arcas-en", "Arcas", "male"}, {"aura-2-aries-en", "Aries", "male"},
	}},
	models.SpeechFormatElevenLabs: {Model: "eleven_multilingual_v2", Voice: "21m00Tcm4TlvDq8ikWAM", MaxChars: 5000, Voices: []Voice{
		{"21m00Tcm4TlvDq8ikWAM", "Rachel", "female"}, {"EXAVITQu4vr4xnSDxMaL", "Sarah", "female"},
		{"pNInz6obpgDQGcFmaJgB", "Adam", "male"}, {"ErXwobaYiN019PkySvjV", "Antoni", "male"},
		{"TxGEqnHWrfWFTfGW9XjX", "Josh", "male"}, {"MF3mGyEYCl7XYWbV9V6O", "Elli", "female"},
	}},
}

// SpeakSampleText is what a voice's sample says.
const SpeakSampleText = "Thanks for calling. This is how your greetings will sound with this voice."

// ErrTextTooLong is text over the format's limit.
var ErrTextTooLong = errors.New("the text is longer than this provider can speak at once")

// speaker is a profile ready to speak.
type speaker struct {
	config
	format SpeakFormat
	key    string // the profile's format
}

func newSpeaker(p *models.SpeechProfile) (*speaker, error) {
	f, ok := SpeakFormats[p.Format]
	base, _ := defaults(p.Format)
	if !ok || base == "" {
		return nil, fmt.Errorf("unknown format %q", p.Format)
	}
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	model := f.Model
	if p.SpeakModel != "" {
		model = p.SpeakModel
	}
	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &speaker{config: config{base: strings.TrimRight(base, "/"), key: models.OpenSecret(p.APIKeyEncrypted),
		authHeader: p.AuthHeader, model: model, client: httpClient(p.TenantID != nil, timeout)}, format: f, key: p.Format}, nil
}

// VoiceFor is the voice a profile speaks with: the one asked for, the
// profile's own, or the format's.
func VoiceFor(p *models.SpeechProfile, voice string) string {
	if voice != "" && voice != "default" {
		return voice
	}
	if p.Voice != "" {
		return p.Voice
	}
	return SpeakFormats[p.Format].Voice
}

// Speak turns text into WAV audio. speed is 1 for normal; formats that
// can't change it ignore it.
func Speak(ctx context.Context, p *models.SpeechProfile, text, voice string, speed float64) ([]byte, error) {
	s, err := newSpeaker(p)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("there's no text to speak")
	}
	if len([]rune(text)) > s.format.MaxChars {
		return nil, fmt.Errorf("%w (%d characters)", ErrTextTooLong, s.format.MaxChars)
	}
	voice = VoiceFor(p, voice)
	var req *http.Request
	switch s.key {
	case models.SpeechFormatOpenAI:
		body := map[string]interface{}{"model": s.model, "input": text, "voice": voice, "response_format": "wav"}
		if speed > 0 && speed != 1 {
			body["speed"] = clamp(speed, 0.25, 4)
		}
		req, err = s.post(ctx, s.base+"/audio/speech", body)
		if err == nil {
			if s.authHeader == "api-key" {
				req.Header.Set("api-key", s.config.key)
			} else if s.config.key != "" {
				req.Header.Set("Authorization", "Bearer "+s.config.key)
			}
		}
	case models.SpeechFormatDeepgram:
		q := url.Values{"model": {voice}, "encoding": {"linear16"}, "sample_rate": {"16000"}, "container": {"wav"}}
		req, err = s.post(ctx, s.base+"/speak?"+q.Encode(), map[string]string{"text": text})
		if err == nil && s.config.key != "" {
			req.Header.Set("Authorization", "Token "+s.config.key)
		}
	default: // ElevenLabs: raw PCM, wrapped below
		body := map[string]interface{}{"text": text, "model_id": s.model}
		if speed > 0 && speed != 1 {
			body["voice_settings"] = map[string]float64{"speed": clamp(speed, 0.7, 1.2)}
		}
		req, err = s.post(ctx, s.base+"/text-to-speech/"+url.PathEscape(voice)+"?output_format=pcm_16000", body)
		if err == nil && s.config.key != "" {
			req.Header.Set("xi-api-key", s.config.key)
		}
	}
	if err != nil {
		return nil, err
	}
	audio, err := s.fetch(req)
	if err != nil {
		return nil, err
	}
	if s.key == models.SpeechFormatElevenLabs {
		return pcmWAV(audio, 16000), nil
	}
	return fixWAV(audio)
}

func (s *speaker) post(ctx context.Context, u string, body interface{}) (*http.Request, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// fetch sends a request and returns a 2xx answer's audio.
func (s *speaker) fetch(req *http.Request) ([]byte, error) {
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			if ue.Timeout() {
				return nil, &Error{Msg: fmt.Sprintf("the provider didn't answer within %d seconds", int(s.client.Timeout.Seconds()))}
			}
			err = ue.Err
		}
		return nil, &Error{Msg: "couldn't reach the provider: " + err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return nil, &Error{Status: resp.StatusCode, Msg: errorMessage(body, resp.Status)}
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") || len(body) == 0 {
		return nil, &Error{Status: resp.StatusCode, Msg: "the answer has no audio"}
	}
	return body, nil
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// pcmWAV wraps 16-bit mono PCM in a WAV header.
func pcmWAV(pcm []byte, rate uint32) []byte {
	var b bytes.Buffer
	b.Grow(44 + len(pcm))
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	for _, v := range []interface{}{uint32(16), uint16(1), uint16(1), rate, rate * 2, uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}

// fixWAV checks a WAV answer and sets its sizes from its length: answers
// written as a stream leave them unset (0xFFFFFFFF or 0), which some
// players reject.
func fixWAV(b []byte) ([]byte, error) {
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, &Error{Msg: "the provider's answer isn't WAV audio"}
	}
	out := append([]byte(nil), b...)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	for i := 12; i+8 <= len(out); {
		id, size := string(out[i:i+4]), binary.LittleEndian.Uint32(out[i+4:i+8])
		if id == "data" {
			binary.LittleEndian.PutUint32(out[i+4:i+8], uint32(len(out)-i-8))
			return out, nil
		}
		next := i + 8 + int(size) + int(size&1)
		if size == 0xFFFFFFFF || next <= i || next > len(out) {
			break
		}
		i = next
	}
	return nil, &Error{Msg: "the provider's answer isn't WAV audio"}
}

// voiceCache keeps listed voices for a while, per profile and key.
var voiceCache = struct {
	sync.Mutex
	m map[string]voiceEntry
}{m: map[string]voiceEntry{}}

type voiceEntry struct {
	at     time.Time
	voices []Voice
}

// Voices lists a profile's voices. ElevenLabs is asked for the account's,
// including its own and cloned ones; the other formats have a fixed set.
// The profile's own voice is always in the list.
func Voices(ctx context.Context, p *models.SpeechProfile) []Voice {
	f := SpeakFormats[p.Format]
	voices := f.Voices
	if p.Format == models.SpeechFormatElevenLabs {
		if v := elevenLabsVoices(ctx, p); len(v) > 0 {
			voices = v
		}
	}
	if own := VoiceFor(p, ""); own != "" {
		for _, v := range voices {
			if v.ID == own {
				return voices
			}
		}
		usual := Voice{ID: own, Name: own}
		for _, v := range f.Voices { // it has a name there
			if v.ID == own {
				usual = v
			}
		}
		voices = append([]Voice{usual}, voices...)
	}
	return voices
}

func elevenLabsVoices(ctx context.Context, p *models.SpeechProfile) []Voice {
	ck := fmt.Sprintf("%d|%s|%s", p.ID, p.BaseURL, p.APIKeyEncrypted)
	voiceCache.Lock()
	e, ok := voiceCache.m[ck]
	voiceCache.Unlock()
	if ok && time.Since(e.at) < 10*time.Minute {
		return e.voices
	}
	s, err := newSpeaker(p)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/voices", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("xi-api-key", s.config.key)
	var out struct {
		Voices []struct {
			ID     string            `json:"voice_id"`
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"voices"`
	}
	if s.do(req, &out) != nil {
		return nil
	}
	voices := make([]Voice, 0, len(out.Voices))
	for _, v := range out.Voices {
		voices = append(voices, Voice{ID: v.ID, Name: v.Name, Gender: v.Labels["gender"]})
	}
	voiceCache.Lock()
	voiceCache.m[ck] = voiceEntry{at: time.Now(), voices: voices}
	voiceCache.Unlock()
	return voices
}
