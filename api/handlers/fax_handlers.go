package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/fax/render"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// FaxHandler handles fax-related API requests
type FaxHandler struct {
	Handler *Handler

	renderOnce sync.Once
	render     *render.Renderer
}

// NewFaxHandler creates a new FaxHandler
func NewFaxHandler(h *Handler) *FaxHandler {
	return &FaxHandler{Handler: h}
}

// --- Fax Box CRUD ---

// ListFaxBoxes returns all fax boxes for the current tenant
func (fh *FaxHandler) ListFaxBoxes(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var boxes []models.FaxBox
	query := fh.Handler.DB.Where("tenant_id = ?", tenantID)
	// A plain user sees the boxes on their own extension.
	if middleware.GetRole(c) == models.RoleUser {
		ext := fh.Handler.callerExtension(c, tenantID)
		query = query.Where("extension = ? AND extension <> ''", ext)
	}

	// Optional search
	if search := c.Query("search"); search != "" {
		query = query.Where("name ILIKE ? OR did ILIKE ?", "%"+search+"%", "%"+search+"%")
	}

	if err := query.Find(&boxes).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list fax boxes"})
	}

	return c.JSON(boxes)
}

// CreateFaxBox creates a new fax box
func (fh *FaxHandler) CreateFaxBox(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Tenant ID required"})
	}

	var box models.FaxBox
	if err := c.BodyParser(&box); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	box.TenantID = tenantID
	box.UUID = uuid.New()
	if msg := validFaxBoxMode(fh.Handler.DB, tenantID, &box); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if resp, blocked := enforceLimit(c, fh.Handler.DB, tenantID, models.LimitFaxServers, 1); blocked {
		return resp
	}

	if err := fh.Handler.DB.Create(&box).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create fax box: " + err.Error()})
	}

	// Reload fax data in memory

	return c.Status(fiber.StatusCreated).JSON(box)
}

// GetFaxBox returns a specific fax box
func (fh *FaxHandler) GetFaxBox(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	boxID, err := strconv.ParseUint(c.Params("boxId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid box ID"})
	}

	var box models.FaxBox
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", boxID, tenantID).
		Preload("Endpoints").First(&box).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}

	return c.JSON(box)
}

// UpdateFaxBox updates an existing fax box
func (fh *FaxHandler) UpdateFaxBox(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	boxID, err := strconv.ParseUint(c.Params("boxId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid box ID"})
	}

	var existing models.FaxBox
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", boxID, tenantID).First(&existing).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}

	var updates models.FaxBox
	if err := c.BodyParser(&updates); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	updates.ID = existing.ID
	updates.TenantID = tenantID
	updates.UUID = existing.UUID
	check := existing
	if updates.InboundMode != "" {
		check.InboundMode = updates.InboundMode
	}
	if updates.Extension != "" {
		check.Extension = updates.Extension
	}
	if msg := validFaxBoxMode(fh.Handler.DB, tenantID, &check); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	updates.Extension = check.Extension

	if err := fh.Handler.DB.Model(&existing).Updates(updates).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update fax box"})
	}

	return c.JSON(existing)
}

// DeleteFaxBox deletes a fax box
func (fh *FaxHandler) DeleteFaxBox(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	boxID, err := strconv.ParseUint(c.Params("boxId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid box ID"})
	}

	result := fh.Handler.DB.Where("id = ? AND tenant_id = ?", boxID, tenantID).Delete(&models.FaxBox{})
	if result.Error != nil || result.RowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}

	return c.JSON(fiber.Map{"message": "Fax box deleted"})
}

// --- Fax Jobs ---

