// Package tts reads text to callers: in the tenant's voice, or the one a
// menu step picked. A speech provider's audio is kept, so it's asked once
// for each text; FreeSWITCH's own voices speak live.
package tts

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"callsign/config"
	"callsign/models"
	"callsign/services/audio"
	"callsign/services/speech"
	"callsign/services/transcription"
)

const (
	// atOnce is how many texts are read at the same time.
	atOnce = 4
	// keepUnused is how long audio nobody hears is kept.
	keepUnused = 60 * 24 * time.Hour
)

// Service reads text to callers.
type Service struct {
	DB  *gorm.DB
	dir string // FreeSWITCH plays from here too

	// Wait is how long a caller waits for new audio before the built-in
	// voice speaks; the audio is then there for the next call.
	Wait time.Duration
	// Rest is how long a provider that failed isn't asked again.
	Rest time.Duration

	slots  chan struct{}
	mu     sync.Mutex
	making map[string]*job
	failed map[uint]time.Time // by profile
}

type job struct {
	done chan struct{}
	err  error
}

// NewService makes the service and its folder.
func NewService(cfg *config.Config, db *gorm.DB) (*Service, error) {
	if err := os.MkdirAll(cfg.TTSCachePath, 0o755); err != nil {
		return nil, fmt.Errorf("tts service: %w", err)
	}
	return &Service{DB: db, dir: cfg.TTSCachePath, Wait: 5 * time.Second, Rest: time.Minute,
		slots: make(chan struct{}, atOnce), making: map[string]*job{}, failed: map[uint]time.Time{}}, nil
}

// Prompt is text ready to be played: a file, or one of FreeSWITCH's own
// voices.
type Prompt struct {
	Path  string // "" = the built-in voice
	Voice string // the built-in voice's name
	Text  string // made safe for FreeSWITCH
}

// File is the prompt as one argument of an application that reads digits
// (play_and_get_digits, read): a key pressed while it plays is kept, which
// it isn't with speak. These split their arguments on spaces, so text is
// quoted.
func (p Prompt) File() string {
	if p.Text == "" {
		return "silence_stream://250"
	}
	if p.Path != "" {
		return p.Path
	}
	return "'tts://flite|" + p.Voice + "|" + strings.ReplaceAll(p.Text, "'", "") + "'"
}

// App is the application that says the prompt, and its argument.
func (p Prompt) App() (app, arg string) {
	if p.Path != "" {
		return "playback", p.Path
	}
	return "speak", "flite|" + p.Voice + "|" + p.Text
}

// Say is text for a tenant's caller, in voice ("" = the tenant's). A nil
// service speaks in the built-in voice.
func (s *Service) Say(tenantID uint, voice, text string) Prompt {
	p := Prompt{Voice: "kal", Text: Clean(text)}
	if s == nil || p.Text == "" {
		return p
	}
	if voice == "" {
		voice = models.SpokenVoice(s.DB, tenantID)
	}
	profile, name, ok := models.SplitVoice(voice)
	if ok && profile == 0 {
		p.Voice = name
	}
	if profile == 0 {
		return p
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Wait)
	defer cancel()
	path, err := s.Render(ctx, tenantID, voice, text)
	if err != nil {
		if !quiet(err) {
			log.WithFields(log.Fields{"tenant_id": tenantID, "voice": voice}).Warn("The built-in voice speaks instead of the chosen one: ", err)
		}
		return p
	}
	p.Path = path
	return p
}

