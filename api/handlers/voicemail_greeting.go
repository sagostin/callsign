package handlers

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"callsign/models"
	"callsign/services/esl"

	"github.com/gofiber/fiber/v2"
)

// maxGreetingBytes is plenty for a greeting: ten minutes of a phone-quality
// WAV file.
const maxGreetingBytes = 10 << 20

// greetingFormat is the file ending for audio that calls can play, by what
// the file holds rather than its name, or "" for anything else.
func greetingFormat(head []byte) string {
	switch {
	case len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WAVE")):
		return ".wav"
	case bytes.HasPrefix(head, []byte("ID3")):
		return ".mp3"
	case len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 && head[1]&0x06 == 0x02: // MPEG layer 3
		return ".mp3"
	}
	return ""
}

// UploadMailboxGreeting makes an uploaded file the greeting callers hear.
func (h *Handler) UploadMailboxGreeting(c *fiber.Ctx) error {
	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	header, err := c.FormFile("file")
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose an audio file"})
	}
	if header.Size > maxGreetingBytes {
		return c.Status(http.StatusRequestEntityTooLarge).JSON(fiber.Map{"error": "The file is larger than 10 MB"})
	}
	in, err := header.Open()
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose an audio file"})
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The file couldn't be read"})
	}
	format := greetingFormat(data)
	if format == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose a WAV or MP3 file"})
	}
	domain := h.tenantDomain(box.TenantID)
	if domain == "" {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be saved"})
	}
	// A new name each time: a call playing the old one isn't cut off, and
	// nothing serves an old copy.
	path := filepath.Join(esl.MailboxDir(domain, box.Extension), fmt.Sprintf("greeting_up_%d%s", time.Now().UnixNano(), format))
	err = os.MkdirAll(filepath.Dir(path), 0755)
	if err == nil {
		err = os.WriteFile(path, data, 0644)
	}
	old := box.GreetingPath
	if err == nil {
		err = h.DB.Model(&box).Updates(map[string]interface{}{"greeting_path": path, "greeting_type": "custom"}).Error
	}
	if err != nil {
		os.Remove(path)
		h.logError("API", "UploadMailboxGreeting: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be saved"})
	}
	models.DropGreetingFile(h.DB, old)
	return c.JSON(fiber.Map{"data": fiber.Map{"custom_greeting": true}})
}

// ResetMailboxGreeting returns a mailbox to the standard greeting.
func (h *Handler) ResetMailboxGreeting(c *fiber.Ctx) error {
	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	h.resetGreeting(&box)
	return c.JSON(fiber.Map{"data": fiber.Map{"custom_greeting": false}})
}

// StreamMailboxGreeting plays a mailbox's own greeting. Only files that are
// a greeting are served: one in the mailbox's folder, or a saved greeting
// of the same tenant.
func (h *Handler) StreamMailboxGreeting(c *fiber.Ctx) error {
	missing := func() error {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "This mailbox has no greeting of its own"})
	}
	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	if box.GreetingPath == "" {
		return missing()
	}
	path := filepath.Clean(box.GreetingPath)
	if domain := h.tenantDomain(box.TenantID); domain == "" || filepath.Dir(path) != esl.MailboxDir(domain, box.Extension) {
		var saved int64
		h.DB.Model(&models.GreetingScript{}).Where("file_path = ? AND tenant_id = ?", box.GreetingPath, box.TenantID).Count(&saved)
		if saved == 0 {
			return missing()
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return missing()
	}
	c.Set("Content-Type", audioContentType(path))
	c.Set("Cache-Control", "no-store")
	return c.Send(data)
}