// faxJobQuery is the fax jobs the request may see: the tenant's, and for a
// plain user only those of fax boxes on their own extension. A plain user
// with no extension sees none.
func (fh *FaxHandler) faxJobQuery(c *fiber.Ctx) *gorm.DB {
	tenantID := middleware.GetTenantID(c)
	q := fh.Handler.DB.Model(&models.FaxJob{}).Where("fax_jobs.tenant_id = ?", tenantID)
	if middleware.GetRole(c) != models.RoleUser {
		return q
	}
	ext := fh.Handler.callerExtension(c, tenantID)
	if ext == "" {
		return q.Where("1 = 0")
	}
	return q.Where("fax_jobs.fax_box_id IN (?)",
		fh.Handler.DB.Model(&models.FaxBox{}).Select("id").Where("tenant_id = ? AND extension = ?", tenantID, ext))
}

// findFaxJob loads one job the request may see.
func (fh *FaxHandler) findFaxJob(c *fiber.Ctx) (*models.FaxJob, error) {
	jobID, err := strconv.ParseUint(c.Params("jobId"), 10, 64)
	if err != nil {
		return nil, err
	}
	var job models.FaxJob
	if err := fh.faxJobQuery(c).Where("fax_jobs.id = ?", jobID).First(&job).Error; err != nil {
		return nil, err
	}
	return &job, nil
}

// ListFaxJobs returns fax jobs, newest first. Filters: direction, status,
// box_id, unread=true (received and not opened), q (a number).
func (fh *FaxHandler) ListFaxJobs(c *fiber.Ctx) error {
	query := fh.faxJobQuery(c).Preload("FaxBox").Order("fax_jobs.created_at DESC")
	if direction := c.Query("direction"); direction != "" {
		query = query.Where("direction = ?", direction)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if boxID := c.Query("box_id"); boxID != "" {
		query = query.Where("fax_box_id = ?", boxID)
	}
	if c.Query("unread") == "true" {
		query = query.Where("direction = ? AND read_at IS NULL", "inbound")
	}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		like := "%" + q + "%"
		query = query.Where("caller_number LIKE ? OR callee_number LIKE ? OR caller_id_name LIKE ?", like, like, like)
	}
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset, _ := strconv.Atoi(c.Query("offset", "0"))
	var jobs []models.FaxJob
	if err := query.Limit(limit).Offset(offset).Find(&jobs).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list fax jobs"})
	}
	return c.JSON(jobs)
}

// GetFaxJob returns a fax job with its legs (calls and deliveries). Opening
// a received fax marks it read.
func (fh *FaxHandler) GetFaxJob(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	fh.Handler.DB.Where("fax_job_id = ?", job.ID).Order("id").Find(&job.Legs)
	if job.FaxBoxID != nil {
		var box models.FaxBox
		if fh.Handler.DB.First(&box, *job.FaxBoxID).Error == nil {
			job.FaxBox = &box
		}
	}
	if job.Direction == "inbound" && job.ReadAt == nil && c.Query("mark_read") != "false" {
		now := time.Now()
		fh.Handler.DB.Model(&models.FaxJob{}).Where("id = ?", job.ID).Update("read_at", now)
		job.ReadAt = &now
	}
	var deliveries []models.FaxDelivery
	fh.Handler.DB.Where("fax_job_id = ?", job.ID).Order("id").Find(&deliveries)
	return c.JSON(fiber.Map{"job": job, "deliveries": deliveries})
}

