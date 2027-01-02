package handlers

import (
	"context"
	"errors"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/speech"
	"callsign/services/transcription"
	"callsign/services/tts"

	"github.com/gofiber/fiber/v2"
)

// The tenant's voice for spoken text (models/spoken_voice.go): what can be
// picked, how it sounds, and having menus' audio ready before a call.

func (h *Handler) speaker() *tts.Service {
	if h.ESLManager == nil {
		return nil
	}
	return h.ESLManager.TTS
}

// voiceOptions are the voices a tenant can pick (0: the system and plans).
func (h *Handler) voiceOptions(tenantID uint) []models.SettingOption {
	out := append([]models.SettingOption{}, models.BuiltinVoices...)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, p := range transcription.SpeakingProfiles(h.DB, tenantID) {
		// The voice set on the provider, whatever that is changed to.
		out = append(out, models.SettingOption{Value: providerKey(p.ID) + "|", Label: p.Name + ": its usual voice"})
		for _, v := range speech.Voices(ctx, &p) {
			out = append(out, models.SettingOption{Value: providerKey(p.ID) + "|" + v.ID, Label: p.Name + ": " + v.Name})
		}
	}
	return out
}

// checkVoice is whether a tenant may speak in a voice (0: the system).
func (h *Handler) checkVoice(tenantID uint, voice string) error {
	id, _, ok := models.SplitVoice(voice)
	if !ok {
		return errors.New("Choose one of the listed voices")
	}
	if id != 0 {
		if _, err := transcription.SpeakingProfile(h.DB, tenantID, id); err != nil {
			return errors.New("That voice isn't available here")
		}
	}
	return nil
}

var filledIn = regexp.MustCompile(`\$\{([^}]*)\}`)

// maxListenChars is the longest text listened to in the built-in voice,
// which takes as long to make as to hear.
const maxListenChars = 400

// ListenToVoice: POST /api/audio-library/voices/listen {voice, text}: text
// as callers will hear it. "" is the tenant's voice, and no text a sample.
func (h *Handler) ListenToVoice(c *fiber.Ctx) error {
	tenantID, shared := audioOwner(c)
	if tenantID == 0 && !shared {
		return noTenant(c)
	}
	return h.listen(c, tenantID)
}

// listen answers with text in a voice, for a tenant (0: the system).
func (h *Handler) listen(c *fiber.Ctx, tenantID uint) error {
	var in struct {
		Voice string  `json:"voice"`
		Text  string  `json:"text"`
		Speed float64 `json:"speed"`
	}
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid request payload")
	}
	voice := models.StepVoice(in.Voice)
	if voice == "" {
		voice = models.SpokenVoice(h.DB, tenantID)
	}
	if err := h.checkVoice(tenantID, voice); err != nil {
		return badRequest(c, err.Error())
	}
	// What a call fills in is heard by its name.
	text := strings.TrimSpace(filledIn.ReplaceAllStringFunc(in.Text, func(v string) string {
		return strings.ReplaceAll(strings.Trim(v, "${}"), "_", " ")
	}))
	if text == "" {
		text = speech.SpeakSampleText
	}
	if msg := greetingTextOK(text); msg != "" {
		return badRequest(c, msg)
	}
	id, name, _ := models.SplitVoice(voice)
	// Not the request's own context, which Fiber uses again.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var file string
	var err error
	if id == 0 {
		if r := []rune(text); len(r) > maxListenChars {
			text = string(r[:maxListenChars])
		}
		if file, err = h.switchSpeak(ctx, text, name); err == nil {
			defer os.Remove(file)
		}
	} else if s := h.speaker(); s != nil {
		file, err = s.RenderNow(ctx, tenantID, voice, text, in.Speed)
	} else {
		err = errors.New("voices aren't available: see the server's startup log")
	}
	return sendSound(c, file, err)
}

// sendSound answers with a WAV just made, or why it couldn't be.
func sendSound(c *fiber.Ctx, file string, err error) error {
	var sound []byte
	if err == nil {
		sound, err = os.ReadFile(file)
	}
	if errors.Is(err, models.ErrSpokenLimit) {
		return c.Status(http.StatusTooManyRequests).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": sentence(err)})
	}
	c.Set("Content-Type", "audio/wav")
	c.Set("Cache-Control", "no-store")
	return c.Send(sound)
}

// prepareMenu makes a menu's spoken audio ahead of its calls.
func (h *Handler) prepareMenu(m *models.IVRMenu) {
	f := models.EffectiveIVRFlow(m)
	h.speaker().Prepare(m.TenantID, models.IVRSpokenTexts(&f, models.ExtensionLanguage(h.DB, m.TenantID, "")))
}

// prepareTenant makes the audio of all a tenant's menus and phrases, after its voice
// changed.
func (h *Handler) prepareTenant(tenantID uint) {
	if h.speaker() == nil {
		return
	}
	var menus []models.IVRMenu
	h.DB.Where("tenant_id = ? AND enabled = ?", tenantID, true).Preload("Options").Find(&menus)
	var texts []models.SpokenText
	pack := models.ExtensionLanguage(h.DB, tenantID, "")
	for i := range menus {
		f := models.EffectiveIVRFlow(&menus[i])
		texts = append(texts, models.IVRSpokenTexts(&f, pack)...)
	}
	var phrases []models.AudioPhrase
	h.DB.Where("tenant_id = ?", tenantID).Find(&phrases)
	for _, p := range phrases {
		texts = append(texts, models.PhraseSpokenTexts(p.Pieces)...)
	}
	h.speaker().Prepare(tenantID, texts)
}

// settingVoiceOK checks a voice setting's new value against the speech
// providers there are; anything else is left to SetSettingValue.
func (h *Handler) settingVoiceOK(c *fiber.Ctx, scope models.SettingScope, id uint, value string) error {
	if c.Params("key") != models.SetCHSpokenVoice || value == "" {
		return nil
	}
	tenantID := uint(0)
	if scope == models.SettingScopeTenant {
		tenantID = id
	}
	if err := h.checkVoice(tenantID, value); err != nil {
		return &models.SettingInvalidError{Msg: err.Error()}
	}
	return nil
}

// spokenUsage is what the system's speech providers spoke for the tenant this
// month, for Usage & Limits; nil when it has none to use and used none.
func (h *Handler) spokenUsage(tenantID uint) *models.LimitUsage {
	used, err := models.SpokenCharacters(h.DB, tenantID, time.Now())
	if err != nil {
		return nil
	}
	if used == 0 && !slices.ContainsFunc(transcription.SpeakingProfiles(h.DB, tenantID), func(p models.SpeechProfile) bool { return p.TenantID == nil }) {
		return nil
	}
	u := &models.LimitUsage{Resource: "spoken_characters", Label: "spoken characters this month", Used: int(used), Limit: -1, Text: thousands(used)}
	if limit := models.SpokenLimit(h.DB, tenantID); limit > 0 {
		u.Limit = int(limit)
		u.Text += " of " + thousands(limit)
	}
	return u
}

// thousands is a number with commas: 1,250,000.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
