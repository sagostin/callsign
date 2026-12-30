package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/speech"
	"callsign/services/transcription"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// =====================
// Admin Greeting Script Handlers
// =====================

// ListGreetingScripts returns all greeting scripts for the tenant
func (h *Handler) ListGreetingScripts(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("GREETINGS", "ListGreetingScripts: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	var scripts []models.GreetingScript
	query := h.DB.Where("tenant_id = ? AND user_id IS NULL", tenantID)

	// Filters
	if category := c.Query("category"); category != "" {
		query = query.Where("category = ?", category)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if search := c.Query("search"); search != "" {
		search = "%" + search + "%"
		query = query.Where("name ILIKE ? OR description ILIKE ?", search, search)
	}

	if err := query.Order("updated_at DESC").Find(&scripts).Error; err != nil {
		h.logError("GREETINGS", "ListGreetingScripts: Failed to fetch scripts", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch scripts"})
	}

	return c.JSON(fiber.Map{"data": scripts})
}

// GetGreetingScript returns a single greeting script
func (h *Handler) GetGreetingScript(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.DB.Where("id = ? AND tenant_id = ? AND user_id IS NULL", id, tenantID).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Script not found"})
	}

	return c.JSON(fiber.Map{"data": script})
}

// CreateGreetingScript creates a new greeting script
func (h *Handler) CreateGreetingScript(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("GREETINGS", "CreateGreetingScript: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	var input struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		ScriptText  string  `json:"script_text"`
		Category    string  `json:"category"`
		Provider    string  `json:"provider"`
		VoiceID     string  `json:"voice_id"`
		Speed       float64 `json:"speed"`
		Pitch       float64 `json:"pitch"`
		Language    string  `json:"language"`
		Generate    bool    `json:"generate"` // If true, generate audio immediately
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if input.Name == "" || input.ScriptText == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Name and script text are required"})
	}

	// Defaults
	if input.Provider == "" {
		input.Provider = "flite"
	}
	if input.VoiceID == "" {
		input.VoiceID = "default"
	}
	if input.Speed == 0 {
		input.Speed = 1.0
	}
	if input.Pitch == 0 {
		input.Pitch = 1.0
	}
	if input.Language == "" {
		input.Language = "en-US"
	}
	if input.Category == "" {
		input.Category = "custom"
	}

	script := models.GreetingScript{
		TenantID:    &tenantID,
		Name:        input.Name,
		Description: input.Description,
		ScriptText:  input.ScriptText,
		Category:    input.Category,
		VoiceID:     input.VoiceID,
		Speed:       input.Speed,
		Pitch:       input.Pitch,
		Language:    input.Language,
		Status:      models.GreetingStatusDraft,
	}
	if msg := greetingTextOK(input.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.greetingVoice(&script, tenantID, input.Provider); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&script).Error; err != nil {
		h.logError("GREETINGS", "CreateGreetingScript: Failed to create", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create script"})
	}

	// Auto-generate if requested
	if input.Generate {
		h.generateGreetingAudio(&script, tenantID)
		h.DB.Save(&script)
	}

	h.logInfo("GREETINGS", "CreateGreetingScript: Created successfully", h.reqFields(c, map[string]interface{}{"script_id": script.ID}))
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": script})
}

// UpdateGreetingScript updates an existing greeting script
func (h *Handler) UpdateGreetingScript(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.DB.Where("id = ? AND tenant_id = ? AND user_id IS NULL", id, tenantID).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Script not found"})
	}

	var input struct {
		Name        string  `json:"name"`
		Description string  `json:"description"`
		ScriptText  string  `json:"script_text"`
		Category    string  `json:"category"`
		Provider    string  `json:"provider"`
		VoiceID     string  `json:"voice_id"`
		Speed       float64 `json:"speed"`
		Pitch       float64 `json:"pitch"`
		Language    string  `json:"language"`
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if input.Name != "" {
		script.Name = input.Name
	}
	script.Description = input.Description
	if input.ScriptText != "" {
		script.ScriptText = input.ScriptText
	}
	if input.Category != "" {
		script.Category = input.Category
	}
	if input.Provider != "" {
		if err := h.greetingVoice(&script, greetingTenant(&script), input.Provider); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if msg := greetingTextOK(script.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if input.VoiceID != "" {
		script.VoiceID = input.VoiceID
	}
	if input.Speed > 0 {
		script.Speed = input.Speed
	}
	if input.Pitch > 0 {
		script.Pitch = input.Pitch
	}
	if input.Language != "" {
		script.Language = input.Language
	}

	if err := h.DB.Save(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update script"})
	}

	return c.JSON(fiber.Map{"data": script})
}

// DeleteGreetingScript deletes a greeting script and its generated file
func (h *Handler) DeleteGreetingScript(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.DB.Where("id = ? AND tenant_id = ? AND user_id IS NULL", id, tenantID).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Script not found"})
	}

	// Delete generated file if exists
	if script.FilePath != "" {
		os.Remove(script.FilePath)
	}

	if err := h.DB.Delete(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete script"})
	}

	return c.JSON(fiber.Map{"message": "Script deleted successfully"})
}

// GenerateGreeting triggers audio generation for a greeting script
func (h *Handler) GenerateGreeting(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Script not found"})
	}

	h.generateGreetingAudio(&script, tenantID)

	if err := h.DB.Save(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save generated file info"})
	}

	if script.Status == models.GreetingStatusError {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": script.Error, "data": script})
	}

	return c.JSON(fiber.Map{"message": "Audio generated successfully", "data": script})
}

// StreamGreeting serves the generated audio file for playback
func (h *Handler) StreamGreeting(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		// Fallback to JWT tenant
		tenantID = middleware.GetTenantID(c)
	}
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Script not found"})
	}

	if script.FilePath == "" || script.Status != models.GreetingStatusReady {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No audio file generated yet"})
	}

	if _, err := os.Stat(script.FilePath); os.IsNotExist(err) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Audio file not found on disk"})
	}

	c.Set("Content-Type", "audio/wav")
	c.Set("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", script.FileName))
	return c.SendFile(script.FilePath)
}

