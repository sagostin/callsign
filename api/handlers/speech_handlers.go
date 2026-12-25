package handlers

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/speech"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// speechProfileView is a profile as the API shows it: never the key.
type speechProfileView struct {
	models.SpeechProfile
	HasAPIKey bool `json:"has_api_key"`
}

func speechView(p *models.SpeechProfile) speechProfileView {
	return speechProfileView{SpeechProfile: *p, HasAPIKey: p.APIKeyEncrypted != ""}
}

type speechProfileIn struct {
	Name       *string `json:"name"`
	Format     *string `json:"format"`
	BaseURL    *string `json:"base_url"`
	APIKey     string  `json:"api_key"` // empty keeps the saved one
	ClearKey   bool    `json:"clear_api_key"`
	AuthHeader *string `json:"auth_header"`
	Model      *string `json:"model"`
	Language   *string `json:"language"`
	TimeoutSec *int    `json:"timeout_sec"`
	MaxFileMB  *int    `json:"max_file_mb"`
	Enabled    *bool   `json:"enabled"`
	OnPrem     *bool   `json:"on_prem"`
	// FallbackToSystem: tenant providers only.
	FallbackToSystem *bool `json:"fallback_to_system"`
	// Speaking, for greetings.
	Speaks     *bool   `json:"speaks"`
	Voice      *string `json:"voice"`
	SpeakModel *string `json:"speak_model"`
	// LiveStreaming: live calls go to the streaming interface.
	LiveStreaming *bool `json:"live_streaming"`
}

func (in *speechProfileIn) apply(p *models.SpeechProfile, owner *uint) string {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if p.Name == "" {
		return "Give the provider a name"
	}
	if in.Format != nil {
		p.Format = *in.Format
	}
	if !speech.KnownFormat(p.Format) {
		return "Choose an API format"
	}
	if in.BaseURL != nil {
		p.BaseURL = strings.TrimRight(strings.TrimSpace(*in.BaseURL), "/")
		if p.BaseURL != "" {
			u, err := url.Parse(p.BaseURL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return "The API address must be an http:// or https:// URL"
			}
		}
	}
	if in.ClearKey {
		p.APIKeyEncrypted = ""
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		p.APIKeyEncrypted = models.SealSecret(k)
	}
	if in.AuthHeader != nil {
		p.AuthHeader = strings.TrimSpace(*in.AuthHeader)
		if p.AuthHeader != "" && p.AuthHeader != "api-key" {
			return "The key header is the usual Authorization header, or api-key for Azure OpenAI"
		}
	}
	if in.Model != nil {
		p.Model = strings.TrimSpace(*in.Model)
	}
	if in.Language != nil {
		p.Language = strings.TrimSpace(*in.Language)
		if len(p.Language) > 12 || strings.ContainsAny(p.Language, " /") {
			return "The language is a code such as en or en-US, or empty to detect it"
		}
	}
	if in.TimeoutSec != nil {
		if *in.TimeoutSec < 5 || *in.TimeoutSec > 900 {
			return "The timeout is 5 to 900 seconds"
		}
		p.TimeoutSec = *in.TimeoutSec
	}
	if in.MaxFileMB != nil {
		if *in.MaxFileMB < 1 || *in.MaxFileMB > 2000 {
			return "The size limit is 1 to 2000 MB"
		}
		p.MaxFileMB = *in.MaxFileMB
	}
	if p.TimeoutSec == 0 {
		p.TimeoutSec = 120
	}
	if p.MaxFileMB == 0 {
		p.MaxFileMB = 25
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if in.Speaks != nil {
		p.Speaks = *in.Speaks
	}
	if in.LiveStreaming != nil {
		p.LiveStreaming = *in.LiveStreaming
	}
	if p.LiveStreaming && !speech.CanStream(p.Format) {
		return "This API format can't stream live calls; they're sent an utterance at a time"
	}
	if in.Voice != nil {
		p.Voice = strings.TrimSpace(*in.Voice)
	}
	if in.SpeakModel != nil {
		p.SpeakModel = strings.TrimSpace(*in.SpeakModel)
	}
	if len(p.Voice) > 100 || len(p.SpeakModel) > 100 || strings.ContainsAny(p.Voice+p.SpeakModel, " /?#") {
		return "The voice and speaking model are IDs, such as alloy or aura-2-thalia-en"
	}
	if owner == nil {
		if in.OnPrem != nil {
			p.OnPrem = *in.OnPrem
		}
		return ""
	}
	// A tenant's own provider: never "ours", an address the egress rules
	// allow, and whether its jobs may fall back to the system's.
	p.OnPrem = false
	if in.FallbackToSystem != nil {
		p.FallbackToSystem = *in.FallbackToSystem
	}
	if p.BaseURL != "" {
		if err := egress.CheckURL(p.BaseURL); err != nil {
			return "That API address can't be used: " + err.Error()
		}
	}
	return ""
}

func (h *Handler) speechProfileOf(c *fiber.Ctx, owner *uint) (*models.SpeechProfile, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var p models.SpeechProfile
	if ownedBy(h.DB, owner).Where("id = ?", id).First(&p).Error != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Speech provider not found"})
	}
	return &p, nil
}

