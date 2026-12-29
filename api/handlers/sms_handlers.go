package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// SoundHandler handles sound/audio file API requests
type SoundHandler struct {
	DB *gorm.DB
}

// NewSoundHandler creates a new sound handler
func NewSoundHandler(db *gorm.DB) *SoundHandler {
	return &SoundHandler{DB: db}
}

// ListSounds returns all sounds for a tenant (+ system sounds)
func (h *SoundHandler) ListSounds(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var sounds []models.Sound
	h.DB.Where("tenant_id = ? OR tenant_id = 0 OR tenant_id IS NULL", tenantID).
		Order("category, name").Find(&sounds)

	return c.JSON(sounds)
}

// GetSound returns a specific sound
func (h *SoundHandler) GetSound(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var sound models.Sound
	if err := h.DB.Where("id = ? AND (tenant_id = ? OR tenant_id = 0)", id, tenantID).
		First(&sound).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Sound not found"})
	}

	return c.JSON(sound)
}

// CreateSound creates a new sound
func (h *SoundHandler) CreateSound(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var sound models.Sound
	if err := c.BodyParser(&sound); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	sound.TenantID = tenantID
	if err := h.DB.Create(&sound).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(sound)
}

// DeleteSound deletes a sound
func (h *SoundHandler) DeleteSound(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	// Cannot delete system sounds
	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.Sound{})
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Sound not found or cannot delete system sound"})
	}

	c.Status(http.StatusNoContent)
	return nil
}

// PhraseHandler handles phrase API requests
type PhraseHandler struct {
	DB *gorm.DB
}

// NewPhraseHandler creates a new phrase handler
func NewPhraseHandler(db *gorm.DB) *PhraseHandler {
	return &PhraseHandler{DB: db}
}

// ListPhrases returns all phrases
func (h *PhraseHandler) ListPhrases(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var phrases []models.Phrase
	h.DB.Where("tenant_id = ? OR tenant_id = 0 OR tenant_id IS NULL", tenantID).
		Order("macro_name").Find(&phrases)

	return c.JSON(phrases)
}

// CreatePhrase creates a new phrase
func (h *PhraseHandler) CreatePhrase(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var phrase models.Phrase
	if err := c.BodyParser(&phrase); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	phrase.TenantID = tenantID
	if err := h.DB.Create(&phrase).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(phrase)
}

// ChatplanHandler handles chatplan API requests
type ChatplanHandler struct {
	DB *gorm.DB
}

// NewChatplanHandler creates a new chatplan handler
func NewChatplanHandler(db *gorm.DB) *ChatplanHandler {
	return &ChatplanHandler{DB: db}
}

// ListChatplans returns all chatplans for a tenant
func (h *ChatplanHandler) ListChatplans(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var chatplans []models.Chatplan
	h.DB.Where("tenant_id = ? OR tenant_id = 0", tenantID).
		Order("\"order\" ASC").Find(&chatplans)

	return c.JSON(chatplans)
}

// CreateChatplan creates a new chatplan
func (h *ChatplanHandler) CreateChatplan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var chatplan models.Chatplan
	if err := c.BodyParser(&chatplan); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	chatplan.TenantID = tenantID
	if err := h.DB.Create(&chatplan).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(chatplan)
}

// UpdateChatplan updates a chatplan
func (h *ChatplanHandler) UpdateChatplan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var existing models.Chatplan
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&existing).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Chatplan not found"})
	}

	if err := bindRecord(c, &existing); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	existing.TenantID = tenantID
	h.DB.Save(&existing)
	return c.JSON(existing)
}

// DeleteChatplan deletes a chatplan
func (h *ChatplanHandler) DeleteChatplan(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.Chatplan{})
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Chatplan not found"})
	}

	c.Status(http.StatusNoContent)
	return nil
}
