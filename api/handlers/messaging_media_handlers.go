package handlers

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
)

// mediaNow is the clock media links are checked against (tests).
var mediaNow = time.Now

// PublicMedia serves an attachment to the carrier sending it, by a
// signed link that expires (no sign-in). GET /api/media/m/:token
func (h *Handler) PublicMedia(c *fiber.Ctx) error {
	secret := ""
	if h.Config != nil {
		secret = h.Config.JWTSecret
	}
	id, ok := messaging.ParseMediaToken(secret, c.Params("token"), mediaNow())
	if !ok {
		return c.SendStatus(http.StatusNotFound)
	}
	var att models.ChatAttachment
	if h.DB.First(&att, id).Error != nil || att.DataBase64 == "" {
		return c.SendStatus(http.StatusNotFound)
	}
	return sendAttachment(c, &att)
}

// InboxAttachment is an attachment in a texting thread the viewer may
// see: the stored copy, or the carrier's link while it isn't fetched.
// GET /api/messaging/attachments/:id
func (h *Handler) InboxAttachment(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var att models.ChatAttachment
	if h.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&att).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Attachment not found"})
	}
	var msg models.ChatMessage
	var thread models.ChatThread
	if h.DB.Select("id", "thread_id").First(&msg, att.MessageID).Error != nil || h.DB.First(&thread, msg.ThreadID).Error != nil ||
		thread.TenantID != tenantID || !h.canSeeThread(c, &thread) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Attachment not found"})
	}
	if att.DataBase64 == "" {
		if att.ExternalURL == "" {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Attachment not found"})
		}
		return c.Redirect(att.ExternalURL, http.StatusFound)
	}
	return sendAttachment(c, &att)
}

// sendAttachment writes a stored attachment. Anything but a picture,
// video or sound is a download, and nothing is run or sniffed: inbound
// files are whatever the sender sent.
func sendAttachment(c *fiber.Ctx, att *models.ChatAttachment) error {
	data, err := base64.StdEncoding.DecodeString(att.DataBase64)
	if err != nil {
		return c.SendStatus(http.StatusNotFound)
	}
	ct := strings.ToLower(att.ContentType)
	inline := strings.HasPrefix(ct, "image/") && ct != "image/svg+xml" || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/")
	if !inline && ct != "application/pdf" && ct != "text/vcard" && ct != "text/x-vcard" {
		ct = "application/octet-stream"
	}
	name := strings.NewReplacer(`"`, "", "\r", "", "\n", "", "\\", "").Replace(att.FileName)
	if name == "" {
		name = "attachment"
	}
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	c.Set("Content-Type", ct)
	c.Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disp, name))
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Set("Cache-Control", "private, no-store")
	return c.Send(data)
}

// readMedia takes the files of a multipart send (field "media").
func readMedia(c *fiber.Ctx) ([]messaging.MediaItem, error) {
	if !strings.HasPrefix(strings.ToLower(c.Get("Content-Type")), "multipart/form-data") {
		return nil, nil
	}
	form, err := c.MultipartForm()
	if err != nil {
		return nil, fmt.Errorf("couldn't read the attachments")
	}
	files := form.File["media"]
	if len(files) > messaging.MaxAttachments {
		return nil, fmt.Errorf("attach up to %d files", messaging.MaxAttachments)
	}
	var items []messaging.MediaItem
	for _, fh := range files {
		if fh.Size > messaging.MaxAttachmentBytes {
			return nil, fmt.Errorf("%s is over %d MB", fh.Filename, messaging.MaxAttachmentBytes>>20)
		}
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("couldn't read %s", fh.Filename)
		}
		data, err := io.ReadAll(io.LimitReader(f, messaging.MaxAttachmentBytes+1))
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("couldn't read %s", fh.Filename)
		}
		ct := fh.Header.Get("Content-Type")
		if ct == "" || ct == "application/octet-stream" {
			ct = http.DetectContentType(data)
		}
		items = append(items, messaging.MediaItem{ContentType: ct, Data: data, FileName: fh.Filename})
	}
	return items, nil
}