// listSpeechProfiles backs GET /system/speech-profiles and /api/tenant/speech-profiles
func (h *Handler) listSpeechProfiles(c *fiber.Ctx, owner *uint) error {
	var rows []models.SpeechProfile
	ownedBy(h.DB, owner).Order("is_default DESC, name").Find(&rows)
	out := make([]speechProfileView, len(rows))
	for i := range rows {
		out[i] = speechView(&rows[i])
	}
	return c.JSON(fiber.Map{"data": out, "formats": speech.Formats, "speak": speech.SpeakFormats})
}

// createSpeechProfile backs POST /system/speech-profiles and /api/tenant/speech-profiles. The first one
// becomes the default.
func (h *Handler) createSpeechProfile(c *fiber.Ctx, owner *uint) error {
	var in speechProfileIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	p := models.SpeechProfile{Enabled: true, TenantID: owner}
	if msg := in.apply(&p, owner); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	var n int64
	ownedBy(h.DB.Model(&models.SpeechProfile{}), owner).Count(&n)
	p.IsDefault = n == 0
	if err := h.DB.Create(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the speech provider"})
	}
	return c.Status(http.StatusCreated).JSON(speechView(&p))
}

// updateSpeechProfile backs PUT /system/speech-profiles/:id and /api/tenant/speech-profiles/:id
func (h *Handler) updateSpeechProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	var in speechProfileIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if msg := in.apply(p, owner); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Save(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the speech provider"})
	}
	return c.JSON(speechView(p))
}

// makeDefaultSpeechProfile backs POST /system/speech-profiles/:id/default and /api/tenant/speech-profiles/:id/default
func (h *Handler) makeDefaultSpeechProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := ownedBy(tx.Model(&models.SpeechProfile{}), owner).Where("id <> ?", p.ID).Update("is_default", false).Error; err != nil {
			return err
		}
		return tx.Model(p).Update("is_default", true).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to change the default"})
	}
	return c.JSON(speechView(p))
}

// deleteSpeechProfile backs DELETE /system/speech-profiles/:id and /api/tenant/speech-profiles/:id. Deleting the
// default makes the oldest remaining profile the default.
func (h *Handler) deleteSpeechProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	h.DB.Delete(p)
	// A tenant's in-use provider isn't replaced by another of its own:
	// its calls go back to the system's, which it already knows about.
	if p.IsDefault && owner == nil {
		var next models.SpeechProfile
		if ownedBy(h.DB, nil).Order("id").First(&next).Error == nil {
			h.DB.Model(&next).Update("is_default", true)
		}
	}
	return c.SendStatus(http.StatusNoContent)
}

// testSpeechProfile backs POST /system/speech-profiles/:id/test and /api/tenant/speech-profiles/:id/test. Sends a
// short spoken sample through the profile and shows what came back.
// speechProfileVoices backs GET /system/speech-profiles/:id/voices and
// /api/tenant/speech-profiles/:id/voices: the voices it can speak with.
func (h *Handler) speechProfileVoices(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	return c.JSON(fiber.Map{"data": speech.Voices(c.Context(), p)})
}

// speakSpeechProfile backs POST /system/speech-profiles/:id/speak and
// /api/tenant/speech-profiles/:id/speak: a sample in one of its voices,
// as WAV audio, to hear before using it.
func (h *Handler) speakSpeechProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	var in struct {
		Voice string  `json:"voice"`
		Speed float64 `json:"speed"`
	}
	c.BodyParser(&in)
	ctx, cancel := context.WithTimeout(c.Context(), time.Duration(p.TimeoutSec+5)*time.Second)
	defer cancel()
	audio, err := speech.Speak(ctx, p, speech.SpeakSampleText, in.Voice, in.Speed)
	if err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "audio/wav")
	return c.Send(audio)
}

func (h *Handler) testSpeechProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.speechProfileOf(c, owner)
	if p == nil {
		return err
	}
	t, err := speech.New(p)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	ctx, cancel := context.WithTimeout(c.Context(), time.Duration(p.TimeoutSec+5)*time.Second)
	defer cancel()
	start := time.Now()
	res, terr := t.Transcribe(ctx, speech.Audio{Name: "callsign-test.wav", ContentType: "audio/wav", Data: speech.Sample})
	took := time.Since(start).Milliseconds()
	now := time.Now()
	p.LastTestedAt, p.LastTestOK, p.LastTestError = &now, terr == nil, ""
	out := fiber.Map{"ok": terr == nil, "ms": took, "expected": speech.SampleText}
	if terr != nil {
		p.LastTestError = terr.Error()
		out["error"] = terr.Error()
	} else {
		out["text"], out["language"], out["segments"] = res.Text, res.Language, len(res.Segments)
		if res.Text == "" {
			p.LastTestOK, p.LastTestError = false, "the provider answered, but with no text"
			out["ok"], out["error"] = false, p.LastTestError
		}
	}
	h.DB.Model(p).Select("last_tested_at", "last_test_ok", "last_test_error").Updates(p)
	out["profile"] = speechView(p)
	return c.JSON(out)
}
