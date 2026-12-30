package handlers

import (
	"net"
	"strings"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// CertificateAllowed tells the reverse proxy on this server whether to get a
// certificate for ?domain=: only for a tenant's, so nobody can make it ask
// for others by pointing them here. Anyone else gets a 404: it would list
// the tenants.
func (h *Handler) CertificateAllowed(c *fiber.Ctx) error {
	ip := net.ParseIP(c.IP())
	if ip == nil || !ip.IsLoopback() {
		return c.SendStatus(fiber.StatusNotFound)
	}
	domain := strings.ToLower(strings.TrimSpace(c.Query("domain")))
	var n int64
	if domain != "" {
		if err := h.DB.Model(&models.Tenant{}).Where("LOWER(domain) = ? AND enabled = ?", domain, true).Count(&n).Error; err != nil {
			return c.SendStatus(fiber.StatusServiceUnavailable)
		}
	}
	if n == 0 {
		return c.SendStatus(fiber.StatusForbidden)
	}
	return c.SendStatus(fiber.StatusOK)
}
