package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/transcription"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// /recordings serves two tables: the audio library (models.Recording, used
// for greetings) and call recordings (models.CallRecording). Their ids can
// collide, so callers say which with ?kind=call or ?kind=library. Without it
// the list, get and delete use the library and stream/download try a call
// recording first (the older behaviour). Call recordings need the recording
// module; the library does not.
//
// A plain user (the phone portal) sees only the call recordings of their own
// extension; admins see the whole tenant's.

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

// callRecordingQuery is the call recordings the request may see: the
// tenant's, and for a plain user only their own extension's. A plain user
// with no extension sees none.
func (h *Handler) callRecordingQuery(c *fiber.Ctx) *gorm.DB {
	tenantID := middleware.GetTenantID(c)
	q := h.DB.Model(&models.CallRecording{}).Where("call_recordings.tenant_id = ?", tenantID)
	if middleware.GetRole(c) != models.RoleUser {
		return q
	}
	number := h.callerExtension(c, tenantID)
	if number == "" {
		return q.Where("1 = 0")
	}
	var ext models.Extension
	extID := uint(0)
	if h.DB.Select("id").Where("tenant_id = ? AND extension = ?", tenantID, number).First(&ext).Error == nil {
		extID = ext.ID
	}
	// The callee number is set by the PBX; a caller number from outside is
	// whatever the far end sent, so it only counts on calls that didn't come
	// in from outside.
	return q.Where(
		"call_recordings.extension_id = ? OR call_recordings.callee_number = ? OR (call_recordings.caller_number = ? AND call_recordings.direction <> ?)",
		extID, number, number, "inbound")
}

func (h *Handler) findCallRecording(c *fiber.Ctx) (*models.CallRecording, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var rec models.CallRecording
	err := h.callRecordingQuery(c).Where("call_recordings.id = ?", id).First(&rec).Error
	return &rec, err
}

func (h *Handler) listCallRecordings(c *fiber.Ctx) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	q := h.callRecordingQuery(c)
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
	out := fiber.Map{"data": recs, "transcription": transcription.RecordingAvailability(h.DB, middleware.GetTenantID(c))}
	if middleware.GetRole(c) != models.RoleUser {
		if s, err := models.RecordingStorageOf(h.DB, middleware.GetTenantID(c)); err == nil {
			out["storage"] = s
		}
	}
	return c.JSON(out)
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
	if err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := models.DeleteSummaries(tx, models.AISourceRecording, rec.ID); err != nil {
			return err
		}
		if err := models.DeleteRecordingTranscripts(tx, rec.ID); err != nil {
			return err
		}
		return tx.Delete(rec).Error
	}); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete recording"})
	}
	if p, ok := fileUnder(models.CallRecordingsRoot, rec.FilePath); ok {
		_ = os.Remove(p)
	}
	return c.JSON(fiber.Map{"message": "Recording deleted"})
}

// sendCallRecording streams (or, with download, attaches) a call recording.
// Only files under CallRecordingsRoot are served, whatever the row says.
func (h *Handler) sendCallRecording(c *fiber.Ctx, rec *models.CallRecording, download bool) error {
	if resp, blocked := h.callRecordingsBlocked(c); blocked {
		return resp
	}
	path, ok := fileUnder(models.CallRecordingsRoot, rec.FilePath)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording file not found"})
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording file not found"})
	}
	name := rec.FileName
	if name == "" {
		name = filepath.Base(path)
	}
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	c.Set(fiber.HeaderContentDisposition, contentDisposition(disposition, name))
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return c.SendFile(path)
}

// fileUnder returns p cleaned when it is an absolute path strictly inside
// root, so a stored path can't be used to read or delete other files.
func fileUnder(root, p string) (string, bool) {
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	clean := filepath.Clean(p)
	rel, err := filepath.Rel(filepath.Clean(root), clean)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return clean, true
}

// contentDisposition builds a Content-Disposition header with a filename
// reduced to safe characters, so a stored name can't break the header.
func contentDisposition(kind, name string) string {
	safe := safeFileName(name)
	if safe == "" {
		safe = "recording.wav"
	}
	return kind + `; filename="` + safe + `"`
}

// safeFileName keeps the base name's letters, digits, dot, dash and
// underscore; anything else becomes an underscore.
func safeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" || name == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return strings.TrimLeft(b.String(), ".")
}
