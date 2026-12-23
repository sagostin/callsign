package handlers

import (
	"net/http"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/llm"
	"callsign/services/speech"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Speech and language model profiles have two owners: the system (System →
// AI providers) and, for a tenant bringing its own keys, the tenant
// (Tenant Settings → AI providers). The handlers are shared; owner nil is
// the system.

// ownedBy limits a query to one owner's profiles.
func ownedBy(db *gorm.DB, owner *uint) *gorm.DB {
	if owner == nil {
		return db.Where("tenant_id IS NULL")
	}
	return db.Where("tenant_id = ?", *owner)
}

// ---- System ----

// ListSpeechProfiles: GET /system/speech-profiles
func (h *Handler) ListSpeechProfiles(c *fiber.Ctx) error { return h.listSpeechProfiles(c, nil) }

// CreateSpeechProfile: POST /system/speech-profiles. The first one
// becomes the default.
func (h *Handler) CreateSpeechProfile(c *fiber.Ctx) error { return h.createSpeechProfile(c, nil) }

// UpdateSpeechProfile: PUT /system/speech-profiles/:id
func (h *Handler) UpdateSpeechProfile(c *fiber.Ctx) error { return h.updateSpeechProfile(c, nil) }

// MakeDefaultSpeechProfile: POST /system/speech-profiles/:id/default
func (h *Handler) MakeDefaultSpeechProfile(c *fiber.Ctx) error {
	return h.makeDefaultSpeechProfile(c, nil)
}

// DeleteSpeechProfile: DELETE /system/speech-profiles/:id. Deleting the
// default makes the oldest remaining profile the default.
func (h *Handler) DeleteSpeechProfile(c *fiber.Ctx) error { return h.deleteSpeechProfile(c, nil) }

// TestSpeechProfile: POST /system/speech-profiles/:id/test
func (h *Handler) TestSpeechProfile(c *fiber.Ctx) error { return h.testSpeechProfile(c, nil) }

// SpeechProfileVoices: GET /system/speech-profiles/:id/voices
func (h *Handler) SpeechProfileVoices(c *fiber.Ctx) error { return h.speechProfileVoices(c, nil) }

// SpeakSpeechProfile: POST /system/speech-profiles/:id/speak
func (h *Handler) SpeakSpeechProfile(c *fiber.Ctx) error { return h.speakSpeechProfile(c, nil) }

// ListLLMProfiles: GET /system/llm-profiles
func (h *Handler) ListLLMProfiles(c *fiber.Ctx) error { return h.listLLMProfiles(c, nil) }

// CreateLLMProfile: POST /system/llm-profiles. The first one becomes the
// default.
func (h *Handler) CreateLLMProfile(c *fiber.Ctx) error { return h.createLLMProfile(c, nil) }

// UpdateLLMProfile: PUT /system/llm-profiles/:id
func (h *Handler) UpdateLLMProfile(c *fiber.Ctx) error { return h.updateLLMProfile(c, nil) }

// MakeDefaultLLMProfile: POST /system/llm-profiles/:id/default
func (h *Handler) MakeDefaultLLMProfile(c *fiber.Ctx) error { return h.makeDefaultLLMProfile(c, nil) }

// DeleteLLMProfile: DELETE /system/llm-profiles/:id
func (h *Handler) DeleteLLMProfile(c *fiber.Ctx) error { return h.deleteLLMProfile(c, nil) }

// TestLLMProfile: POST /system/llm-profiles/:id/test
func (h *Handler) TestLLMProfile(c *fiber.Ctx) error { return h.testLLMProfile(c, nil) }

// ---- Tenant (bring your own key) ----

// byokOwner is the tenant, when its plan lets it use its own providers.
// Listing and deleting work either way, so a tenant can see and remove
// what it set up before the plan changed.
func (h *Handler) byokOwner(c *fiber.Ctx, needAllowed bool) (*uint, error) {
	id := middleware.GetTenantID(c)
	if needAllowed && !models.TranscriptionSettingsFor(h.DB, id).AllowBYOK {
		return nil, c.Status(http.StatusForbidden).JSON(fiber.Map{"error": transcription.ErrBYOKOff.Error()})
	}
	return &id, nil
}

// byokContext is what the tenant page shows above its own providers: whether
// it may use them, and what its calls use without them.
func (h *Handler) byokContext(tenantID uint) fiber.Map {
	set := models.TranscriptionSettingsFor(h.DB, tenantID)
	out := fiber.Map{"allowed": set.AllowBYOK, "third_party": set.AllowThirdParty}
	if p, err := transcription.SystemSpeechProfileFor(h.DB, tenantID); err == nil {
		out["system_speech"] = fiber.Map{"name": p.Name, "destination": speech.Host(p)}
	}
	if p, err := transcription.SystemLLMProfileFor(h.DB, tenantID); err == nil {
		out["system_model"] = fiber.Map{"name": p.Name, "destination": llm.Host(p)}
	}
	return out
}

// ListTenantSpeechProfiles: GET /api/tenant/speech-profiles
func (h *Handler) ListTenantSpeechProfiles(c *fiber.Ctx) error {
	id := middleware.GetTenantID(c)
	var rows []models.SpeechProfile
	ownedBy(h.DB, &id).Order("is_default DESC, name").Find(&rows)
	out := make([]speechProfileView, len(rows))
	for i := range rows {
		out[i] = speechView(&rows[i])
	}
	return c.JSON(fiber.Map{"data": out, "formats": speech.Formats, "byok": h.byokContext(id)})
}

// CreateTenantSpeechProfile: POST /api/tenant/speech-profiles. The
// tenant's first one is put in use.
func (h *Handler) CreateTenantSpeechProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.createSpeechProfile(c, owner)
}

// UpdateTenantSpeechProfile: PUT /api/tenant/speech-profiles/:id
func (h *Handler) UpdateTenantSpeechProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.updateSpeechProfile(c, owner)
}

