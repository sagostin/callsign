package handlers

import (
	"net/http"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

func statusView(e *models.Extension) fiber.Map {
	saved := e.SavedStatuses
	if saved == nil {
		saved = models.SavedStatuses{}
	}
	return fiber.Map{"state": e.StatusNow(), "note": e.StatusNote, "until": e.StatusUntil, "saved": saved}
}

// GetPortalStatus is the signed-in person's own status.
// GET /api/extension/portal/status
func (h *Handler) GetPortalStatus(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	return c.JSON(fiber.Map{"data": statusView(ext)})
}

// SetPortalStatus sets it: state, a note, and when it ends (after).
// PUT /api/extension/portal/status
func (h *Handler) SetPortalStatus(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	var in struct {
		State string `json:"state"`
		Note  string `json:"note"`
		After string `json:"after"` // "30m", "1h", "today"; "" until it's changed; "keep" the end it has
	}
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "That status can't be read")
	}
	until := ext.StatusUntil
	if in.After != "keep" {
		var err error
		if until, err = models.StatusEnds(in.After, time.Now().In(models.TenantLocation(h.DB, ext.TenantID))); err != nil {
			return badRequest(c, sentence(err))
		}
	}
	before := *ext
	if err := ext.PickStatus(in.State, in.Note, until); err != nil {
		return badRequest(c, sentence(err))
	}
	if err := h.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Updates(map[string]interface{}{
		"do_not_disturb": ext.DoNotDisturb, "user_status": ext.UserStatus, "status_note": ext.StatusNote, "status_until": ext.StatusUntil,
	}).Error; err != nil {
		h.logError("EXT_PORTAL", "SetPortalStatus: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save your status"})
	}
	h.dndChanged(&before, ext)
	return c.JSON(fiber.Map{"data": statusView(ext)})
}

// SavePortalStatuses replaces the statuses the person keeps to pick again.
// PUT /api/extension/portal/status/saved
func (h *Handler) SavePortalStatuses(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	var in struct {
		Saved models.SavedStatuses `json:"saved"`
	}
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Those statuses can't be read")
	}
	list, err := in.Saved.Clean()
	if err != nil {
		return badRequest(c, sentence(err))
	}
	if err := h.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Update("saved_statuses", list).Error; err != nil {
		h.logError("EXT_PORTAL", "SavePortalStatuses: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save your statuses"})
	}
	ext.SavedStatuses = list
	return c.JSON(fiber.Map{"data": statusView(ext)})
}

// dndChanged tells phones and the switch when do not disturb has changed.
func (h *Handler) dndChanged(before, after *models.Extension) {
	if before.DoNotDisturb == after.DoNotDisturb {
		return
	}
	h.extensionLamps(before, after)
	h.flushDirectoryUsers(h.tenantDomain(after.TenantID), []string{after.Extension})
}

// colleagueStatus is what the portal shows about a colleague.
type colleagueStatus struct {
	Presence models.PresenceState `json:"presence"`
	Note     string               `json:"note,omitempty"`
}

// GetDirectoryStatus is how the people in the company directory are now, by
// extension number. Someone with nothing to tell (nothing signed in, and no
// status) is left out.
// GET /api/extension/portal/directory/status
func (h *Handler) GetDirectoryStatus(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	panel, _, _, err := h.panelNow(ext.TenantID)
	var listed []uint
	if err == nil {
		err = h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND enabled = ? AND directory_visible = ? AND id <> ?", ext.TenantID, true, true, ext.ID).
			Pluck("id", &listed).Error
	}
	if err != nil {
		h.logError("EXT_PORTAL", "GetDirectoryStatus: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't read who is available"})
	}
	show := map[uint]bool{}
	for _, id := range listed {
		show[id] = true
	}
	out := map[string]colleagueStatus{}
	for _, e := range panel {
		if !show[e.ID] {
			continue
		}
		s := colleagueStatus{Presence: e.Presence, Note: e.StatusNote}
		if s.Presence == models.PresenceOffline || s.Presence == panelUnknown {
			// Being away or on do not disturb is still worth knowing.
			if s.Presence = ""; e.Status != models.StatusAvailable {
				s.Presence = models.StatusPresence(e.Status)
			}
		}
		if s.Presence != "" || s.Note != "" {
			out[e.Extension] = s
		}
	}
	return c.JSON(fiber.Map{"data": out})
}

// EndStatuses clears statuses as their time comes, until stop closes.
func (h *Handler) EndStatuses(stop <-chan struct{}) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			h.endStatuses(time.Now())
		}
	}
}

func (h *Handler) endStatuses(now time.Time) {
	off, err := models.EndStatuses(h.DB, now)
	if err != nil {
		log.WithError(err).Error("Couldn't end statuses")
	}
	for i := range off {
		after := off[i]
		after.DoNotDisturb = false
		h.dndChanged(&off[i], &after)
	}
}
