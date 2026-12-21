package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// /recordings serves two tables: the audio library (models.Recording, used
// for greetings) and call recordings (models.CallRecording). Their ids can
// collide, so callers say which with ?kind=call or ?kind=library. Without it
// the list, get and delete use the library and stream/download try a call
// recording first (the older behaviour). Call recordings need the recording
// module; the library does not.

const (
	recordingKindCall    = "call"
	recordingKindLibrary = "library"
)

func recordingKind(c *fiber.Ctx) string { return c.Query("kind") }

// callRecordingsBlocked writes the module_disabled response when the tenant
// has call recording off.
func (h *Handler) callRecordingsBlocked(c *fiber.Ctx) (error, bool) {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 || models.ModuleEnabled(h.DB, tenantID, models.ModuleRecording) {
		return nil, false
	}
	return c.Status(http.StatusForbidden).JSON(fiber.Map{
		"error":  "Call recording is turned off for this tenant",
		"code":   "module_disabled",
		"module": models.ModuleRecording,
	}), true
}

func (h *Handler) findCallRecording(c *fiber.Ctx) (*models.CallRecording, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var rec models.CallRecording
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&rec).Error
	return &rec, err
}

func (h *Handler) listCallRecordings(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	q := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c))
	if ext := c.Query("extension"); ext != "" {
		q = q.Where("caller_number = ? OR callee_number = ?", ext, ext)
	}
	limit, _ := strconv.Atoi(c.Query("limit", "500"))
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	var recs []models.CallRecording
	if err := q.Order("start_time DESC").Limit(limit).Find(&recs).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch recordings"})
	}
	return c.JSON(fiber.Map{"data": recs})
}

func (h *Handler) getCallRecording(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	rec, err := h.findCallRecording(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	return c.JSON(fiber.Map{"data": rec})
}

// deleteCallRecording removes the row and its file. Deleting is allowed with
// the module off, so a tenant can still clear old recordings.
func (h *Handler) deleteCallRecording(c *fiber.Ctx) error {
	rec, err := h.findCallRecording(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	if err := h.DB.Delete(rec).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete recording"})
	}
	if p := filepath.Clean(rec.FilePath); strings.HasPrefix(p, models.CallRecordingsRoot+string(os.PathSeparator)) {
		_ = os.Remove(p)
	}
	return c.JSON(fiber.Map{"message": "Recording deleted"})
}

// sendCallRecording streams (or, with download, attaches) a call recording.
func (h *Handler) sendCallRecording(c *fiber.Ctx, rec *models.CallRecording, download bool) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	if rec.FilePath == "" {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording file not found"})
	}
	if download {
		name := rec.FileName
		if name == "" {
			name = "recording.wav"
		}
		c.Set("Content-Disposition", "attachment; filename="+name)
	}
	return c.SendFile(rec.FilePath)
}
