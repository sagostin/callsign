package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/backup"

	"github.com/gofiber/fiber/v2"
)

// backupNow is the clock download links are checked against (tests).
var backupNow = time.Now

// ListBackups: GET /api/system/backups — the backups, newest first, with
// the schedule, the folder and the space left there.
func (h *Handler) ListBackups(c *fiber.Ctx) error {
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Backups aren't available"})
	}
	var rows []models.Backup
	h.DB.Order("created_at DESC, id DESC").Limit(200).Find(&rows)
	// A finished backup whose archive isn't here (deleted by hand, or
	// listed in a restored copy of another server's database) says so.
	type listed struct {
		models.Backup
		Missing bool `json:"missing,omitempty"`
	}
	list := make([]listed, len(rows))
	for i, b := range rows {
		list[i].Backup = b
		if b.Status == models.BackupDone && (b.Server == models.ThisServer() || models.ThisServer() == "") {
			p := h.Backups.Path(&b)
			_, err := os.Stat(p)
			list[i].Missing = p == "" || err != nil
		}
	}
	free := backup.FreeBytes(h.Backups.Dir)
	if _, err := os.Stat(h.Backups.Dir); err != nil {
		free = backup.FreeBytes(filepath.Dir(h.Backups.Dir))
	}
	zone, _ := backupNow().Zone() // the schedule's hour is server time
	set := backup.Settings(h.DB)
	return c.JSON(fiber.Map{"data": list, "settings": set, "s3_secret_set": set.S3SecretKey != "", "running": h.Backups.Running(),
		"folder": h.Backups.Dir, "free_bytes": free, "server_time_zone": zone})
}

// backupSettingsRequest is the schedule as sent: the secret key only
// when it changes (it's never sent back).
type backupSettingsRequest struct {
	models.BackupSettings
	S3SecretKey *string `json:"s3_secret_key"`
}

// backupSettingsFrom reads the request onto the stored settings: an empty
// or absent secret key keeps the stored one.
func (h *Handler) backupSettingsFrom(c *fiber.Ctx) (models.BackupSettings, error) {
	var req backupSettingsRequest
	if err := c.BodyParser(&req); err != nil {
		return models.BackupSettings{}, err
	}
	set := req.BackupSettings
	set.ID = 1
	set.S3Endpoint, set.S3Bucket = strings.TrimSpace(set.S3Endpoint), strings.TrimSpace(set.S3Bucket)
	set.S3AccessKey, set.S3Region = strings.TrimSpace(set.S3AccessKey), strings.TrimSpace(set.S3Region)
	set.S3SecretKey = backup.Settings(h.DB).S3SecretKey
	if req.S3SecretKey != nil && strings.TrimSpace(*req.S3SecretKey) != "" {
		set.S3SecretKey = models.SealSecret(strings.TrimSpace(*req.S3SecretKey))
	}
	return set, nil
}

// UpdateBackupSettings: PUT /api/system/backups/settings
func (h *Handler) UpdateBackupSettings(c *fiber.Ctx) error {
	req, err := h.backupSettingsFrom(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if req.OffsiteKeep == 0 {
		req.OffsiteKeep = models.DefaultBackupSettings().OffsiteKeep
	}
	if req.OffsiteEnabled {
		if err := backup.CheckOffsite(req); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	} else if _, err := backup.Recipients(req.AgeRecipient); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	switch {
	case req.OffsiteKeep < 1 || req.OffsiteKeep > 3650:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Keep between 1 and 3650 off-site copies"})
	case req.Hour < 0 || req.Hour > 23:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The hour must be 0 to 23"})
	case req.Keep < 1 || req.Keep > 365:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Keep between 1 and 365 backups"})
	}
	req.ID = 1
	if err := h.DB.Save(&req).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the schedule"})
	}
	if h.Backups != nil {
		go h.Backups.Prune() // a lower Keep applies now
	}
	set := backup.Settings(h.DB)
	return c.JSON(fiber.Map{"data": set, "s3_secret_set": set.S3SecretKey != ""})
}

// TestBackupOffsite: POST /api/system/backups/offsite/test — writes and
// removes a small file with the settings sent (the stored secret key
// when none is sent), without saving them.
func (h *Handler) TestBackupOffsite(c *fiber.Ctx) error {
	set, err := h.backupSettingsFrom(c)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
	defer cancel()
	if err := backup.TestOffsite(ctx, set); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"ok": true})
}

// UploadBackup: POST /api/system/backups/:id/upload — sends a finished
// backup's off-site copy (again).
func (h *Handler) UploadBackup(c *fiber.Ctx) error {
	b, _, ok := h.finishedBackup(c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Backup not found"})
	}
	if !backup.Settings(h.DB).OffsiteEnabled {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Off-site copies aren't switched on"})
	}
	if err := h.Backups.Reupload(b); errors.Is(err, backup.ErrBusy) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A backup or upload is already running", "code": "backup_running"})
	} else if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't start the upload"})
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"data": b})
}

