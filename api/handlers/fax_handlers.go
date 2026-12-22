package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/fax"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// FaxHandler handles fax-related API requests
type FaxHandler struct {
	Handler    *Handler
	FaxManager *fax.Manager
}

// NewFaxHandler creates a new FaxHandler
func NewFaxHandler(h *Handler, fm *fax.Manager) *FaxHandler {
	return &FaxHandler{Handler: h, FaxManager: fm}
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
	if resp, blocked := enforceLimit(c, fh.Handler.DB, tenantID, models.LimitFaxServers, 1); blocked {
		return resp
	}

	if err := fh.Handler.DB.Create(&box).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create fax box: " + err.Error()})
	}

	// Reload fax data in memory
	fh.FaxManager.ReloadData()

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

	if err := fh.Handler.DB.Model(&existing).Updates(updates).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update fax box"})
	}

	fh.FaxManager.ReloadData()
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

	fh.FaxManager.ReloadData()
	return c.JSON(fiber.Map{"message": "Fax box deleted"})
}

// --- Fax Endpoint CRUD ---

// scopeFaxEndpoint keeps an endpoint inside the caller's tenant: only a
// system admin may create a global endpoint (one that receives every
// tenant's faxes), and a box endpoint must name one of the tenant's boxes.
func (fh *FaxHandler) scopeFaxEndpoint(c *fiber.Ctx, ep *models.FaxEndpoint, tenantID uint) error {
	switch ep.Type {
	case "global":
		if middleware.GetRole(c) != models.RoleSystemAdmin {
			return fmt.Errorf("only a system admin can create a global fax endpoint")
		}
	case "box":
		if ep.FaxBoxID == nil {
			return fmt.Errorf("fax_box_id is required for a box endpoint")
		}
		var n int64
		fh.Handler.DB.Model(&models.FaxBox{}).Where("id = ? AND tenant_id = ?", *ep.FaxBoxID, tenantID).Count(&n)
		if n == 0 {
			return fmt.Errorf("fax box not found")
		}
		ep.TypeID = *ep.FaxBoxID
	default:
		ep.Type = "tenant"
		ep.TypeID = tenantID
	}
	return nil
}

// ListFaxEndpoints returns fax endpoints for the current tenant
func (fh *FaxHandler) ListFaxEndpoints(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var endpoints []models.FaxEndpoint
	if err := fh.Handler.DB.Where("tenant_id = ? OR type = 'global'", tenantID).Find(&endpoints).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list fax endpoints"})
	}
	return c.JSON(endpoints)
}

// CreateFaxEndpoint creates a new fax endpoint
func (fh *FaxHandler) CreateFaxEndpoint(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var ep models.FaxEndpoint
	if err := c.BodyParser(&ep); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	ep.ID = 0
	ep.TenantID = &tenantID
	if err := fh.scopeFaxEndpoint(c, &ep, tenantID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := fh.Handler.DB.Create(&ep).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create endpoint: " + err.Error()})
	}

	fh.FaxManager.ReloadData()
	return c.Status(fiber.StatusCreated).JSON(ep)
}

// UpdateFaxEndpoint updates an existing fax endpoint
func (fh *FaxHandler) UpdateFaxEndpoint(c *fiber.Ctx) error {
	epID, err := strconv.ParseUint(c.Params("epId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid endpoint ID"})
	}

	tenantID := middleware.GetTenantID(c)
	var existing models.FaxEndpoint
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", epID, tenantID).First(&existing).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Endpoint not found"})
	}

	var updates models.FaxEndpoint
	if err := c.BodyParser(&updates); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	updates.ID = 0
	updates.TenantID = nil
	if updates.Type == "" {
		updates.Type = existing.Type
	}
	if updates.FaxBoxID == nil {
		updates.FaxBoxID = existing.FaxBoxID
	}
	if err := fh.scopeFaxEndpoint(c, &updates, tenantID); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := fh.Handler.DB.Model(&existing).Updates(updates).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update endpoint"})
	}

	fh.FaxManager.ReloadData()
	return c.JSON(existing)
}

// DeleteFaxEndpoint deletes a fax endpoint
func (fh *FaxHandler) DeleteFaxEndpoint(c *fiber.Ctx) error {
	epID, err := strconv.ParseUint(c.Params("epId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid endpoint ID"})
	}

	result := fh.Handler.DB.Where("id = ? AND tenant_id = ?", epID, middleware.GetTenantID(c)).Delete(&models.FaxEndpoint{})
	if result.Error != nil || result.RowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Endpoint not found"})
	}

	fh.FaxManager.ReloadData()
	return c.JSON(fiber.Map{"message": "Endpoint deleted"})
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
	return c.JSON(fiber.Map{"job": job})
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

// SendFax creates a new outbound fax job and enqueues it
func (fh *FaxHandler) SendFax(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		FaxBoxID     uint   `json:"fax_box_id"`
		Destination  string `json:"destination"`
		CallerIDName string `json:"caller_id_name,omitempty"`
		// File will be uploaded as multipart form
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// Validate fax box belongs to tenant
	var box models.FaxBox
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", req.FaxBoxID, tenantID).First(&box).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}

	// Create fax job in DB
	now := time.Now()
	job := models.FaxJob{
		UUID:         uuid.New(),
		TenantID:     tenantID,
		FaxBoxID:     &box.ID,
		Direction:    "outbound",
		CallerNumber: box.DID,
		CalleeNumber: req.Destination,
		CallerIDName: req.CallerIDName,
		Header:       box.Header,
		Status:       "queued",
		MaxRetries:   3,
		StartedAt:    &now,
		SourceType:   "api",
	}
	if job.CallerIDName == "" {
		job.CallerIDName = box.CallerIDName
	}

	if err := fh.Handler.DB.Create(&job).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create fax job"})
	}

	// Enqueue for routing/sending
	internalJob := &fax.FaxJobInternal{
		UUID:           job.UUID,
		CallerIdNumber: job.CallerNumber,
		CalleeNumber:   job.CalleeNumber,
		CallerIdName:   job.CallerIDName,
		Header:         job.Header,
		Status:         "queued",
		SourceType:     "api",
		DBJobID:        job.ID,
	}
	go func() {
		fh.FaxManager.JobRouting <- internalJob
	}()

	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"message": "Fax queued for sending",
		"job_id":  job.ID,
		"uuid":    job.UUID.String(),
	})
}

// RetryFax requeues a failed fax job
func (fh *FaxHandler) RetryFax(c *fiber.Ctx) error {
	jobID, err := strconv.ParseUint(c.Params("jobId"), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid job ID"})
	}

	var job models.FaxJob
	if err := fh.faxJobQuery(c).Where("fax_jobs.id = ? AND status = ? AND direction = ?", jobID, "failed", "outbound").First(&job).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Failed fax job not found"})
	}

	// Reset status
	job.Status = "queued"
	job.Attempts = 0
	job.LastError = ""
	fh.Handler.DB.Save(&job)

	// Re-enqueue
	internalJob := &fax.FaxJobInternal{
		UUID:           job.UUID,
		CallerIdNumber: job.CallerNumber,
		CalleeNumber:   job.CalleeNumber,
		CallerIdName:   job.CallerIDName,
		Header:         job.Header,
		Status:         "queued",
		SourceType:     job.SourceType,
		DBJobID:        job.ID,
	}
	go func() {
		fh.FaxManager.JobRouting <- internalJob
	}()

	return c.JSON(fiber.Map{"message": "Fax requeued", "job_id": job.ID})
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
