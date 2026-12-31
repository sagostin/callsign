package handlers

import (
	"callsign/models"
	"callsign/services/audio"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// =====================
// Recordings (the Audio page's first tab)
// =====================

// ListMediaFiles: GET /audio-library: a tenant's recordings and those the
// system admin shares, or for the system admin the shared ones.
func (h *Handler) ListMediaFiles(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	owners := []uint{owner}
	if owner != 0 {
		owners = append(owners, 0)
	}
	query := h.DB.Where("tenant_id IN ?", owners)
	if search := c.Query("search"); search != "" {
		search = "%" + strings.ToLower(search) + "%"
		query = query.Where("LOWER(name) LIKE ? OR LOWER(description) LIKE ?", search, search)
	}
	files := []models.MediaFile{}
	if err := query.Order("name, id").Find(&files).Error; err != nil {
		h.logError("MEDIA_DB", "ListMediaFiles: Failed to fetch files", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch files"})
	}
	// Files put in the folder by hand, on a server that has none listed yet.
	if len(files) == 0 && owner != 0 && c.Query("search") == "" {
		if synced, err := h.syncTenantMediaFiles(owner); err == nil {
			files = append(files, synced...)
		}
	}
	for i := range files {
		files[i].Shared = owner != 0 && files[i].TenantID == 0
	}
	return c.JSON(fiber.Map{"data": files})
}

// syncTenantMediaFiles scans the tenant's media directory and adds missing files to DB
func (h *Handler) syncTenantMediaFiles(tenantID uint) ([]models.MediaFile, error) {
	var synced []models.MediaFile
	storageRoot := models.MediaStorageRoot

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

// mediaFile is the recording a request names, one of the owner's own; nil
// means it answered.
func (h *Handler) mediaFile(c *fiber.Ctx) (owner uint, m *models.MediaFile, resp error) {
	owner, ok := audioOwner(c)
	if !ok {
		return 0, nil, noTenant(c)
	}
	id, _ := strconv.Atoi(c.Params("id"))
	m = &models.MediaFile{}
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, owner).First(m).Error; err != nil {
		return owner, nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Recording not found"})
	}
	return owner, m, nil
}

// newMediaPath is a free file name in the owner's folder, from the
// recording's name. FreeSWITCH takes the path as an application argument,
// so it has safe characters only.
func newMediaPath(owner uint, name string) string {
	base := strings.TrimSuffix(safeFileName(name+".wav"), ".wav")
	if base == "" {
		base = "recording"
	}
	dir := models.MediaDir(owner)
	for i, n := 2, base; ; i++ {
		rel := filepath.Join(dir, n+".wav")
		if _, err := os.Stat(filepath.Join(models.MediaStorageRoot, rel)); os.IsNotExist(err) {
			return rel
		}
		n = fmt.Sprintf("%s-%d", base, i)
	}
}

// saveMedia converts src into the recording's file and notes its size and
// length. One that has a file keeps its place, so whatever plays it plays
// the new audio.
func (h *Handler) saveMedia(ctx context.Context, m *models.MediaFile, src string) error {
	if m.Path == "" {
		m.Path = newMediaPath(m.TenantID, m.Name)
	}
	full, ok := mediaPath(m.TenantID, m.Path)
	if !ok {
		return fmt.Errorf("recording %d is outside its folder", m.ID)
	}
	secs, err := audio.Convert(ctx, src, audio.Out{Path: full, Rate: audio.VoiceRate})
	if err != nil {
		return err
	}
	if st, err := os.Stat(full); err == nil {
		m.Size = st.Size()
	}
	m.Filename, m.MimeType, m.Seconds = filepath.Base(full), audioContentType(full), secs
	return nil
}

// UploadMediaFile: POST /audio-library (multipart: file, name, description):
// any common audio format.
func (h *Handler) UploadMediaFile(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	src, called, done, err := uploadedFile(c)
	if err != nil {
		return badRequest(c, err.Error())
	}
	defer done()
	m := models.MediaFile{TenantID: owner, Name: strings.TrimSpace(c.FormValue("name", called)),
		Description: strings.TrimSpace(c.FormValue("description")), Type: models.MediaTypeRecording}
	if m.Name == "" {
		return badRequest(c, "Give the recording a name")
	}
	if err := h.saveMedia(c.Context(), &m, src); err != nil {
		return h.audioError(c, "UploadMediaFile", err)
	}
	if err := h.DB.Create(&m).Error; err != nil {
		if full, ok := mediaPath(owner, m.Path); ok {
			os.Remove(full)
		}
		h.logError("MEDIA_DB", "UploadMediaFile: Failed to create database record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create database record"})
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"message": "File uploaded successfully", "data": m})
}