// MarkFaxRead sets a received fax read or unread: {"read": true|false}.
func (fh *FaxHandler) MarkFaxRead(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	var in struct {
		Read bool `json:"read"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	var at interface{}
	if in.Read {
		at = time.Now()
	}
	fh.Handler.DB.Model(&models.FaxJob{}).Where("id = ?", job.ID).Update("read_at", at)
	return c.JSON(fiber.Map{"message": "Updated", "read": in.Read})
}

// DeleteFaxJob deletes a fax job, its legs and its documents.
func (fh *FaxHandler) DeleteFaxJob(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	if err := fh.Handler.DB.Unscoped().Delete(&models.FaxJob{}, job.ID).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not delete the fax"})
	}
	fh.Handler.DB.Where("fax_job_id = ?", job.ID).Delete(&models.FaxAttempt{})
	fh.Handler.DB.Where("fax_job_id = ?", job.ID).Delete(&models.FaxDelivery{})
	for _, f := range []string{job.FileName, job.PDFFileName} {
		if f != "" && strings.HasPrefix(filepath.Clean(f), esl.FaxRoot+"/") {
			os.Remove(f)
		}
	}
	return c.JSON(fiber.Map{"message": "Fax job deleted"})
}

// DownloadFax returns a fax document: format=pdf (default, falling back to
// the TIFF when there is no PDF) or tiff. inline=true opens it in the
// browser instead of downloading. Opening a received fax marks it read.
func (fh *FaxHandler) DownloadFax(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	filePath, contentType, ext := job.PDFFileName, "application/pdf", "pdf"
	if c.Query("format") == "tiff" || filePath == "" {
		filePath, contentType, ext = job.FileName, "image/tiff", "tif"
	}
	if filePath == "" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "No fax file available"})
	}
	if _, err := os.Stat(filePath); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "The fax document is no longer stored"})
	}
	if job.Direction == "inbound" && job.ReadAt == nil {
		fh.Handler.DB.Model(&models.FaxJob{}).Where("id = ?", job.ID).Update("read_at", time.Now())
	}
	disposition := "attachment"
	if c.Query("inline") == "true" {
		disposition = "inline"
	}
	c.Set("Content-Type", contentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Disposition", fmt.Sprintf("%s; filename=fax-%s.%s", disposition, job.UUID.String()[:8], ext))
	return c.SendFile(filePath)
}

// GetActiveFaxes returns currently active/in-progress fax jobs
func (fh *FaxHandler) GetActiveFaxes(c *fiber.Ctx) error {
	var jobs []models.FaxJob
	fh.faxJobQuery(c).Where("status IN ?",
		[]string{"queued", "routing", "sending", "receiving", "bridging", "waiting"}).
		Order("created_at DESC").Find(&jobs)

	return c.JSON(jobs)
}

// GetFaxStats returns fax statistics for the current tenant
func (fh *FaxHandler) GetFaxStats(c *fiber.Ctx) error {
	var stats models.FaxStats
	q := func() *gorm.DB { return fh.faxJobQuery(c) }

	q().Where("direction = 'inbound'").Count((*int64)(&stats.TotalInbound))
	q().Where("direction = 'outbound'").Count((*int64)(&stats.TotalOutbound))
	q().Where("direction = 'inbound' AND success = true").Count((*int64)(&stats.SuccessfulInbound))
	q().Where("direction = 'outbound' AND success = true").Count((*int64)(&stats.SuccessfulOutbound))
	q().Where("direction = 'inbound' AND status = 'failed'").Count((*int64)(&stats.FailedInbound))
	q().Where("direction = 'outbound' AND status = 'failed'").Count((*int64)(&stats.FailedOutbound))
	q().Where("status IN ?", []string{"queued", "routing", "sending", "receiving"}).Count((*int64)(&stats.PendingJobs))

	return c.JSON(stats)
}

// validFaxBoxMode checks a box's inbound mode: ringing a fax machine
// needs an extension of the tenant. It returns a message, or "".
func validFaxBoxMode(db *gorm.DB, tenantID uint, box *models.FaxBox) string {
	box.Extension = strings.TrimSpace(box.Extension)
	switch box.InboundMode {
	case "", models.FaxInboundReceive:
		return ""
	case models.FaxInboundRingExtension:
		if box.Extension == "" {
			return "Choose the extension the fax machine is on"
		}
		var n int64
		db.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, box.Extension).Count(&n)
		if n == 0 {
			return "Extension " + box.Extension + " doesn't exist"
		}
		return ""
	}
	return "Inbound mode must be receive or ring_extension"
}
