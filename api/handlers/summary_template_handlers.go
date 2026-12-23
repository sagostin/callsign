package handlers

import (
	"errors"
	"net/http"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
)

// Summary templates: what a tenant (Tenant Settings → AI summaries) or the
// system (System → AI providers) adds to the built-in summary templates.

// summaryTemplateIn is a template as the editor sends it.
type summaryTemplateIn struct {
	Instructions  string                `json:"instructions"`
	Fields        []models.SummaryField `json:"fields"`
	Language      string                `json:"language"`
	UrgentSubject *bool                 `json:"urgent_subject"`
	// Transcript is a preview's own transcript; "" uses the sample.
	Transcript string `json:"transcript"`
}

// summaryTemplateView is one kind's template for the editor.
type summaryTemplateView struct {
	SourceType string `json:"source_type"`
	// Using is whose template applies: "tenant", "system" or "built_in".
	Using string `json:"using"`
	// Own is the viewer's own saved template; Inherited is what applies
	// without it (the system's, for a tenant).
	Own       *models.SummaryTemplate `json:"own"`
	Inherited *models.SummaryTemplate `json:"inherited"`
	// Builtin are the fields every summary of this kind has.
	Builtin []transcription.BuiltinField `json:"builtin_fields"`
	Sample  string                       `json:"sample_transcript"`
}

var summaryKinds = []string{models.AISourceVoicemail, models.AISourceRecording}

func templateView(h *Handler, tenantID *uint, kind string) summaryTemplateView {
	v := summaryTemplateView{SourceType: kind, Builtin: transcription.BuiltinFields(kind),
		Sample: transcription.SampleTranscript(kind)}
	v.Own = models.OwnSummaryTemplate(h.DB, tenantID, kind)
	if tenantID != nil {
		v.Inherited = models.OwnSummaryTemplate(h.DB, nil, kind)
	}
	switch {
	case v.Own != nil && tenantID != nil:
		v.Using = "tenant"
	case v.Own != nil || v.Inherited != nil:
		v.Using = "system"
	default:
		v.Using = "built_in"
	}
	return v
}

func summaryKind(c *fiber.Ctx) (string, error) {
	k := c.Params("kind")
	for _, x := range summaryKinds {
		if x == k {
			return k, nil
		}
	}
	return "", errors.New("A template is for voicemail or for call recordings")
}

func (h *Handler) listSummaryTemplates(c *fiber.Ctx, tenantID *uint) error {
	out := []summaryTemplateView{}
	for _, k := range summaryKinds {
		out = append(out, templateView(h, tenantID, k))
	}
	resp := fiber.Map{"data": out}
	if tenantID != nil {
		resp["summary"] = fiber.Map{
			models.AISourceVoicemail: transcription.SummaryAvailability(h.DB, *tenantID, models.AISourceVoicemail),
			models.AISourceRecording: transcription.SummaryAvailability(h.DB, *tenantID, models.AISourceRecording),
		}
	}
	return c.JSON(resp)
}

func (in summaryTemplateIn) template(kind string, tenantID *uint, by string) *models.SummaryTemplate {
	t := &models.SummaryTemplate{TenantID: tenantID, SourceType: kind, Instructions: in.Instructions,
		Fields: in.Fields, Language: in.Language, UrgentSubject: true, CreatedBy: by}
	if in.UrgentSubject != nil {
		t.UrgentSubject = *in.UrgentSubject
	}
	return t
}

func savedBy(c *fiber.Ctx) string {
	if claims := middleware.GetClaims(c); claims != nil {
		if claims.Username != "" {
			return claims.Username
		}
		return claims.Email
	}
	return ""
}

func (h *Handler) saveSummaryTemplate(c *fiber.Ctx, tenantID *uint) error {
	kind, err := summaryKind(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	var in summaryTemplateIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	t := in.template(kind, tenantID, savedBy(c))
	if err := transcription.ValidateTemplate(t); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := models.SaveSummaryTemplate(h.DB, t); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": templateView(h, tenantID, kind)})
}

func (h *Handler) resetSummaryTemplate(c *fiber.Ctx, tenantID *uint) error {
	kind, err := summaryKind(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if err := models.ResetSummaryTemplate(h.DB, tenantID, kind); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": templateView(h, tenantID, kind)})
}

func (h *Handler) previewSummaryTemplate(c *fiber.Ctx, tenantID *uint) error {
	kind, err := summaryKind(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	var in summaryTemplateIn
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	p, err := transcription.PreviewTemplate(c.UserContext(), h.DB, tenantID, in.template(kind, tenantID, ""), in.Transcript)
	var failed *transcription.PreviewFailed
	switch {
	case err == nil:
		return c.JSON(fiber.Map{"data": p})
	case errors.As(err, &failed):
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, transcription.ErrPreviewBusy), errors.Is(err, transcription.ErrSummaryQuota):
		return c.Status(http.StatusTooManyRequests).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, transcription.ErrNoModel), errors.Is(err, transcription.ErrNoOnPremModel):
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
}

func tenantPtr(c *fiber.Ctx) *uint {
	id := middleware.GetTenantID(c)
	return &id
}

// ListTenantSummaryTemplates: GET /api/tenant/summary-templates
func (h *Handler) ListTenantSummaryTemplates(c *fiber.Ctx) error {
	return h.listSummaryTemplates(c, tenantPtr(c))
}

// SaveTenantSummaryTemplate: PUT /api/tenant/summary-templates/:kind
func (h *Handler) SaveTenantSummaryTemplate(c *fiber.Ctx) error {
	return h.saveSummaryTemplate(c, tenantPtr(c))
}

// ResetTenantSummaryTemplate: DELETE /api/tenant/summary-templates/:kind
func (h *Handler) ResetTenantSummaryTemplate(c *fiber.Ctx) error {
	return h.resetSummaryTemplate(c, tenantPtr(c))
}

// PreviewTenantSummaryTemplate: POST /api/tenant/summary-templates/:kind/preview
func (h *Handler) PreviewTenantSummaryTemplate(c *fiber.Ctx) error {
	return h.previewSummaryTemplate(c, tenantPtr(c))
}

// ListSystemSummaryTemplates: GET /api/system/summary-templates
func (h *Handler) ListSystemSummaryTemplates(c *fiber.Ctx) error {
	return h.listSummaryTemplates(c, nil)
}

// SaveSystemSummaryTemplate: PUT /api/system/summary-templates/:kind
func (h *Handler) SaveSystemSummaryTemplate(c *fiber.Ctx) error {
	return h.saveSummaryTemplate(c, nil)
}

// ResetSystemSummaryTemplate: DELETE /api/system/summary-templates/:kind
func (h *Handler) ResetSystemSummaryTemplate(c *fiber.Ctx) error {
	return h.resetSummaryTemplate(c, nil)
}

// PreviewSystemSummaryTemplate: POST /api/system/summary-templates/:kind/preview
func (h *Handler) PreviewSystemSummaryTemplate(c *fiber.Ctx) error {
	return h.previewSummaryTemplate(c, nil)
}