// fliteVoices are the built-in voices, on our servers.
var fliteVoices = []fiber.Map{
	{"provider": "flite", "voice_id": "default", "name": "Default (Flite)", "language": "en-US", "gender": "male"},
	{"provider": "flite", "voice_id": "kal", "name": "Kal (Flite)", "language": "en-US", "gender": "male"},
	{"provider": "flite", "voice_id": "slt", "name": "SLT (Flite)", "language": "en-US", "gender": "female"},
	{"provider": "flite", "voice_id": "rms", "name": "RMS (Flite)", "language": "en-US", "gender": "male"},
	{"provider": "flite", "voice_id": "awb", "name": "AWB (Flite)", "language": "en-US", "gender": "male"},
}

// providerKey is how the greeting pages name a voice provider: "flite",
// or "profile:<id>" for a speech profile that speaks.
func providerKey(id uint) string { return "profile:" + strconv.FormatUint(uint64(id), 10) }

// ListTTSVoices: GET /api/greetings/voices: the voices this tenant can
// use, built-in and from its speech profiles that speak.
func (h *Handler) ListTTSVoices(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		tenantID = middleware.GetTenantID(c)
	}
	voices := append([]fiber.Map{}, fliteVoices...)
	providers := []fiber.Map{{"id": "flite", "name": "Built-in voice", "destination": "our servers", "available": true}}
	ctx, cancel := context.WithTimeout(c.Context(), 15*time.Second)
	defer cancel()
	for _, p := range transcription.SpeakingProfiles(h.DB, tenantID) {
		key := providerKey(p.ID)
		providers = append(providers, fiber.Map{"id": key, "name": p.Name, "format": p.Format,
			"destination": speech.Host(&p), "own": p.TenantID != nil, "available": true,
			"max_chars": speech.SpeakFormats[p.Format].MaxChars})
		for _, v := range speech.Voices(ctx, &p) {
			voices = append(voices, fiber.Map{"provider": key, "voice_id": v.ID, "name": v.Name, "gender": v.Gender})
		}
	}
	return c.JSON(fiber.Map{"data": voices, "providers": providers})
}

