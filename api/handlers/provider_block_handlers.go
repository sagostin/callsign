package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// The provider's call blocks, for every tenant's calls (system admins).
// They are looked up for each call, so changes need no cache flush.

func (h *Handler) ListProviderBlocks(c *fiber.Ctx) error {
	blocks := []models.ProviderBlock{}
	if err := h.DB.Order("id DESC").Find(&blocks).Error; err != nil {
		h.logError("ROUTING", "ListProviderBlocks: not loaded", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve call blocks"})
	}
	return c.JSON(fiber.Map{"data": blocks})
}

func sameProviderBlock(db *gorm.DB, b *models.ProviderBlock) bool {
	var n int64
	db.Model(&models.ProviderBlock{}).Where("id <> ? AND match_type = ? AND number = ?", b.ID, b.MatchType, b.Number).Count(&n)
	return n > 0
}

func (h *Handler) providerBlock(c *fiber.Ctx, block *models.ProviderBlock) bool {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	return err == nil && h.DB.Where("id = ?", id).First(block).Error == nil
}

// SaveProviderBlock creates a rule (POST), or changes the given fields of
// one (PUT /:id).
func (h *Handler) SaveProviderBlock(c *fiber.Ctx) error {
	var in callBlockInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	block := models.ProviderBlock{Enabled: true}
	status := http.StatusCreated
	if c.Params("id") != "" {
		if !h.providerBlock(c, &block) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call block not found"})
		}
		status = http.StatusOK
	}
	rule := block.Rule()
	in.apply(&rule)
	if err := block.Take(rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if sameProviderBlock(h.DB, &block) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": errCallBlockExists})
	}
	// Not hits: a call may be counted meanwhile.
	if err := h.DB.Omit("hits", "last_hit_at").Save(&block).Error; err != nil {
		h.logError("ROUTING", "SaveProviderBlock: not saved", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save call block"})
	}
	return c.Status(status).JSON(fiber.Map{"data": block})
}

// ImportProviderBlocks adds a rule for each number. Numbers it can't add are
// returned with the reason; the rest go in.
func (h *Handler) ImportProviderBlocks(c *fiber.Ctx) error {
	var in struct {
		Numbers   []string `json:"numbers"`
		Direction string   `json:"direction"`
		Action    string   `json:"action"`
		Notes     string   `json:"notes"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if len(in.Numbers) > maxCallBlockImport {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("Import up to %d numbers at a time", maxCallBlockImport)})
	}
	added := 0
	skipped := []fiber.Map{}
	for _, n := range in.Numbers {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		skip := func(why string) { skipped = append(skipped, fiber.Map{"number": n, "error": why}) }
		var block models.ProviderBlock
		if err := block.Take(models.CallBlock{Number: n, Direction: in.Direction, Action: in.Action, Notes: strings.TrimSpace(in.Notes), Enabled: true}); err != nil {
			skip(sentence(err))
		} else if sameProviderBlock(h.DB, &block) {
			skip(errCallBlockExists)
		} else if err := h.DB.Create(&block).Error; err != nil {
			h.logError("ROUTING", "ImportProviderBlocks: not saved", h.reqFields(c, nil))
			skip("Couldn't be saved")
		} else {
			added++
		}
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"added": added, "skipped": skipped}})
}

func (h *Handler) DeleteProviderBlock(c *fiber.Ctx) error {
	var block models.ProviderBlock
	if !h.providerBlock(c, &block) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call block not found"})
	}
	if err := h.DB.Delete(&block).Error; err != nil {
		h.logError("ROUTING", "DeleteProviderBlock: not deleted", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete call block"})
	}
	return c.JSON(fiber.Map{"message": "Call block deleted"})
}