// RunBackup: POST /api/system/backups — starts one now; 202 with its row.
func (h *Handler) RunBackup(c *fiber.Ctx) error {
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Backups aren't available"})
	}
	b, err := h.Backups.Start("manual")
	if errors.Is(err, backup.ErrBusy) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "A backup is already running", "code": "backup_running"})
	}
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't start the backup"})
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"data": b})
}

// finishedBackup is the backup with that id, if its archive is there.
func (h *Handler) finishedBackup(id interface{}) (*models.Backup, string, bool) {
	var b models.Backup
	if h.Backups == nil || h.DB.First(&b, id).Error != nil || b.Status != models.BackupDone {
		return nil, "", false
	}
	p := h.Backups.Path(&b)
	if p == "" {
		return nil, "", false
	}
	if _, err := os.Stat(p); err != nil {
		return nil, "", false
	}
	return &b, p, true
}

// BackupDownloadLink: POST /api/system/backups/:id/link — a link that
// downloads the archive for a few minutes, so the browser streams it
// rather than holding it in memory.
func (h *Handler) BackupDownloadLink(c *fiber.Ctx) error {
	b, _, ok := h.finishedBackup(c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Backup not found"})
	}
	if h.Config == nil || h.Config.JWTSecret == "" {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "No signing secret is set"})
	}
	exp := backupNow().Add(backup.LinkTTL)
	return c.JSON(fiber.Map{"url": "/api/backups/download/" + backup.Token(h.Config.JWTSecret, b.ID, exp), "expires_at": exp})
}

// DownloadBackup: GET /api/backups/download/:token — the archive, by a
// signed link from BackupDownloadLink (no sign-in).
func (h *Handler) DownloadBackup(c *fiber.Ctx) error {
	secret := ""
	if h.Config != nil {
		secret = h.Config.JWTSecret
	}
	id, ok := backup.ParseToken(secret, c.Params("token"), backupNow())
	if !ok {
		return c.SendStatus(http.StatusNotFound)
	}
	if sent, err := h.Pass.Row(c, &models.Backup{}, id); sent {
		return err
	}
	b, p, ok := h.finishedBackup(id)
	if !ok {
		return c.SendStatus(http.StatusNotFound)
	}
	c.Set("Cache-Control", "no-store")
	c.Set("Content-Type", "application/zstd")
	return c.Download(p, b.FileName)
}

// DeleteBackup: DELETE /api/system/backups/:id
func (h *Handler) DeleteBackup(c *fiber.Ctx) error {
	var b models.Backup
	if h.Backups == nil || h.DB.First(&b, c.Params("id")).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Backup not found"})
	}
	if b.Status == models.BackupRunning {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "That backup is still running"})
	}
	if err := h.Backups.Delete(&b); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the backup"})
	}
	return c.SendStatus(http.StatusNoContent)
}

// ListTenantExports: GET /api/system/tenants/:id/exports — the tenant's
// exports (kept a few days).
func (h *Handler) ListTenantExports(c *fiber.Ctx) error {
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Exports aren't available"})
	}
	var list []models.TenantExport
	h.DB.Where("tenant_id = ?", c.Params("id")).Order("created_at DESC, id DESC").Find(&list)
	return c.JSON(fiber.Map{"data": list, "running": h.Backups.Exporting(),
		"keep_hours": int(backup.ExportTTL.Hours()), "min_passphrase": backup.MinPassphrase})
}