// greetingVoice checks a greeting's voice provider: "flite" (or empty),
// "profile:<id>", or an old format name, which takes the tenant's first
// profile in that format. It sets the script's provider and profile.
func (h *Handler) greetingVoice(script *models.GreetingScript, tenantID uint, provider string) error {
	provider = strings.TrimSpace(provider)
	switch {
	case provider == "" || provider == "flite":
		script.Provider, script.ProfileID = "flite", nil
		return nil
	case strings.HasPrefix(provider, "profile:"):
		id, err := strconv.ParseUint(strings.TrimPrefix(provider, "profile:"), 10, 32)
		if err != nil {
			return transcription.ErrNoSpeaker
		}
		p, err := transcription.SpeakingProfile(h.DB, tenantID, uint(id))
		if err != nil {
			return err
		}
		script.Provider, script.ProfileID = models.TTSProvider(p.Format), &p.ID
		return nil
	}
	p, err := transcription.SpeakingProfileOfFormat(h.DB, tenantID, provider)
	if err != nil {
		return err
	}
	script.Provider, script.ProfileID = models.TTSProvider(p.Format), &p.ID
	return nil
}

// maxGreetingChars is the longest greeting text saved.
const maxGreetingChars = 5000

func greetingTextOK(text string) string {
	if len([]rune(text)) > maxGreetingChars {
		return fmt.Sprintf("The text is limited to %d characters", maxGreetingChars)
	}
	return ""
}

// =====================
// User Greeting Handlers (Voicemail)
// =====================

// ListUserGreetings returns the current user's greeting scripts
func (h *Handler) ListUserGreetings(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var scripts []models.GreetingScript
	if err := h.ownGreetings(claims).Order("updated_at DESC").Find(&scripts).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch greetings"})
	}

	type greeting struct {
		models.GreetingScript
		Active bool `json:"active"` // callers hear it
	}
	box := h.greetingBox(claims)
	list := make([]greeting, len(scripts))
	for i, g := range scripts {
		list[i] = greeting{g, box != nil && g.FilePath != "" && g.FilePath == box.GreetingPath}
	}
	return c.JSON(fiber.Map{"data": list})
}

// ownGreetings are the greetings of whoever is signed in. People who sign in
// with their extension have no user, so theirs go by the extension.
func (h *Handler) ownGreetings(claims *middleware.Claims) *gorm.DB {
	q := h.DB.Where("extension_id IS NULL AND user_id = ? AND user_id <> 0", claims.UserID)
	if claims.ExtensionID != nil {
		q = h.DB.Where("extension_id = ?", *claims.ExtensionID)
	}
	if claims.TenantID != nil {
		q = q.Where("tenant_id = ?", *claims.TenantID)
	}
	return q
}

// greetingBox is the voicemail box of whoever is signed in, nil if none.
func (h *Handler) greetingBox(claims *middleware.Claims) *models.VoicemailBox {
	if claims.TenantID == nil {
		return nil
	}
	number := h.ownMailbox(claims, *claims.TenantID)
	if number == "" {
		return nil
	}
	var box models.VoicemailBox
	if h.DB.Where("extension = ? AND tenant_id = ?", number, *claims.TenantID).First(&box).Error != nil {
		return nil
	}
	return &box
}