// Digits is what plays digits one by one in a voice, "" when it can't: the
// caller then hears the recorded numbers, not two voices in one number.
func (s *Service) Digits(tenantID uint, voice, pack, digits string) string {
	if s == nil || digits == "" {
		return ""
	}
	id, name, ok := models.SplitVoice(voice)
	if !ok {
		return ""
	}
	words := make([]string, len(digits))
	for i, d := range digits {
		if d < '0' || d > '9' {
			return ""
		}
		words[i] = models.SpokenDigit(pack, d)
	}
	if id == 0 {
		return "tts://flite|" + name + "|" + strings.Join(words, " ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Wait)
	defer cancel()
	files, errs := make([]string, len(words)), make([]error, len(words))
	var wg sync.WaitGroup
	for i, w := range words {
		wg.Add(1)
		go func() {
			defer wg.Done()
			files[i], errs[i] = s.Render(ctx, tenantID, voice, w)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		if !quiet(err) {
			log.WithFields(log.Fields{"tenant_id": tenantID, "voice": voice}).Warn("The recorded numbers are heard instead of the chosen voice: ", err)
		}
		return ""
	}
	return "file_string://" + strings.Join(files, "!")
}

var errResting = errors.New("the voice provider failed a moment ago")

// quiet reports an error that was logged when it began.
func quiet(err error) bool {
	return errors.Is(err, errResting) || errors.Is(err, models.ErrSpokenLimit)
}

// Render is the file of text in a speech provider's voice, made if it
// isn't there. When ctx ends first, the file is still finished.
func (s *Service) Render(ctx context.Context, tenantID uint, voice, text string) (string, error) {
	return s.render(ctx, tenantID, voice, text, 1, false)
}

// RenderNow is Render for someone who's waiting to hear it: at a speed, and
// asking a provider that failed a moment ago again, to say why.
func (s *Service) RenderNow(ctx context.Context, tenantID uint, voice, text string, speed float64) (string, error) {
	return s.render(ctx, tenantID, voice, text, speed, true)
}

func (s *Service) render(ctx context.Context, tenantID uint, voice, text string, speed float64, now bool) (string, error) {
	if speed <= 0 {
		speed = 1
	}
	id, name, ok := models.SplitVoice(voice)
	if !ok || id == 0 {
		return "", errors.New("not a speech provider's voice")
	}
	// Asked each time: the tenant's rules may have changed.
	profile, err := transcription.SpeakingProfile(s.DB, tenantID, id)
	if err != nil {
		return "", err
	}
	text = lines(text)
	name = speech.VoiceFor(profile, name)
	key := []string{fmt.Sprint(profile.ID), profile.Format, profile.BaseURL, profile.SpeakModel, name, text}
	if speed != 1 {
		key = append(key, fmt.Sprint(speed))
	}
	sum := sha256.Sum256([]byte(strings.Join(key, "\x00")))
	path := filepath.Join(s.dir, fmt.Sprintf("v%x.wav", sum))
	if st, err := os.Stat(path); err == nil {
		if time.Since(st.ModTime()) > 24*time.Hour { // still used
			used := time.Now()
			os.Chtimes(path, used, used)
		}
		return path, nil
	}

	s.mu.Lock()
	j := s.making[path]
	if j == nil {
		if !now && time.Since(s.failed[id]) < s.Rest {
			s.mu.Unlock()
			return "", errResting
		}
		j = &job{done: make(chan struct{})}
		s.making[path] = j
		go s.make(j, tenantID, profile, name, text, speed, path)
	}
	s.mu.Unlock()
	select {
	case <-j.done:
		if j.err != nil {
			return "", j.err
		}
		return path, nil
	case <-ctx.Done():
		return "", errors.New("the voice provider is taking too long")
	}
}

func (s *Service) make(j *job, tenantID uint, p *models.SpeechProfile, voice, text string, speed float64, path string) {
	s.slots <- struct{}{}
	defer func() { <-s.slots }()
	j.err = func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(p.TimeoutSec+30)*time.Second)
		defer cancel()
		sound, err := Speak(ctx, s.DB, tenantID, p, text, voice, speed)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp("", "callsign-spoken-*.wav")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(sound)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		_, err = audio.Convert(ctx, f.Name(), audio.Out{Path: path, Rate: audio.VoiceRate})
		return err
	}()
	s.mu.Lock()
	delete(s.making, path)
	var refused *speech.Error
	if errors.As(j.err, &refused) {
		s.failed[p.ID] = time.Now()
	} else if j.err == nil {
		delete(s.failed, p.ID)
	}
	s.mu.Unlock()
	close(j.done)
}

// Prepare makes the audio of texts callers will hear, so the first one
// doesn't wait for it.
func (s *Service) Prepare(tenantID uint, texts []models.SpokenText) {
	if s == nil || len(texts) == 0 {
		return
	}
	go func() {
		own := models.SpokenVoice(s.DB, tenantID)
		for _, t := range texts {
			voice := t.Voice
			if voice == "" {
				voice = own
			}
			if id, _, ok := models.SplitVoice(voice); !ok || id == 0 {
				continue
			}
			if _, err := s.Render(context.Background(), tenantID, voice, t.Text); err != nil && !quiet(err) {
				log.WithFields(log.Fields{"tenant_id": tenantID, "voice": voice}).Warn("A spoken text couldn't be prepared: ", err)
			}
		}
	}()
}

// Run removes audio nobody has heard for a while, once a day.
func (s *Service) Run(ctx context.Context) {
	for {
		s.sweep(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (s *Service) sweep(now time.Time) {
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.wav"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && now.Sub(st.ModTime()) > keepUnused {
			os.Remove(f)
		}
	}
}

// lines is text for a provider: a line end is a pause.
func lines(text string) string {
	out := []string{}
	for _, l := range strings.Split(text, "\n") {
		if l = oneLine(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// oneLine is text without line ends and control characters.
func oneLine(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, text)), " ")
}

// Clean makes text safe in an application's argument: one line, without
// "|", which separates speak's arguments, or "${", which FreeSWITCH would
// fill in (another system's answer can be spoken).
func Clean(text string) string {
	text = strings.ReplaceAll(text, "|", " ")
	for strings.Contains(text, "${") {
		text = strings.ReplaceAll(text, "${", "{")
	}
	return oneLine(text)
}
