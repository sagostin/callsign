package handlers

import (
	"net/http"
	"net/mail"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"
	emailsvc "callsign/services/email"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// SystemEmailConfig is the server system mail goes through: the one saved on
// Global Settings when it is on, else the environment's.
func SystemEmailConfig(db *gorm.DB) *emailsvc.Config {
	cfg, _ := systemEmailConfig(db)
	return cfg
}

func systemEmailConfig(db *gorm.DB) (cfg *emailsvc.Config, source string) {
	if s := storedSystemEmail(db); s.Enabled {
		return emailsvc.FromSettings(s.Host, s.Port, s.Username, models.OpenSecret(s.Password), s.FromAddress, s.FromName, s.Encryption), "saved"
	}
	if cfg = emailsvc.LoadFromEnv(); cfg.Enabled {
		return cfg, "environment"
	}
	return cfg, "none"
}

func storedSystemEmail(db *gorm.DB) models.SystemEmailSettings {
	s := models.SystemEmailSettings{ID: 1, Port: "587", Encryption: "tls"}
	var rows []models.SystemEmailSettings
	if db.Where("id = ?", 1).Limit(1).Find(&rows); len(rows) > 0 {
		s = rows[0]
	}
	return s
}

// badMailServer says what is wrong with a mail server's settings, and with
// which field.
func badMailServer(host, port, username, from, encryption string) (field, msg string) {
	if host == "" || strings.ContainsAny(host, " \t\r\n/:@") {
		return "host", "Enter the mail server's name, without a port or https://"
	}
	if n, err := strconv.Atoi(port); port != "" && (err != nil || n < 1 || n > 65535) {
		return "port", "A port is a number from 1 to 65535"
	}
	if a, err := mail.ParseAddress(from); err != nil || a.Address != from {
		return "from", "Enter the email address mail comes from"
	}
	if encryption != "tls" && encryption != "ssl" && encryption != "none" {
		return "encryption", "Choose TLS, SSL or none"
	}
	// The mailer never sends a password over a plain connection.
	if encryption == "none" && username != "" && host != "localhost" && host != "127.0.0.1" {
		return "encryption", "Signing in needs encryption. Choose one, or empty the username"
	}
	return "", ""
}

func (h *Handler) systemEmailAnswer(c *fiber.Ctx) error {
	s := storedSystemEmail(h.DB)
	cfg, source := systemEmailConfig(h.DB)
	using := fiber.Map{"source": source}
	if source != "none" {
		using["host"], using["from"] = cfg.SMTPHost, cfg.FromAddress
	}
	return c.JSON(fiber.Map{"data": s, "password_set": s.Password != "", "using": using})
}

// GetSystemEmail: GET /api/system/email — the saved server (never its
// password) and the one in use.
func (h *Handler) GetSystemEmail(c *fiber.Ctx) error { return h.systemEmailAnswer(c) }

// UpdateSystemEmail: PUT /api/system/email — applies straight away. What the
// request leaves out stays; an empty password keeps the stored one, unless
// the username is empty too.
func (h *Handler) UpdateSystemEmail(c *fiber.Ctx) error {
	var req struct {
		models.SystemEmailSettings
		Password string `json:"password"`
	}
	req.SystemEmailSettings = storedSystemEmail(h.DB)
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	s := req.SystemEmailSettings
	s.ID = 1
	for _, v := range []*string{&s.Host, &s.Port, &s.Username, &s.FromAddress, &s.FromName} {
		*v = strings.TrimSpace(*v)
	}
	if strings.ContainsAny(s.FromName, "\r\n<>\"") {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "The sender's name can't have quotes or < >", "field": "from_name"})
	}
	if s.Enabled {
		if field, msg := badMailServer(s.Host, s.Port, s.Username, s.FromAddress, s.Encryption); msg != "" {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg, "field": field})
		}
	}
	switch {
	case req.Password != "":
		s.Password = models.SealSecret(req.Password)
	case s.Username == "":
		s.Password = ""
	}
	if err := h.DB.Save(&s).Error; err != nil {
		h.logError("SETTINGS", "UpdateSystemEmail: Failed to save", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the email settings"})
	}
	if h.EmailService != nil {
		h.EmailService.Use(SystemEmailConfig(h.DB))
	}
	return h.systemEmailAnswer(c)
}

// TestSystemEmail: POST /api/system/email/test — a test through the server in
// use, to the person asking.
func (h *Handler) TestSystemEmail(c *fiber.Ctx) error {
	cfg, source := systemEmailConfig(h.DB)
	if source == "none" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No email server is set up"})
	}
	return sendTestMail(c, cfg, "")
}

// sendTestMail sends the test to the person asking, else to the sender.
func sendTestMail(c *fiber.Ctx, cfg *emailsvc.Config, note string) error {
	to := cfg.FromAddress
	if claims := middleware.GetClaims(c); claims != nil && claims.Email != "" {
		to = claims.Email
	}
	if err := emailsvc.New(cfg).SendTest(to); err != nil {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Sending failed: " + err.Error()})
	}
	resp := fiber.Map{"message": "Test email sent", "recipient": to}
	if note != "" {
		resp["note"] = note
	}
	return c.JSON(resp)
}
