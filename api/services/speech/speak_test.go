package speech

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"callsign/models"
)

// streamedWAV is a WAV header as a streaming answer writes it: sizes unset.
func streamedWAV(pcm int) []byte {
	b := pcmWAV(make([]byte, pcm), 24000)
	binary.LittleEndian.PutUint32(b[4:8], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(b[40:44], 0xFFFFFFFF)
	return b
}

type speakSeen struct {
	path, query, auth, apiKey, xi string
	body                          map[string]interface{}
}

func speakServer(t *testing.T, status int, ctype string, answer []byte, got *speakSeen) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.query = r.URL.Path, r.URL.RawQuery
		got.auth, got.apiKey, got.xi = r.Header.Get("Authorization"), r.Header.Get("api-key"), r.Header.Get("xi-api-key")
		raw, _ := io.ReadAll(r.Body)
		got.body = nil
		json.Unmarshal(raw, &got.body)
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(status)
		w.Write(answer)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSpeakFormats(t *testing.T) {
	ctx := context.Background()

	// OpenAI: JSON to /audio/speech, WAV back with its sizes fixed.
	var got speakSeen
	srv := speakServer(t, 200, "audio/wav", streamedWAV(4800), &got)
	p := &models.SpeechProfile{Format: models.SpeechFormatOpenAI, BaseURL: srv.URL + "/v1", APIKeyEncrypted: models.SealSecret("k1")}
	wav, err := Speak(ctx, p, "Hello there", "", 1.25)
	if err != nil {
		t.Fatal(err)
	}
	if got.path != "/v1/audio/speech" || got.auth != "Bearer k1" || got.body["voice"] != "alloy" ||
		got.body["model"] != "gpt-4o-mini-tts" || got.body["response_format"] != "wav" || got.body["speed"] != 1.25 {
		t.Errorf("openai request: %+v", got)
	}
	if binary.LittleEndian.Uint32(wav[4:8]) != uint32(len(wav)-8) || binary.LittleEndian.Uint32(wav[40:44]) != 4800 {
		t.Errorf("sizes not fixed: %x", wav[:44])
	}
	// Azure: api-key header, the profile's voice and model.
	p.AuthHeader, p.Voice, p.SpeakModel = "api-key", "nova", "tts-1"
	Speak(ctx, p, "Hi", "", 1)
	if got.apiKey != "k1" || got.auth != "" || got.body["voice"] != "nova" || got.body["model"] != "tts-1" || got.body["speed"] != nil {
		t.Errorf("azure request: %+v", got)
	}

	// Deepgram: the voice is the model, in the query.
	srv = speakServer(t, 200, "audio/wav", pcmWAV(make([]byte, 320), 16000), &got)
	p = &models.SpeechProfile{Format: models.SpeechFormatDeepgram, BaseURL: srv.URL + "/v1", APIKeyEncrypted: models.SealSecret("k2")}
	if _, err := Speak(ctx, p, "Hi", "aura-2-apollo-en", 1); err != nil {
		t.Fatal(err)
	}
	if got.path != "/v1/speak" || !strings.Contains(got.query, "model=aura-2-apollo-en") || !strings.Contains(got.query, "container=wav") ||
		got.auth != "Token k2" || got.body["text"] != "Hi" {
		t.Errorf("deepgram request: %+v", got)
	}

	// ElevenLabs: raw PCM, wrapped as WAV.
	srv = speakServer(t, 200, "audio/pcm", make([]byte, 3200), &got)
	p = &models.SpeechProfile{Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL + "/v1", APIKeyEncrypted: models.SealSecret("k3")}
	wav, err = Speak(ctx, p, "Hi", "voice123", 2)
	if err != nil {
		t.Fatal(err)
	}
	vs, _ := got.body["voice_settings"].(map[string]interface{})
	if got.path != "/v1/text-to-speech/voice123" || got.query != "output_format=pcm_16000" || got.xi != "k3" ||
		got.body["model_id"] != "eleven_multilingual_v2" || vs["speed"] != 1.2 {
		t.Errorf("elevenlabs request: %+v", got)
	}
	if string(wav[:4]) != "RIFF" || len(wav) != 44+3200 || binary.LittleEndian.Uint32(wav[24:28]) != 16000 {
		t.Errorf("elevenlabs wav: %x", wav[:44])
	}
}

func TestSpeakErrors(t *testing.T) {
	ctx := context.Background()
	var got speakSeen
	// A refusal is the provider's message, never saved as audio.
	srv := speakServer(t, 401, "application/json", []byte(`{"detail":{"message":"Invalid API key"}}`), &got)
	p := &models.SpeechProfile{Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL}
	_, err := Speak(ctx, p, "Hi", "", 1)
	var perr *Error
	if !errors.As(err, &perr) || !perr.Permanent() || !strings.Contains(err.Error(), "Invalid API key") {
		t.Errorf("refusal: %v", err)
	}
	// JSON with a 200, and audio that isn't WAV.
	srv = speakServer(t, 200, "application/json", []byte(`{"ok":true}`), &got)
	p = &models.SpeechProfile{Format: models.SpeechFormatOpenAI, BaseURL: srv.URL}
	if _, err := Speak(ctx, p, "Hi", "", 1); err == nil || !strings.Contains(err.Error(), "no audio") {
		t.Errorf("json answer: %v", err)
	}
	srv = speakServer(t, 200, "audio/mpeg", []byte("ID3 not a wav file, but long enough to look at it......"), &got)
	p.BaseURL = srv.URL
	if _, err := Speak(ctx, p, "Hi", "", 1); err == nil || !strings.Contains(err.Error(), "isn't WAV") {
		t.Errorf("mp3 answer: %v", err)
	}
	// Text over the format's limit isn't sent.
	got = speakSeen{}
	p = &models.SpeechProfile{Format: models.SpeechFormatDeepgram, BaseURL: srv.URL}
	if _, err := Speak(ctx, p, strings.Repeat("a", 2001), "", 1); !errors.Is(err, ErrTextTooLong) || got.path != "" {
		t.Errorf("too long: %v", err)
	}
	// A tenant's provider can't reach our network.
	one := uint(1)
	p.TenantID = &one
	if _, err := Speak(ctx, p, "Hi", "", 1); err == nil || !strings.Contains(err.Error(), "not allowed") || got.path != "" {
		t.Errorf("tenant loopback: %v", err)
	}
}

func TestVoices(t *testing.T) {
	var got speakSeen
	srv := speakServer(t, 200, "application/json",
		[]byte(`{"voices":[{"voice_id":"abc","name":"Our Brand Voice","labels":{"gender":"female"}}]}`), &got)
	p := &models.SpeechProfile{ID: 7, Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, APIKeyEncrypted: models.SealSecret("k")}
	v := Voices(context.Background(), p)
	// The account's voices, then the format's default because it's the profile's voice.
	if got.path != "/voices" || got.xi != "k" || len(v) != 2 || v[1].ID != "abc" || v[1].Gender != "female" {
		t.Errorf("elevenlabs voices: %+v", v)
	}
	// A typed voice ID comes first; fixed lists for the others.
	p = &models.SpeechProfile{Format: models.SpeechFormatOpenAI, Voice: "my-kokoro-voice"}
	if v := Voices(context.Background(), p); v[0].ID != "my-kokoro-voice" || len(v) != 12 {
		t.Errorf("openai voices: %+v", v)
	}
}

func TestSeedFromEnv(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:seed?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	db.AutoMigrate(&models.SpeechProfile{})
	keys := map[string]string{models.SpeechFormatElevenLabs: "el-key", models.SpeechFormatOpenAI: ""}
	if made := SeedFromEnv(db, keys); len(made) != 1 || made[0] != "ElevenLabs" {
		t.Fatalf("made %v", made)
	}
	var p models.SpeechProfile
	db.First(&p)
	if !p.Speaks || !p.Enabled || p.IsDefault || p.TenantID != nil || models.OpenSecret(p.APIKeyEncrypted) != "el-key" {
		t.Errorf("seeded: %+v", p)
	}
	// Deleting it sticks: not seeded again.
	db.Delete(&p)
	if made := SeedFromEnv(db, keys); len(made) != 0 {
		t.Errorf("seeded again: %v", made)
	}
}
