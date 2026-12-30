package handlers

import (
	"errors"
	"net/http"

	"callsign/models"
	"callsign/services/audio"

	"github.com/gofiber/fiber/v2"
)

// promptPack is the voice a request asks for, or the one calls use.
func (h *Handler) promptPack(c *fiber.Ctx, owner uint) string {
	if p := c.Query("pack", c.FormValue("pack")); p != "" {
		return p
	}
	if owner != 0 {
		if l := models.Language(h.DB, owner, nil); l != "" {
			return l
		}
	}
	return models.EnglishPack
}

// ListPrompts: GET /media/prompts?pack=: the built-in prompts of a voice.
func (h *Handler) ListPrompts(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	packs := []fiber.Map{}
	for _, p := range models.SoundPacks(0) {
		packs = append(packs, fiber.Map{"value": p.Path, "label": p.Label()})
	}
	pack := h.promptPack(c, owner)
	prompts, err := models.Prompts(owner, pack)
	if err != nil {
		prompts = []models.Prompt{}
	}
	return c.JSON(fiber.Map{"data": prompts, "packs": packs, "pack": pack})
}

// StreamPrompt: GET /media/prompts/stream?pack=&path=.
func (h *Handler) StreamPrompt(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	f, err := models.PromptAudio(owner, h.promptPack(c, owner), c.Query("path"))
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return sendAudio(c, f)
}

// ReplacePrompt: POST /media/prompts (multipart: pack, path, file).
func (h *Handler) ReplacePrompt(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	src, _, done, err := uploadedFile(c)
	if err != nil {
		return badRequest(c, err.Error())
	}
	defer done()
	err = models.ReplacePrompt(owner, h.promptPack(c, owner), c.FormValue("path"), func(outs []audio.Out) error {
		_, err := audio.Convert(c.Context(), src, outs...)
		return err
	})
	if errors.Is(err, models.ErrNoPrompt) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return h.audioError(c, "ReplacePrompt", err)
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "Prompt replaced"})
}

// RestorePrompt: DELETE /media/prompts?pack=&path=.
func (h *Handler) RestorePrompt(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	err := models.RestorePrompt(owner, h.promptPack(c, owner), c.Query("path"))
	if errors.Is(err, models.ErrNoPrompt) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		h.logError("MEDIA", "RestorePrompt: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The prompt couldn't be restored"})
	}
	return c.JSON(fiber.Map{"message": "Original restored"})
}