// ReplaceMediaFile: PUT /audio-library/:id/file (multipart: file): other
// audio in the same recording. It's no longer made from text.
func (h *Handler) ReplaceMediaFile(c *fiber.Ctx) error {
	_, m, resp := h.mediaFile(c)
	if m == nil {
		return resp
	}
	if m.Status == models.MediaMaking {
		return badRequest(c, "This recording is still being made")
	}
	src, _, done, err := uploadedFile(c)
	if err != nil {
		return badRequest(c, err.Error())
	}
	defer done()
	if err := h.saveMedia(c.Context(), m, src); err != nil {
		return h.audioError(c, "ReplaceMediaFile", err)
	}
	m.Text, m.VoiceID, m.ProfileID, m.Status, m.Error = "", "", nil, "", ""
	if err := h.DB.Save(m).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update record"})
	}
	return c.JSON(fiber.Map{"data": m})
}

// spokenInput is a recording made from text.
type spokenInput struct {
	Name        *string  `json:"name"`
	Description *string  `json:"description"`
	Text        *string  `json:"text"`
	Provider    *string  `json:"provider"` // "flite" or "profile:<id>"
	VoiceID     *string  `json:"voice_id"`
	Speed       *float64 `json:"speed"`
}

// apply puts what was sent on m, and says whether it has to be spoken again.
func (h *Handler) applySpoken(m *models.MediaFile, in spokenInput) (again bool, err error) {
	if in.Name != nil {
		if m.Name = strings.TrimSpace(*in.Name); m.Name == "" {
			return false, inputError("Give the recording a name")
		}
	}
	if in.Description != nil {
		m.Description = strings.TrimSpace(*in.Description)
	}
	if in.Text != nil && strings.TrimSpace(*in.Text) != "" {
		if msg := greetingTextOK(*in.Text); msg != "" {
			return false, inputError(msg)
		}
		again = again || m.Text != *in.Text
		m.Text = *in.Text
	} else if in.Text != nil && m.Text != "" {
		return false, inputError("Enter what the recording says")
	}
	if m.Text == "" {
		return false, nil
	}
	if in.Provider != nil {
		g := models.GreetingScript{}
		if err := h.greetingVoice(&g, m.TenantID, *in.Provider); err != nil {
			return false, err
		}
		again = again || (g.ProfileID == nil) != (m.ProfileID == nil) || g.ProfileID != nil && *g.ProfileID != *m.ProfileID
		m.ProfileID = g.ProfileID
	}
	if in.VoiceID != nil {
		again = again || m.VoiceID != *in.VoiceID
		m.VoiceID = *in.VoiceID
	}
	if in.Speed != nil {
		again = again || m.Speed != *in.Speed
		m.Speed = *in.Speed
	}
	if m.ProfileID == nil {
		if n := len([]rune(m.Text)); n > maxSwitchChars {
			return false, inputError(fmt.Sprintf("The built-in voice says up to %d characters at a time, and this is %d", maxSwitchChars, n))
		}
	}
	return again || m.Status == models.MediaFailed || m.Path == "", nil
}

// SpeakMediaFile: POST /audio-library/speak: a recording made from text.
// It answers at once, and the recording is ready when its status is "".
func (h *Handler) SpeakMediaFile(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	var in spokenInput
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid input")
	}
	m := models.MediaFile{TenantID: owner, Type: models.MediaTypeRecording}
	if in.Name == nil {
		in.Name = new(string)
	}
	if _, err := h.applySpoken(&m, in); err != nil {
		return badRequest(c, err.Error())
	}
	if m.Text == "" {
		return badRequest(c, "Enter what the recording says")
	}
	m.Status = models.MediaMaking
	if err := h.DB.Create(&m).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create database record"})
	}
	go h.makeSpoken(m)
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": m})
}

// makeSpoken speaks a recording's text into its file.
func (h *Handler) makeSpoken(m models.MediaFile) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	src, err := h.speakToFile(ctx, m.TenantID, m.ProfileID, m.Text, m.VoiceID, m.Speed)
	if err == nil {
		err = h.saveMedia(ctx, &m, src)
		os.Remove(src)
	}
	set := map[string]interface{}{"status": "", "error": "", "path": m.Path, "filename": m.Filename, "mime_type": m.MimeType, "size": m.Size, "seconds": m.Seconds}
	if err != nil {
		h.logWarn("MEDIA_DB", "A recording couldn't be made from text: "+err.Error(), map[string]interface{}{"id": m.ID})
		set = map[string]interface{}{"status": models.MediaFailed, "error": err.Error()}
	}
	h.DB.Model(&models.MediaFile{}).Where("id = ?", m.ID).Updates(set)
}