// UseTenantSpeechProfile: POST /api/tenant/speech-profiles/:id/default
// puts the provider in use for the tenant.
func (h *Handler) UseTenantSpeechProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.makeDefaultSpeechProfile(c, owner)
}

// UseSystemSpeechProfile: DELETE /api/tenant/speech-profiles/default goes
// back to the system's provider, keeping the tenant's.
func (h *Handler) UseSystemSpeechProfile(c *fiber.Ctx) error {
	id := middleware.GetTenantID(c)
	ownedBy(h.DB.Model(&models.SpeechProfile{}), &id).Update("is_default", false)
	return h.ListTenantSpeechProfiles(c)
}

// DeleteTenantSpeechProfile: DELETE /api/tenant/speech-profiles/:id
func (h *Handler) DeleteTenantSpeechProfile(c *fiber.Ctx) error {
	owner, _ := h.byokOwner(c, false)
	return h.deleteSpeechProfile(c, owner)
}

// TestTenantSpeechProfile: POST /api/tenant/speech-profiles/:id/test
func (h *Handler) TestTenantSpeechProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.testSpeechProfile(c, owner)
}

// TenantSpeechProfileVoices: GET /api/tenant/speech-profiles/:id/voices
func (h *Handler) TenantSpeechProfileVoices(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, false)
	if owner == nil {
		return err
	}
	return h.speechProfileVoices(c, owner)
}

// SpeakTenantSpeechProfile: POST /api/tenant/speech-profiles/:id/speak
func (h *Handler) SpeakTenantSpeechProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.speakSpeechProfile(c, owner)
}

// ListTenantLLMProfiles: GET /api/tenant/llm-profiles
func (h *Handler) ListTenantLLMProfiles(c *fiber.Ctx) error {
	id := middleware.GetTenantID(c)
	var rows []models.LLMProfile
	ownedBy(h.DB, &id).Order("is_default DESC, name").Find(&rows)
	out := make([]llmProfileView, len(rows))
	for i := range rows {
		out[i] = llmView(&rows[i])
	}
	return c.JSON(fiber.Map{"data": out, "formats": llm.Formats, "byok": h.byokContext(id)})
}

// CreateTenantLLMProfile: POST /api/tenant/llm-profiles
func (h *Handler) CreateTenantLLMProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.createLLMProfile(c, owner)
}

// UpdateTenantLLMProfile: PUT /api/tenant/llm-profiles/:id
func (h *Handler) UpdateTenantLLMProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.updateLLMProfile(c, owner)
}

// UseTenantLLMProfile: POST /api/tenant/llm-profiles/:id/default
func (h *Handler) UseTenantLLMProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.makeDefaultLLMProfile(c, owner)
}

// UseSystemLLMProfile: DELETE /api/tenant/llm-profiles/default
func (h *Handler) UseSystemLLMProfile(c *fiber.Ctx) error {
	id := middleware.GetTenantID(c)
	ownedBy(h.DB.Model(&models.LLMProfile{}), &id).Update("is_default", false)
	return h.ListTenantLLMProfiles(c)
}

// DeleteTenantLLMProfile: DELETE /api/tenant/llm-profiles/:id
func (h *Handler) DeleteTenantLLMProfile(c *fiber.Ctx) error {
	owner, _ := h.byokOwner(c, false)
	return h.deleteLLMProfile(c, owner)
}

// TestTenantLLMProfile: POST /api/tenant/llm-profiles/:id/test
func (h *Handler) TestTenantLLMProfile(c *fiber.Ctx) error {
	owner, err := h.byokOwner(c, true)
	if owner == nil {
		return err
	}
	return h.testLLMProfile(c, owner)
}
