package handlers

import (
	"callsign/database"
	"callsign/models"
	"callsign/services/servers"
	"errors"
	"net/url"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// ListServers is every server that has used the database, and what each does.
func (h *Handler) ListServers(c *fiber.Ctx) error {
	list, err := servers.List(h.DB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The servers couldn't be listed"})
	}
	var set *database.Set
	if h.Config != nil {
		set = h.Config.Databases
	}
	// Whether system admins get an email when something is wrong with them.
	to, err := servers.AdminEmails(h.DB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The servers couldn't be listed"})
	}
	alerts := fiber.Map{"to": len(to), "email": h.EmailService != nil && h.EmailService.IsEnabled()}
	return c.JSON(fiber.Map{"data": list, "alerts": alerts, "database": servers.Databases(c.Context(), h.DB, set),
		"here": models.ThisServer()})
}

// ForgetServer takes a server that is gone off the list.
func (h *Handler) ForgetServer(c *fiber.Ctx) error {
	name, err := url.PathUnescape(c.Params("name"))
	if err != nil {
		name = c.Params("name")
	}
	switch err := servers.Forget(h.DB, name); {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "There is no such server"})
	case errors.Is(err, servers.ErrInUse):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "This server is running. Stop it first"})
	case errors.Is(err, servers.ErrHasTenants):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Tenants live on this server, so it stays on the list. Move them to another server first"})
	case err != nil:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The server couldn't be removed"})
	}
	return c.JSON(fiber.Map{"message": "Removed"})
}