// StopMakingRecordings marks recordings the API was making when it stopped.
func (h *Handler) StopMakingRecordings() {
	db := h.DB
	if models.ThisServer() != "" { // others may be making theirs
		db = models.Here(db, "tenant_id")
	}
	db.Model(&models.MediaFile{}).Where("status = ?", models.MediaMaking).
		Updates(map[string]interface{}{"status": models.MediaFailed, "error": "It was interrupted. Edit and save it to make it again"})
}

// UpdateMediaFile: PUT /audio-library/:id: its name and note, and for one
// made from text what it says, which makes it again in the same place.
func (h *Handler) UpdateMediaFile(c *fiber.Ctx) error {
	_, m, resp := h.mediaFile(c)
	if m == nil {
		return resp
	}
	var in spokenInput
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid input")
	}
	making := m.Status == models.MediaMaking
	if making && in.Text != nil {
		return badRequest(c, "This recording is still being made")
	}
	again, err := h.applySpoken(m, in)
	if err != nil {
		return badRequest(c, err.Error())
	}
	cols := []string{"name", "description", "text", "voice_id", "profile_id", "speed"}
	if again && !making {
		m.Status, m.Error = models.MediaMaking, ""
		cols = append(cols, "status", "error")
	}
	if err := h.DB.Model(m).Select(cols).Updates(m).Error; err != nil {
		h.logError("MEDIA_DB", "UpdateMediaFile: Failed to update record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update record"})
	}
	if again && !making {
		go h.makeSpoken(*m)
	}
	return c.JSON(fiber.Map{"message": "Updated successfully", "data": m})
}

// DeleteMediaFile: DELETE /audio-library/:id. One that's played somewhere
// stays until that's changed.
func (h *Handler) DeleteMediaFile(c *fiber.Ctx) error {
	owner, m, resp := h.mediaFile(c)
	if m == nil {
		return resp
	}
	if m.Path != "" {
		uses := models.SoundUses(h.DB, m.PlaybackPath)
		if rel, ok := strings.CutPrefix(m.Path, fmt.Sprintf("tenants/%d/", owner)); ok {
			uses = append(uses, models.SoundUses(h.DB, models.AudioRefCustom+rel)...)
		}
		uses = append(uses, models.RulesPlaying(h.DB, owner, fmt.Sprintf("recording:%d", m.ID))...)
		if by := models.UsedBy(uses); by != "" {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("%s is played by %s. Choose another recording there first", m.Name, by)})
		}
	}
	if err := h.DB.Delete(m).Error; err != nil {
		h.logError("MEDIA_DB", "DeleteMediaFile: Failed to delete database record", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete database record"})
	}

	// Remove the file unless another row still uses it (older uploads could
	// share a name). A file already gone is fine.
	var others int64
	h.DB.Model(&models.MediaFile{}).Where("tenant_id = ? AND path = ?", owner, m.Path).Count(&others)
	if fullPath, ok := mediaPath(owner, m.Path); ok && others == 0 {
		if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
			h.logWarn("MEDIA_DB", "DeleteMediaFile: Failed to delete file", h.reqFields(c, map[string]interface{}{"path": fullPath, "error": err.Error()}))
		}
	}
	return c.JSON(fiber.Map{"message": "File deleted successfully"})
}

// StreamMediaFile serves a recording for playback: the owner's, or for a
// tenant a shared one.
func (h *Handler) StreamMediaFile(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	id, _ := strconv.Atoi(c.Params("id"))
	var mediaFile models.MediaFile
	if err := h.DB.Where("id = ? AND tenant_id IN ?", id, []uint{owner, 0}).First(&mediaFile).Error; err != nil {
		h.logWarn("MEDIA_DB", "StreamMediaFile: File not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found"})
	}

	fullPath, ok := mediaPath(mediaFile.TenantID, mediaFile.Path)
	if !ok {
		h.logWarn("MEDIA_DB", "StreamMediaFile: Path outside its folder", h.reqFields(c, nil))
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

// mediaPath resolves a recording's stored relative path to an absolute one,
// only when it stays inside the owner's own folders: media, and greetings
// for those made on the old AI Greetings page.
func mediaPath(owner uint, rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	dirs := []string{models.SharedMediaDir}
	if owner != 0 {
		dirs = []string{fmt.Sprintf("tenants/%d/media", owner), fmt.Sprintf("tenants/%d/greetings", owner)}
	}
	for _, d := range dirs {
		if p, ok := fileUnder(filepath.Join(models.MediaStorageRoot, d), filepath.Join(models.MediaStorageRoot, rel)); ok {
			return p, true
		}
	}
	return "", false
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
