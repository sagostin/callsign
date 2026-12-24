package handlers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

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
		if b.Status == models.BackupDone {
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
	return c.JSON(fiber.Map{"data": list, "settings": backup.Settings(h.DB), "running": h.Backups.Running(),
		"folder": h.Backups.Dir, "free_bytes": free, "server_time_zone": zone})
}

// UpdateBackupSettings: PUT /api/system/backups/settings
func (h *Handler) UpdateBackupSettings(c *fiber.Ctx) error {
	var req models.BackupSettings
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	switch {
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
	return c.JSON(fiber.Map{"data": backup.Settings(h.DB)})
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
