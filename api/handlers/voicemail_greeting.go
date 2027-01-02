package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"callsign/models"
	"callsign/services/audio"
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

// UploadMailboxGreeting makes an uploaded file the greeting callers hear, or
// text read by a voice: JSON {text, provider, voice_id, speed}.
func (h *Handler) UploadMailboxGreeting(c *fiber.Ctx) error {
	var box models.VoicemailBox
	if err := h.findVoicemailBox(c, &box); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Voicemail box not found"})
	}
	if c.Is("json") {
		return h.speakMailboxGreeting(c, &box)
	}
	header, err := c.FormFile("file")
	if err != nil {
		return badRequest(c, "Choose an audio file")
	}
	if header.Size > maxGreetingBytes {
		return c.Status(http.StatusRequestEntityTooLarge).JSON(fiber.Map{"error": "The file is larger than 10 MB"})
	}
	src, _, done, err := uploadedFile(c)
	if err != nil {
		return badRequest(c, "The file couldn't be read")
	}
	defer done()
	head := make([]byte, 16)
	if f, err := os.Open(src); err == nil {
		n, _ := io.ReadFull(f, head)
		head = head[:n]
		f.Close()
	}
	// WAV and MP3 files are kept as they are. What a browser records, and
	// anything else, is converted.
	return h.setMailboxGreeting(c, &box, greetingFormat(head), func(path string) error {
		if filepath.Ext(path) != ".wav" || greetingFormat(head) == ".wav" {
			data, err := os.ReadFile(src)
			if err != nil {
				return err
			}
			return os.WriteFile(path, data, 0644)
		}
		_, err := audio.Convert(context.Background(), src, audio.Out{Path: path, Rate: audio.VoiceRate})
		if err != nil && !errors.Is(err, audio.ErrNoTool) {
			return inputError("Choose a sound file, such as WAV or MP3")
		}
		return err
	})
}

// setMailboxGreeting has write make a mailbox's new greeting, and uses it.
func (h *Handler) setMailboxGreeting(c *fiber.Ctx, box *models.VoicemailBox, format string, write func(path string) error) error {
	if format == "" {
		format = ".wav"
	}
	domain := h.tenantDomain(box.TenantID)
	if domain == "" {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be saved"})
	}
	// A new name each time: a call playing the old one isn't cut off, and
	// nothing serves an old copy.
	path := filepath.Join(esl.MailboxDir(domain, box.Extension), fmt.Sprintf("greeting_up_%d%s", time.Now().UnixNano(), format))
	err := os.MkdirAll(filepath.Dir(path), 0755)
	if err == nil {
		err = write(path)
	}
	if err == nil {
		err = h.useGreeting(box, path)
	}
	if err == nil {
		return c.JSON(fiber.Map{"data": fiber.Map{"custom_greeting": true}})
	}
	os.Remove(path)
	var bad inputError
	if errors.As(err, &bad) {
		return badRequest(c, err.Error())
	}
	h.logError("API", "setMailboxGreeting: "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be saved"})
}

// speakMailboxGreeting makes a mailbox's greeting from text.
func (h *Handler) speakMailboxGreeting(c *fiber.Ctx, box *models.VoicemailBox) error {
	var in spokenInput
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid input")
	}
	m := models.MediaFile{TenantID: box.TenantID}
	if _, err := h.applySpoken(&m, in); err != nil {
		return badRequest(c, err.Error())
	}
	if m.Text == "" {
		return badRequest(c, "Enter what the greeting says")
	}
	// Not the request's own context, which Fiber uses again.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	src, err := h.speakToFile(ctx, box.TenantID, m.ProfileID, m.Text, m.VoiceID, m.Speed)
	if errors.Is(err, models.ErrSpokenLimit) {
		return c.Status(http.StatusTooManyRequests).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": sentence(err)})
	}
	defer os.Remove(src)
	return h.setMailboxGreeting(c, box, ".wav", func(path string) error {
		_, err := audio.Convert(ctx, src, audio.Out{Path: path, Rate: audio.VoiceRate})
		return err
	})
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