// CreateUserGreeting creates a user's voicemail greeting
func (h *Handler) CreateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var input struct {
		Name       string  `json:"name"`
		ScriptText string  `json:"script_text"`
		Provider   string  `json:"provider"`
		VoiceID    string  `json:"voice_id"`
		Speed      float64 `json:"speed"`
		Language   string  `json:"language"`
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if input.ScriptText == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Script text is required"})
	}

	if input.Name == "" {
		input.Name = "Voicemail Greeting"
	}
	if input.Provider == "" {
		input.Provider = "flite"
	}
	if input.VoiceID == "" {
		input.VoiceID = "default"
	}
	if input.Speed == 0 {
		input.Speed = 1.0
	}
	if input.Language == "" {
		input.Language = "en-US"
	}

	userID := claims.UserID
	script := models.GreetingScript{
		TenantID:    claims.TenantID,
		UserID:      &userID,
		ExtensionID: claims.ExtensionID,
		Name:        input.Name,
		ScriptText:  input.ScriptText,
		Category:    "voicemail",
		VoiceID:     input.VoiceID,
		Speed:       input.Speed,
		Pitch:       1.0,
		Language:    input.Language,
		Status:      models.GreetingStatusDraft,
	}
	if msg := greetingTextOK(input.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.greetingVoice(&script, greetingTenant(&script), input.Provider); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create greeting"})
	}

	// Auto-generate
	var tenantID uint
	if claims.TenantID != nil {
		tenantID = *claims.TenantID
	}
	h.generateGreetingAudio(&script, tenantID)
	h.DB.Save(&script)

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": script})
}

// UpdateUserGreeting updates a user greeting
func (h *Handler) UpdateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	var input struct {
		Name       string  `json:"name"`
		ScriptText string  `json:"script_text"`
		Provider   string  `json:"provider"`
		VoiceID    string  `json:"voice_id"`
		Speed      float64 `json:"speed"`
		Language   string  `json:"language"`
		Regenerate bool    `json:"regenerate"`
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if input.Name != "" {
		script.Name = input.Name
	}
	if input.ScriptText != "" {
		script.ScriptText = input.ScriptText
	}
	if input.Provider != "" {
		if err := h.greetingVoice(&script, greetingTenant(&script), input.Provider); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if msg := greetingTextOK(script.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if input.VoiceID != "" {
		script.VoiceID = input.VoiceID
	}
	if input.Speed > 0 {
		script.Speed = input.Speed
	}
	if input.Language != "" {
		script.Language = input.Language
	}

	if input.Regenerate {
		var tenantID uint
		if claims.TenantID != nil {
			tenantID = *claims.TenantID
		}
		h.generateGreetingAudio(&script, tenantID)
	}

	if err := h.DB.Save(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update greeting"})
	}

	return c.JSON(fiber.Map{"data": script})
}

// DeleteUserGreeting deletes a user's greeting
func (h *Handler) DeleteUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if err := h.DB.Delete(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete greeting"})
	}
	// A mailbox that played it goes back to the standard greeting.
	if script.FilePath != "" {
		if box := h.greetingBox(claims); box != nil && box.GreetingPath == script.FilePath {
			h.resetGreeting(box)
		}
		os.Remove(script.FilePath)
	}

	return c.JSON(fiber.Map{"message": "Greeting deleted successfully"})
}

// ActivateUserGreeting sets a greeting as the active voicemail greeting
func (h *Handler) ActivateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if script.Status != models.GreetingStatusReady || script.FilePath == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Greeting audio is not ready"})
	}

	box := h.greetingBox(claims)
	if box == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "You have no voicemail box"})
	}
	old := box.GreetingPath
	if err := h.DB.Model(box).Updates(map[string]interface{}{"greeting_path": script.FilePath, "greeting_type": "custom"}).Error; err != nil {
		h.logError("GREETINGS", "ActivateUserGreeting: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be used"})
	}
	if old != script.FilePath {
		models.DropGreetingFile(h.DB, old)
	}

	return c.JSON(fiber.Map{
		"message": "Greeting activated as voicemail greeting",
		"data":    script,
	})
}

