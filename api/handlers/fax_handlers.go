package handlers

import (
	"callsign/middleware"
	"callsign/models"
	faxmodule "callsign/services/esl/modules/fax"
	"callsign/services/fax/render"
	"callsign/services/fax/retention"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
		query = query.Where("name ILIKE ? OR d_id ILIKE ?", "%"+search+"%", "%"+search+"%")
	}

	if err := query.Find(&boxes).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list fax boxes"})
	}

	return c.JSON(boxes)
}

// faxBoxColumns are the box's columns the request body names. What a box
// does with its faxes afterwards has its own endpoints.
func faxBoxColumns(body []byte, in models.FaxBox) map[string]interface{} {
	cols := onlyNamed(body, map[string]interface{}{
		"name":             strings.TrimSpace(in.Name),
		"did":              strings.TrimSpace(in.DID),
		"extension":        strings.TrimSpace(in.Extension),
		"inbound_mode":     firstNonEmptyStr(in.InboundMode, models.FaxInboundReceive),
		"caller_id_name":   in.CallerIDName,
		"header":           in.Header,
		"notify_emails":    in.NotifyEmails,
		"notify_webhook":   in.NotifyWebhook,
		"email_on_receive": in.EmailOnReceive,
		"enabled":          in.Enabled,
	})
	if v, ok := cols["did"]; ok { // by field: gorm names the column d_id
		delete(cols, "did")
		cols["DID"] = v
	}
	return cols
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

	box.ID = 0
	box.TenantID = tenantID
	box.UUID = uuid.New()
	box.Endpoints, box.Jobs = nil, nil // rows of their own, maybe another tenant's
	if strings.TrimSpace(box.Name) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Give the fax box a name"})
	}
	if _, err := fh.Handler.extensionSettingsFromBody(c, tenantID, faxBoxSettingFields); err != nil {
		return settingError(c, err)
	}
	if msg := validFaxBoxMode(fh.Handler.DB, tenantID, &box); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if resp, blocked := enforceLimit(c, fh.Handler.DB, tenantID, models.LimitFaxServers, 1); blocked {
		return resp
	}

	cols := faxBoxColumns(c.Body(), box)
	err := fh.Handler.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(&box).Error; err != nil {
			return err
		}
		// Create writes the column default for anything turned off.
		return tx.Model(&box).Updates(cols).Error
	})
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create fax box: " + err.Error()})
	}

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

	cols := faxBoxColumns(c.Body(), updates)
	if _, named := cols["name"]; named && strings.TrimSpace(updates.Name) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Give the fax box a name"})
	}
	check := existing
	if _, named := cols["inbound_mode"]; named {
		check.InboundMode = updates.InboundMode
	}
	if _, named := cols["extension"]; named {
		check.Extension = updates.Extension
	}
	if msg := validFaxBoxMode(fh.Handler.DB, tenantID, &check); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	// Set on its own: 0 days (keep for good) and null (the tenant's) are
	// real choices, which Updates would skip.
	own, err := fh.Handler.extensionSettingsFromBody(c, tenantID, faxBoxSettingFields)
	if err != nil {
		return settingError(c, err)
	}

	err = fh.Handler.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&existing).Updates(cols).Error; err != nil {
			return err
		}
		if v, ok := own["retention_days"]; ok {
			existing.RetentionDays = intOrNil(v)
			return tx.Model(&existing).Select("retention_days").Updates(&existing).Error
		}
		return nil
	})
	if err != nil {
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
	// Its email-to-fax mailbox (and the login it holds) goes with it.
	fh.Handler.DB.Unscoped().Where("fax_box_id = ? AND tenant_id = ?", boxID, tenantID).Delete(&models.FaxMailbox{})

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
	if err := retention.DeleteJob(fh.Handler.DB, job); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not delete the fax"})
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

// liveStatuses are the statuses of faxes in progress.
var liveStatuses = []string{models.FaxStatusQueued, models.FaxStatusSending, models.FaxStatusRetry, "receiving", "bridging"}

// liveFax is one fax in progress, with its box and current call leg.
type liveFax struct {
	ID           uint       `json:"id"`
	Direction    string     `json:"direction"`
	Status       string     `json:"status"`
	Phase        string     `json:"phase"`
	BoxID        *uint      `json:"fax_box_id,omitempty"`
	BoxName      string     `json:"box_name,omitempty"`
	CallerNumber string     `json:"caller_number"`
	CallerIDName string     `json:"caller_id_name,omitempty"`
	CalleeNumber string     `json:"callee_number"`
	SourceType   string     `json:"source_type,omitempty"`
	Attempts     int        `json:"attempts"`
	MaxRetries   int        `json:"max_retries"`
	Pages        int        `json:"pages"`
	LastError    string     `json:"last_error,omitempty"`
	NextRetryAt  *time.Time `json:"next_retry_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`

	Leg *models.FaxAttempt `json:"leg,omitempty"` // the latest call (reception, transmission or bridge)
}

// GetActiveFaxes lists the faxes in progress: queued, sending, waiting to
// retry, being received or passed through. draining is set while the fax
// server waits for them before a restart.
func (fh *FaxHandler) GetActiveFaxes(c *fiber.Ctx) error {
	var jobs []models.FaxJob
	fh.faxJobQuery(c).Preload("FaxBox").Where("status IN ?", liveStatuses).
		Order("created_at DESC").Limit(500).Find(&jobs)

	out := make([]liveFax, 0, len(jobs))
	ids := make([]uint, 0, len(jobs))
	for _, j := range jobs {
		ids = append(ids, j.ID)
	}
	legs := map[uint]*models.FaxAttempt{}
	if len(ids) > 0 {
		var all []models.FaxAttempt
		fh.Handler.DB.Where("fax_job_id IN ? AND kind IN ?", ids,
			[]string{models.FaxLegReception, models.FaxLegTransmission, models.FaxLegBridge}).
			Order("id").Find(&all)
		for i := range all {
			legs[all[i].FaxJobID] = &all[i] // the last one wins
		}
	}
	for _, j := range jobs {
		f := liveFax{ID: j.ID, Direction: j.Direction, Status: j.Status, Phase: j.Phase, BoxID: j.FaxBoxID,
			CallerNumber: j.CallerNumber, CallerIDName: j.CallerIDName, CalleeNumber: j.CalleeNumber,
			SourceType: j.SourceType, Attempts: j.Attempts, MaxRetries: j.MaxRetries, Pages: j.Pages,
			LastError: j.LastError, NextRetryAt: j.NextRetryAt, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt,
			Leg: legs[j.ID]}
		if j.FaxBox != nil {
			f.BoxName = j.FaxBox.Name
		}
		out = append(out, f)
	}
	return c.JSON(fiber.Map{"draining": faxmodule.Draining(), "faxes": out})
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
