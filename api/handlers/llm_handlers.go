package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/llm"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// llmProfileView is a profile as the API shows it: never the key.
type llmProfileView struct {
	models.LLMProfile
	HasAPIKey bool `json:"has_api_key"`
}

func llmView(p *models.LLMProfile) llmProfileView {
	return llmProfileView{LLMProfile: *p, HasAPIKey: p.APIKeyEncrypted != ""}
}

type llmProfileIn struct {
	Name           *string `json:"name"`
	Format         *string `json:"format"`
	BaseURL        *string `json:"base_url"`
	APIKey         string  `json:"api_key"` // empty keeps the saved one
	ClearKey       bool    `json:"clear_api_key"`
	AuthHeader     *string `json:"auth_header"`
	Model          *string `json:"model"`
	MaxInputTokens *int    `json:"max_input_tokens"`
	TimeoutSec     *int    `json:"timeout_sec"`
	Enabled        *bool   `json:"enabled"`
	OnPrem         *bool   `json:"on_prem"`
	// FallbackToSystem: tenant models only.
	FallbackToSystem *bool `json:"fallback_to_system"`
}

func (in *llmProfileIn) apply(p *models.LLMProfile, owner *uint) string {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if p.Name == "" {
		return "Give the provider a name"
	}
	if in.Format != nil {
		p.Format = *in.Format
	}
	if !llm.KnownFormat(p.Format) {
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
		if p.AuthHeader != "" && (p.AuthHeader != "api-key" || p.Format != models.LLMFormatOpenAIChat) {
			return "The key header is the usual one, or api-key for Azure OpenAI"
		}
	}
	if in.Model != nil {
		p.Model = strings.TrimSpace(*in.Model)
	}
	if p.Model == "" {
		return "Enter the model to use"
	}
	if in.MaxInputTokens != nil {
		if *in.MaxInputTokens < 0 || *in.MaxInputTokens > 10_000_000 {
			return "The input limit is 0 (the model's own) to 10,000,000 tokens"
		}
		p.MaxInputTokens = *in.MaxInputTokens
	}
	if in.TimeoutSec != nil {
		if *in.TimeoutSec < 5 || *in.TimeoutSec > 900 {
			return "The timeout is 5 to 900 seconds"
		}
		p.TimeoutSec = *in.TimeoutSec
	}
	if p.TimeoutSec == 0 {
		p.TimeoutSec = 120
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if owner == nil {
		if in.OnPrem != nil {
			p.OnPrem = *in.OnPrem
		}
		return ""
	}
	// A tenant's own model: never "ours", an address the egress rules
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

func (h *Handler) llmProfileOf(c *fiber.Ctx, owner *uint) (*models.LLMProfile, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var p models.LLMProfile
	if ownedBy(h.DB, owner).Where("id = ?", id).First(&p).Error != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Language model not found"})
	}
	return &p, nil
}

// listLLMProfiles backs GET /system/llm-profiles and /api/tenant/llm-profiles
func (h *Handler) listLLMProfiles(c *fiber.Ctx, owner *uint) error {
	var rows []models.LLMProfile
	ownedBy(h.DB, owner).Order("is_default DESC, name").Find(&rows)
	out := make([]llmProfileView, len(rows))
	for i := range rows {
		out[i] = llmView(&rows[i])
	}
	return c.JSON(fiber.Map{"data": out, "formats": llm.Formats})
}

// createLLMProfile backs POST /system/llm-profiles and /api/tenant/llm-profiles. The first one becomes the
// default.
func (h *Handler) createLLMProfile(c *fiber.Ctx, owner *uint) error {
	var in llmProfileIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	p := models.LLMProfile{Enabled: true, TenantID: owner}
	if msg := in.apply(&p, owner); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	var n int64
	ownedBy(h.DB.Model(&models.LLMProfile{}), owner).Count(&n)
	p.IsDefault = n == 0
	if err := h.DB.Create(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the language model"})
	}
	return c.Status(http.StatusCreated).JSON(llmView(&p))
}

// updateLLMProfile backs PUT /system/llm-profiles/:id and /api/tenant/llm-profiles/:id
func (h *Handler) updateLLMProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.llmProfileOf(c, owner)
	if p == nil {
		return err
	}
	var in llmProfileIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if msg := in.apply(p, owner); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Save(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the language model"})
	}
	return c.JSON(llmView(p))
}

// makeDefaultLLMProfile backs POST /system/llm-profiles/:id/default and /api/tenant/llm-profiles/:id/default
func (h *Handler) makeDefaultLLMProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.llmProfileOf(c, owner)
	if p == nil {
		return err
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := ownedBy(tx.Model(&models.LLMProfile{}), owner).Where("id <> ?", p.ID).Update("is_default", false).Error; err != nil {
			return err
		}
		return tx.Model(p).Update("is_default", true).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to change the default"})
	}
	p.IsDefault = true
	return c.JSON(llmView(p))
}

// deleteLLMProfile backs DELETE /system/llm-profiles/:id and /api/tenant/llm-profiles/:id. Deleting the default
// makes the oldest remaining profile the default.
func (h *Handler) deleteLLMProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.llmProfileOf(c, owner)
	if p == nil {
		return err
	}
	h.DB.Delete(p)
	// A tenant's in-use model isn't replaced by another of its own: its
	// calls go back to the system's.
	if p.IsDefault && owner == nil {
		var next models.LLMProfile
		if ownedBy(h.DB, nil).Order("id").First(&next).Error == nil {
			h.DB.Model(&next).Update("is_default", true)
		}
	}
	return c.SendStatus(http.StatusNoContent)
}

// testLLMProfile backs POST /system/llm-profiles/:id/test and /api/tenant/llm-profiles/:id/test. Summarizes a short
// made-up call through the profile and shows the answer, the time taken
// and the tokens.
func (h *Handler) testLLMProfile(c *fiber.Ctx, owner *uint) error {
	p, err := h.llmProfileOf(c, owner)
	if p == nil {
		return err
	}
	client, err := llm.New(p)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	ctx, cancel := context.WithTimeout(c.Context(), time.Duration(p.TimeoutSec+5)*time.Second)
	defer cancel()
	start := time.Now()
	res, terr := client.Complete(ctx, llm.SampleRequest())
	took := time.Since(start).Milliseconds()
	now := time.Now()
	p.LastTestedAt, p.LastTestOK, p.LastTestError = &now, terr == nil, ""
	out := fiber.Map{"ok": terr == nil, "ms": took, "transcript": llm.SampleTranscript}
	if terr != nil {
		p.LastTestError = llmErrorText(terr)
		out["error"] = p.LastTestError
	} else {
		var answer map[string]interface{}
		json.Unmarshal(res.JSON, &answer)
		out["answer"], out["model"] = answer, res.Model
		out["input_tokens"], out["output_tokens"], out["fell_back"] = res.InputTokens, res.OutputTokens, res.FellBack
	}
	h.DB.Model(p).Select("last_tested_at", "last_test_ok", "last_test_error").Updates(p)
	out["profile"] = llmView(p)
	return c.JSON(out)
}

// llmErrorText is a failed call as an admin reads it.
func llmErrorText(err error) string {
	switch {
	case errors.Is(err, llm.ErrRefused):
		return "The model declined to answer the test."
	case errors.Is(err, llm.ErrNotJSON):
		return "The model answered, but not with the JSON asked for. Check that the model supports structured output."
	case errors.Is(err, llm.ErrTruncated):
		return "The answer was cut off at the token limit."
	}
	return err.Error()
}