// StreamUserGreeting streams a user's generated greeting audio
func (h *Handler) StreamUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if script.FilePath == "" || script.Status != models.GreetingStatusReady {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No audio file generated"})
	}

	if _, err := os.Stat(script.FilePath); os.IsNotExist(err) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Audio file not found on disk"})
	}

	c.Set("Content-Type", "audio/wav")
	c.Set("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", script.FileName))
	return c.SendFile(script.FilePath)
}

// =====================
// Audio Generation Core
// =====================

// generateGreetingAudio synthesizes audio from script text using the configured TTS engine.
// Updates the script in-place with file path, status, etc.
func (h *Handler) generateGreetingAudio(script *models.GreetingScript, tenantID uint) {
	script.Status = models.GreetingStatusGenerating
	script.Error = ""

	// Build output path
	storageRoot := h.Config.MediaBasePath
	if storageRoot == "" {
		storageRoot = "/usr/share/freeswitch/sounds"
	}

	var greetingsDir string
	if tenantID > 0 {
		greetingsDir = filepath.Join(storageRoot, "tenants", strconv.FormatUint(uint64(tenantID), 10), "greetings")
	} else {
		greetingsDir = filepath.Join(storageRoot, "greetings")
	}

	if err := os.MkdirAll(greetingsDir, 0755); err != nil {
		script.Status = models.GreetingStatusError
		script.Error = fmt.Sprintf("Failed to create directory: %v", err)
		return
	}

	// Generate unique filename
	fileName := fmt.Sprintf("%s.wav", uuid.New().String()[:12])
	outPath := filepath.Join(greetingsDir, fileName)

	if err := h.synthesizeGreeting(script, tenantID, outPath); err != nil {
		script.Status = models.GreetingStatusError
		script.Error = err.Error()
		os.Remove(outPath)
		return
	}

	// Get file info
	info, statErr := os.Stat(outPath)
	if statErr != nil {
		script.Status = models.GreetingStatusError
		script.Error = fmt.Sprintf("Generated file not found: %v", statErr)
		return
	}

	// Mailboxes that play it follow it to its new file.
	if script.FilePath != "" && script.FilePath != outPath {
		h.DB.Model(&models.VoicemailBox{}).Where("tenant_id = ? AND greeting_path = ?", tenantID, script.FilePath).Update("greeting_path", outPath)
		os.Remove(script.FilePath)
	}

	now := time.Now()
	script.FilePath = outPath
	script.FileName = fileName
	script.FileSize = info.Size()
	script.GeneratedAt = &now
	script.Status = models.GreetingStatusReady
}

// synthesizeFlite generates audio using the local flite TTS engine
func synthesizeFlite(text, voice, outPath string) error {
	args := []string{"-t", text, "-o", outPath}
	if voice != "" && voice != "default" {
		args = append([]string{"-voice", voice}, args...)
	}
	cmd := exec.Command("flite", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("flite synthesis failed: %s: %w", string(out), err)
	}
	return nil
}

// greetingTenant is the tenant a greeting belongs to (0 if none).
func greetingTenant(g *models.GreetingScript) uint {
	if g.TenantID != nil {
		return *g.TenantID
	}
	return 0
}

// synthesizeGreeting speaks a greeting into outPath: through its speech
// profile, checked again now since the tenant's rules may have changed,
// or with Flite.
func (h *Handler) synthesizeGreeting(script *models.GreetingScript, tenantID uint, outPath string) error {
	if script.ProfileID == nil && script.Provider != "" && script.Provider != "flite" {
		// Saved before profiles: the tenant's first profile in that format.
		if err := h.greetingVoice(script, tenantID, string(script.Provider)); err != nil {
			return err
		}
	}
	if script.ProfileID == nil {
		return synthesizeFlite(script.ScriptText, script.VoiceID, outPath)
	}
	p, err := transcription.SpeakingProfile(h.DB, tenantID, *script.ProfileID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(p.TimeoutSec+5)*time.Second)
	defer cancel()
	audio, err := speech.Speak(ctx, p, script.ScriptText, script.VoiceID, script.Speed)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, audio, 0o644)
}
