package handlers

import (
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/fax/emailfax"

	"github.com/gofiber/fiber/v2"
)

// Email to fax: each fax box can have a mailbox that CallSign checks for
// email to fax (services/fax/emailfax).

// mailboxView is a mailbox as the portal sees it: never the password.
func mailboxView(mb *models.FaxMailbox) fiber.Map {
	return fiber.Map{
		"mailbox": mb, "password_set": mb.Password != "",
		"check_every_seconds": int(emailfax.Every.Seconds()),
	}
}

// mailboxBox finds the request's fax box (:boxId) in the tenant.
func (fh *FaxHandler) mailboxBox(c *fiber.Ctx) (*models.FaxBox, error) {
	id, _ := strconv.ParseUint(c.Params("boxId"), 10, 64)
	var box models.FaxBox
	err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&box).Error
	return &box, err
}

// GetFaxMailbox returns a box's email-to-fax mailbox (a blank one when it
// has none yet).
// GET /api/fax/boxes/:boxId/mailbox
func (fh *FaxHandler) GetFaxMailbox(c *fiber.Ctx) error {
	box, err := fh.mailboxBox(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}
	mb := models.FaxMailbox{TenantID: box.TenantID, FaxBoxID: box.ID, Port: 993, Security: models.MailboxTLS, Folder: "INBOX", CoverFromBody: true}
	fh.Handler.DB.Where("fax_box_id = ? AND tenant_id = ?", box.ID, box.TenantID).First(&mb)
	return c.JSON(mailboxView(&mb))
}

type mailboxInput struct {
	Enabled        bool     `json:"enabled"`
	Host           string   `json:"host"`
	Port           int      `json:"port"`
	Security       string   `json:"security"`
	Username       string   `json:"username"`
	Password       *string  `json:"password"` // nil or "": keep the saved one
	Folder         string   `json:"folder"`
	AllowedSenders []string `json:"allowed_senders"`
	CoverFromBody  bool     `json:"cover_from_body"`
}

// apply checks the input and copies it onto mb. It returns a message for
// the admin, or "".
func (in *mailboxInput) apply(mb *models.FaxMailbox) string {
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	in.Folder = strings.TrimSpace(in.Folder)
	if in.Folder == "" {
		in.Folder = "INBOX"
	}
	if in.Port == 0 {
		in.Port = 993
		if in.Security == models.MailboxStartTLS || in.Security == models.MailboxPlain {
			in.Port = 143
		}
	}
	switch in.Security {
	case "":
		in.Security = models.MailboxTLS
	case models.MailboxTLS, models.MailboxStartTLS, models.MailboxPlain:
	default:
		return "Security must be tls, starttls or none"
	}
	if in.Port < 1 || in.Port > 65535 {
		return "The port must be between 1 and 65535"
	}
	if strings.ContainsAny(in.Host, " /:@") {
		return "Enter the mail server's name only, for example imap.example.com"
	}
	senders, err := emailfax.NormalizeSenders(in.AllowedSenders)
	if err != nil {
		return err.Error()
	}
	mb.Enabled, mb.Host, mb.Port, mb.Security = in.Enabled, in.Host, in.Port, in.Security
	mb.Username, mb.Folder, mb.AllowedSenders, mb.CoverFromBody = in.Username, in.Folder, senders, in.CoverFromBody
	if in.Password != nil && *in.Password != "" {
		mb.Password = emailfax.SealPassword(*in.Password)
	}
	if mb.Enabled {
		switch {
		case mb.Host == "" || mb.Username == "":
			return "Enter the mail server and the login to check"
		case mb.Password == "":
			return "Enter the mailbox password"
		case len(mb.AllowedSenders) == 0:
			return "Add who may send faxes by email: addresses or @domains"
		}
	}
	return ""
}

// SaveFaxMailbox creates or updates a box's mailbox.
// PUT /api/fax/boxes/:boxId/mailbox
func (fh *FaxHandler) SaveFaxMailbox(c *fiber.Ctx) error {
	box, err := fh.mailboxBox(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}
	var in mailboxInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	mb := models.FaxMailbox{TenantID: box.TenantID, FaxBoxID: box.ID}
	fh.Handler.DB.Where("fax_box_id = ? AND tenant_id = ?", box.ID, box.TenantID).First(&mb)
	if msg := in.apply(&mb); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	// A changed server or login starts the status afresh.
	mb.LastError = ""
	if err := fh.Handler.DB.Save(&mb).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the mailbox"})
	}
	return c.JSON(mailboxView(&mb))
}

// TestFaxMailbox logs in with the form's settings (the saved password
// unless a new one is given) and counts the unread emails, changing
// nothing.
// POST /api/fax/boxes/:boxId/mailbox/test
func (fh *FaxHandler) TestFaxMailbox(c *fiber.Ctx) error {
	box, err := fh.mailboxBox(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}
	var in mailboxInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	var saved models.FaxMailbox
	fh.Handler.DB.Where("fax_box_id = ? AND tenant_id = ?", box.ID, box.TenantID).First(&saved)
	mb := saved
	in.Enabled = false // only the connection matters here
	if msg := in.apply(&mb); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if mb.Host == "" || mb.Username == "" || mb.Password == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Enter the mail server, login and password"})
	}
	conn, err := emailfax.Connect(&mb)
	if err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": err.Error()})
	}
	defer conn.Logout()
	n, err := emailfax.Unread(conn)
	if err != nil {
		return c.JSON(fiber.Map{"ok": false, "error": "Logged in, but can't search the folder: " + err.Error()})
	}
	return c.JSON(fiber.Map{"ok": true, "unread": n})
}
