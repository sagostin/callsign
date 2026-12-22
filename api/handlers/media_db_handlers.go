package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// =====================
// DB-Backed Media Handlers (Audio Library)
// =====================

// ListMediaFiles returns a list of media files for the tenant
func (h *Handler) ListMediaFiles(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA_DB", "ListMediaFiles: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	var files []models.MediaFile
	query := h.DB.Where("tenant_id = ?", tenantID)

	// Filters
	if mediaType := c.Query("type"); mediaType != "" {
		query = query.Where("type = ?", mediaType)
	}
	if category := c.Query("category"); category != "" {
		query = query.Where("category = ?", category)
	}
	if search := c.Query("search"); search != "" {
		search = "%" + search + "%"
		query = query.Where("name ILIKE ? OR description ILIKE ?", search, search)
	}

	if err := query.Find(&files).Error; err != nil {
		h.logError("MEDIA_DB", "ListMediaFiles: Failed to fetch files", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch files"})
	}

	// Auto-Sync: If no files found in DB, check disk for existing files
	// This helps with migration or manual file placement
	if len(files) == 0 && c.Query("search") == "" && c.Query("type") == "" {
		synced, err := h.syncTenantMediaFiles(tenantID)
		if err == nil && len(synced) > 0 {
			files = synced
		}
	}

	return c.JSON(fiber.Map{"data": files})
}

// syncTenantMediaFiles scans the tenant's media directory and adds missing files to DB
func (h *Handler) syncTenantMediaFiles(tenantID uint) ([]models.MediaFile, error) {
	var synced []models.MediaFile
	storageRoot := mediaStorageRoot

	// Define paths to scan based on our convention
	// We scan both the new convention 'tenants/{id}/media/{type}'
	// and potentially the root 'tenants/{id}' for legacy/flat files if needed.
	// For now, let's stick to the structured folders we expect: greeting, recording, music, custom

	dirs := []string{"greeting", "recording", "music", "custom", "queue"}

	for _, typeDir := range dirs {
		mediaType := models.MediaType(typeDir)
		if typeDir == "music" {
			mediaType = models.MediaTypeMusic
		}

		relDir := fmt.Sprintf("tenants/%d/media/%s", tenantID, typeDir)
		fullDir := filepath.Join(storageRoot, relDir)

		entries, err := os.ReadDir(fullDir)
		if err != nil {
			continue // Directory might not exist, skip
		}

		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}

			// Check extension
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if ext != ".wav" && ext != ".mp3" && ext != ".ogg" {
				continue
			}

			// Check if exists in DB
			var count int64
			filename := entry.Name()
			h.DB.Model(&models.MediaFile{}).Where("tenant_id = ? AND filename = ? AND start_path = ?", tenantID, filename, relDir).Count(&count)
			// Actually just checking filename and tenant might be enough if we enforce unique filenames,
			// but let's check path too to be safe or just filename if we want to be loose.
			// Let's check filename for now to avoid duplicates if path varies slightly.
			h.DB.Model(&models.MediaFile{}).Where("tenant_id = ? AND filename = ?", tenantID, filename).Count(&count)

			if count == 0 {
				// Insert
				info, _ := entry.Info()
				newFile := models.MediaFile{
					TenantID:    tenantID,
					Name:        strings.TrimSuffix(filename, ext), // Use filename as name
					Description: "Auto-synced file",
					Type:        mediaType,
					Category:    "Imported",
					Filename:    filename,
					Path:        filepath.Join(relDir, filename),
					MimeType:    audioContentType(filename),
					Size:        info.Size(),
				}

				if err := h.DB.Create(&newFile).Error; err == nil {
					synced = append(synced, newFile)
				}
			}
		}
	}

	return synced, nil
}

// UploadMediaFile handles uploading a new media file
func (h *Handler) UploadMediaFile(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA_DB", "UploadMediaFile: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	// Form fields
	name := c.FormValue("name")
	description := c.FormValue("description")
	mediaType := c.FormValue("type")
	category := c.FormValue("category")

	if name == "" {
		h.logWarn("MEDIA_DB", "UploadMediaFile: Name is required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Name is required"})
	}

	// File upload
	header, err := c.FormFile("file")
	if err != nil {
		h.logWarn("MEDIA_DB", "UploadMediaFile: Failed to read file", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Failed to read file"})
	}
	file, err := header.Open()
	if err != nil {
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to open file", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to open file"})
	}
	defer file.Close()

	// Validate extension
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if ext != ".wav" && ext != ".mp3" && ext != ".ogg" {
		h.logWarn("MEDIA_DB", "UploadMediaFile: Invalid file type. Only .wav, .mp3, .ogg allowed", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid file type. Only .wav, .mp3, .ogg allowed"})
	}

	// Storage path: tenants/{id}/media/{type}/. The type is a folder name,
	// so only the known types are accepted.
	if mediaType == "" {
		mediaType = string(models.MediaTypeCustom)
	}
	if !validMediaType(mediaType) {
		h.logWarn("MEDIA_DB", "UploadMediaFile: Invalid type", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid type"})
	}

	relPath := fmt.Sprintf("tenants/%d/media/%s", tenantID, mediaType)
	fullDir := filepath.Join(mediaStorageRoot, relPath)

	if err := os.MkdirAll(fullDir, 0755); err != nil {
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to create directory", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create directory"})
	}

	// FreeSWITCH takes the path as an application argument, so the name is
	// kept to safe characters (no spaces), and never overwrites another
	// file: two rows sharing a file would delete it from under each other.
	safeFilename := safeFileName(header.Filename)
	if safeFilename == "" || strings.TrimSuffix(safeFilename, ext) == "" {
		safeFilename = "audio" + ext
	}
	safeFilename = generateUniqueFilename(fullDir, safeFilename)
	dstPath := filepath.Join(fullDir, safeFilename)

	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to create destination file", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create destination file"})
	}
	written, err := io.Copy(out, file)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dstPath)
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to save file", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save file"})
	}

	// Create DB record
	mediaFile := models.MediaFile{
		TenantID:    tenantID,
		Name:        name,
		Description: description,
		Type:        models.MediaType(mediaType),
		Category:    category,
		Filename:    safeFilename,
		Path:        filepath.Join(relPath, safeFilename),
		MimeType:    audioContentType(safeFilename),
		Size:        written,
	}

	if err := h.DB.Create(&mediaFile).Error; err != nil {
		os.Remove(dstPath)
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to create database record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create database record"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "File uploaded successfully", "data": mediaFile})
}