// ExportTenant: POST /api/system/tenants/:id/exports — starts an export;
// 202 with its row. The passphrase encrypts the archive and isn't kept.
func (h *Handler) ExportTenant(c *fiber.Ctx) error {
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Exports aren't available"})
	}
	var req struct {
		History    bool   `json:"history"`
		Recordings bool   `json:"recordings"`
		Passphrase string `json:"passphrase"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	e, err := h.Backups.StartExport(uint(id), middleware.GetUserID(c), req.History, req.Recordings, req.Passphrase)
	switch {
	case errors.Is(err, backup.ErrExportBusy):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "An export is already running", "code": "export_running"})
	case errors.Is(err, backup.ErrNoTenant):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	case err != nil:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"data": e})
}

// finishedExport is the export with that id, if its archive is there.
func (h *Handler) finishedExport(id interface{}) (*models.TenantExport, string, bool) {
	var e models.TenantExport
	if h.Backups == nil || h.DB.First(&e, id).Error != nil || e.Status != models.BackupDone {
		return nil, "", false
	}
	p := h.Backups.ExportPath(&e)
	if p == "" {
		return nil, "", false
	}
	if _, err := os.Stat(p); err != nil {
		return nil, "", false
	}
	return &e, p, true
}

// TenantExportLink: POST /api/system/tenant-exports/:id/link
func (h *Handler) TenantExportLink(c *fiber.Ctx) error {
	e, _, ok := h.finishedExport(c.Params("id"))
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Export not found"})
	}
	if h.Config == nil || h.Config.JWTSecret == "" {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "No signing secret is set"})
	}
	exp := backupNow().Add(backup.LinkTTL)
	return c.JSON(fiber.Map{"url": "/api/tenant-exports/download/" + backup.ExportToken(h.Config.JWTSecret, e.ID, exp), "expires_at": exp})
}

// DownloadTenantExport: GET /api/tenant-exports/download/:token
func (h *Handler) DownloadTenantExport(c *fiber.Ctx) error {
	secret := ""
	if h.Config != nil {
		secret = h.Config.JWTSecret
	}
	id, ok := backup.ParseExportToken(secret, c.Params("token"), backupNow())
	if !ok {
		return c.SendStatus(http.StatusNotFound)
	}
	if sent, err := h.Pass.Row(c, &models.TenantExport{}, id); sent {
		return err
	}
	e, p, ok := h.finishedExport(id)
	if !ok {
		return c.SendStatus(http.StatusNotFound)
	}
	c.Set("Cache-Control", "no-store")
	c.Set("Content-Type", "application/octet-stream")
	return c.Download(p, e.FileName)
}

// DeleteTenantExport: DELETE /api/system/tenant-exports/:id
func (h *Handler) DeleteTenantExport(c *fiber.Ctx) error {
	var e models.TenantExport
	if h.Backups == nil || h.DB.First(&e, c.Params("id")).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Export not found"})
	}
	if e.Status == models.BackupRunning {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "That export is still running"})
	}
	if err := h.Backups.DeleteExport(&e); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the export"})
	}
	return c.SendStatus(http.StatusNoContent)
}

// importJSON is an import with its last preview.
func importJSON(imp *models.TenantImport) fiber.Map {
	m := fiber.Map{"data": imp}
	if imp.Preview != "" {
		m["preview"] = json.RawMessage(imp.Preview)
	}
	return m
}

func (h *Handler) tenantImport(c *fiber.Ctx) (*models.TenantImport, bool) {
	var imp models.TenantImport
	if h.Backups == nil || h.DB.First(&imp, c.Params("id")).Error != nil {
		c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Import not found"})
		return nil, false
	}
	return &imp, true
}

// NewTenantImport: POST /api/system/tenant-imports {size} — starts an
// upload; the file then comes in pieces.
func (h *Handler) NewTenantImport(c *fiber.Ctx) error {
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Imports aren't available"})
	}
	var req struct {
		Size int64 `json:"size"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	imp, err := h.Backups.NewImport(middleware.GetUserID(c), req.Size)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusCreated).JSON(importJSON(imp))
}

// UploadTenantImport: PUT /api/system/tenant-imports/:id/upload?offset=n
// — one piece of the file, as the request body.
func (h *Handler) UploadTenantImport(c *fiber.Ctx) error {
	imp, ok := h.tenantImport(c)
	if !ok {
		return nil
	}
	offset, err := strconv.ParseInt(c.Query("offset"), 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "offset is required"})
	}
	if err := h.Backups.AppendImport(imp, offset, bytes.NewReader(c.Body())); err != nil {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error(), "received": imp.Received})
	}
	return c.JSON(importJSON(imp))
}

// PreviewTenantImport: POST /api/system/tenant-imports/:id/preview
// {passphrase} — what the import would create, or why it can't.
func (h *Handler) PreviewTenantImport(c *fiber.Ctx) error {
	imp, ok := h.tenantImport(c)
	if !ok {
		return nil
	}
	var req struct {
		Passphrase string `json:"passphrase"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	if _, err := h.Backups.PreviewImport(imp, req.Passphrase); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, backup.ErrImportState) {
			code = http.StatusConflict
		}
		return c.Status(code).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(importJSON(imp))
}

// RunTenantImport: POST /api/system/tenant-imports/:id/import
// {passphrase} — imports a previewed file in the background; 202.
func (h *Handler) RunTenantImport(c *fiber.Ctx) error {
	imp, ok := h.tenantImport(c)
	if !ok {
		return nil
	}
	var req struct {
		Passphrase string `json:"passphrase"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	switch err := h.Backups.StartImport(imp, req.Passphrase); {
	case errors.Is(err, backup.ErrBusy):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Another import is running"})
	case errors.Is(err, backup.ErrImportState):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Preview the import first; it can only run when nothing blocks it"})
	case err != nil:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusAccepted).JSON(importJSON(imp))
}

// GetTenantImport: GET /api/system/tenant-imports/:id
func (h *Handler) GetTenantImport(c *fiber.Ctx) error {
	imp, ok := h.tenantImport(c)
	if !ok {
		return nil
	}
	return c.JSON(importJSON(imp))
}

// DeleteTenantImport: DELETE /api/system/tenant-imports/:id — drops the
// upload (never the tenant it created).
func (h *Handler) DeleteTenantImport(c *fiber.Ctx) error {
	imp, ok := h.tenantImport(c)
	if !ok {
		return nil
	}
	if imp.Status == "running" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "That import is running"})
	}
	if err := h.Backups.DeleteImport(imp); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't remove the upload"})
	}
	return c.SendStatus(http.StatusNoContent)
}