// UpdateMediaFile updates metadata for a media file
func (h *Handler) UpdateMediaFile(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA_DB", "UpdateMediaFile: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var mediaFile models.MediaFile

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&mediaFile).Error; err != nil {
		h.logWarn("MEDIA_DB", "UpdateMediaFile: File not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found"})
	}

	// Update fields
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Category    string `json:"category"`
		Type        string `json:"type"`
	}

	if err := c.BodyParser(&input); err != nil {
		h.logWarn("MEDIA_DB", "UpdateMediaFile: Invalid input", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	mediaFile.Name = input.Name
	mediaFile.Description = input.Description
	mediaFile.Category = input.Category
	if input.Name == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Name is required"})
	}
	// The type only labels the file; it stays in the folder it was uploaded to.
	if input.Type != "" {
		if !validMediaType(input.Type) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid type"})
		}
		mediaFile.Type = models.MediaType(input.Type)
	}

	if err := h.DB.Save(&mediaFile).Error; err != nil {
		h.logError("MEDIA_DB", "UpdateMediaFile: Failed to update record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update record"})
	}

	return c.JSON(fiber.Map{"message": "Updated successfully", "data": mediaFile})
}

// DeleteMediaFile removes a media file
func (h *Handler) DeleteMediaFile(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA_DB", "DeleteMediaFile: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var mediaFile models.MediaFile

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&mediaFile).Error; err != nil {
		h.logWarn("MEDIA_DB", "DeleteMediaFile: File not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found"})
	}

	if err := h.DB.Delete(&mediaFile).Error; err != nil {
		h.logError("MEDIA_DB", "DeleteMediaFile: Failed to delete database record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete database record"})
	}

	// Remove the file unless another row still uses it (older uploads could
	// share a name). A file already gone is fine.
	var others int64
	h.DB.Model(&models.MediaFile{}).Where("tenant_id = ? AND path = ?", tenantID, mediaFile.Path).Count(&others)
	if fullPath, ok := tenantMediaPath(tenantID, mediaFile.Path); ok && others == 0 {
		if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
			h.logWarn("MEDIA_DB", "DeleteMediaFile: Failed to delete file", h.reqFields(c, map[string]interface{}{"path": fullPath, "error": err.Error()}))
		}
	}

	return c.JSON(fiber.Map{"message": "File deleted successfully"})
}

// StreamMediaFile serves an audio file for playback
func (h *Handler) StreamMediaFile(c *fiber.Ctx) error {
	// Try scoped tenant ID first (set by RequireTenant middleware)
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		// Fallback to direct tenant ID from JWT claims
		tenantID = middleware.GetTenantID(c)
	}
	if tenantID == 0 {
		h.logWarn("MEDIA_DB", "StreamMediaFile: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var mediaFile models.MediaFile

	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&mediaFile).Error; err != nil {
		h.logWarn("MEDIA_DB", "StreamMediaFile: File not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found"})
	}

	fullPath, ok := tenantMediaPath(tenantID, mediaFile.Path)
	if !ok {
		h.logWarn("MEDIA_DB", "StreamMediaFile: Path outside tenant media", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found on disk"})
	}
	if st, err := os.Stat(fullPath); err != nil || st.IsDir() {
		h.logWarn("MEDIA_DB", "StreamMediaFile: File not found on disk", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found on disk"})
	}

	disposition := "inline"
	if c.QueryBool("download") {
		disposition = "attachment"
	}
	c.Set(fiber.HeaderContentDisposition, contentDisposition(disposition, mediaFile.Filename))
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	if err := c.SendFile(fullPath); err != nil {
		return err
	}
	// The browser decides from this whether it can play the file, so it
	// comes from the extension, not from what the uploader's browser sent.
	c.Set(fiber.HeaderContentType, audioContentType(fullPath))
	return nil
}

// mediaStorageRoot is FreeSWITCH's sounds directory; library files live
// under tenants/<id>/media/<type>/ inside it, so FreeSWITCH can play them.
const mediaStorageRoot = models.MediaStorageRoot

// validMediaType reports whether t is one of the library types, which are
// also the folder names files are stored under.
func validMediaType(t string) bool {
	switch models.MediaType(t) {
	case models.MediaTypeGreeting, models.MediaTypeRecording, models.MediaTypeMusic,
		models.MediaTypeQueue, models.MediaTypeCustom:
		return true
	}
	return false
}

// tenantMediaPath resolves a library file's stored relative path to an
// absolute one, only when it stays inside the tenant's own media folder.
func tenantMediaPath(tenantID uint, rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	root := filepath.Join(mediaStorageRoot, fmt.Sprintf("tenants/%d/media", tenantID))
	return fileUnder(root, filepath.Join(mediaStorageRoot, rel))
}

// audioContentType is the Content-Type for an audio file, by extension.
func audioContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg":
		return "audio/ogg"
	}
	return "application/octet-stream"
}
