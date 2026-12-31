package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/moving"
	"callsign/services/peer"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// ---------- What this server does for a move ----------

// tenantsHere answers other servers about this one's tenants.
type tenantsHere struct{ h *Handler }

// TenantsHere is what the link to other servers asks when a tenant moves.
func (h *Handler) TenantsHere() peer.Tenants { return tenantsHere{h} }

func (t tenantsHere) Folders(id uint) ([]peer.Root, error) {
	var tenant models.Tenant
	if err := t.h.DB.Select("id", "domain").First(&tenant, id).Error; err != nil {
		return nil, err
	}
	return t.h.Backups.TenantFolders(tenant)
}

func (t tenantsHere) Elsewhere(id uint) bool { return models.Elsewhere(t.h.DB, id) != "" }

// Calls counts the tenant's calls on this server's switch.
func (t tenantsHere) Calls(id uint) (int, error) {
	if !fsConnected(t.h) {
		return 0, errors.New("FreeSWITCH there isn't connected, so its calls can't be counted")
	}
	raw, err := t.h.sofiaAPI("show channels as json")
	if err != nil {
		return 0, err
	}
	legs, ok := parsePanelLegs(raw)
	if !ok {
		return 0, errors.New("FreeSWITCH there didn't say which calls it has")
	}
	return len(tenantCalls(legs, t.h.tenantDomain(id))), nil
}

// LetGo takes a tenant that now lives on another server off this one's switch.
func (t tenantsHere) LetGo(id uint) error {
	h := t.h
	var tenant models.Tenant
	if err := h.DB.First(&tenant, id).Error; err != nil {
		return err
	}
	h.flushXMLCache()
	if h.WSHub != nil {
		h.WSHub.DropTenant(id)
	}
	h.reloadMessaging()
	if fsConnected(h) {
		h.endOnSwitch(tenant, h.tenantOnSwitch(tenant))
		for n := range streamNames(models.OwnMusicStreams(id)) {
			h.sofiaAPI("local_stream stop " + n)
		}
		h.refreshDomainAliases()
	}
	if h.Trunks != nil {
		if err := h.Trunks.Sync(); err != nil {
			return fmt.Errorf("its trunks weren't taken off the old server: %w", err)
		}
	}
	log.Infof("Tenant %d (%s) lives on %s now", id, tenant.Domain, tenant.Server)
	return nil
}

// TenantArrived has this server's switch take on a tenant that moved here.
func (h *Handler) TenantArrived(id uint) {
	h.flushXMLCache()
	if h.WSHub != nil {
		h.WSHub.DropTenant(id)
	}
	h.reloadMessaging()
	if !h.eslReady("tenant moving here") {
		return
	}
	h.refreshDomainAliases()
	if h.Trunks != nil {
		if err := h.Trunks.Sync(); err != nil {
			log.WithError(err).Warn("Trunks not up to date on the switch; trying again in a minute")
		}
	}
	h.musicChanged(id, nil)
	var queues []models.Queue
	h.DB.Select("id").Where("tenant_id = ? AND enabled = ?", id, true).Find(&queues)
	for _, q := range queues {
		h.syncQueueLive(id, q.ID, "")
	}
}

// TenantFilesCame runs a copy of more of a tenant's files, then has the switch
// use the music among them.
func (h *Handler) TenantFilesCame(id uint, copy func()) {
	before := models.OwnMusicStreams(id)
	copy()
	if after := models.OwnMusicStreams(id); fmt.Sprint(after) != fmt.Sprint(before) {
		h.musicChanged(id, before)
	}
}

// ---------- The pages ----------

func paramTenant(c *fiber.Ctx) uint {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	return uint(id)
}

// GetTenantMove: GET /api/system/tenants/:id/move is the tenant's last move,
// null when it never moved, and the copies of its files on other servers.
func (h *Handler) GetTenantMove(c *fiber.Ctx) error {
	mv, err := moving.Last(h.DB, paramTenant(c))
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The move couldn't be read"})
	}
	copies, err := moving.CopiesOf(h.DB, paramTenant(c))
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The copies of its files couldn't be read"})
	}
	return c.JSON(fiber.Map{"data": mv, "copies": copies})
}

// PreviewTenantMove: GET /api/system/tenants/:id/move/preview says what the
// tenant has on its server now.
func (h *Handler) PreviewTenantMove(c *fiber.Ctx) error {
	var t models.Tenant
	if err := h.DB.First(&t, paramTenant(c)).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	if h.Backups == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The server isn't ready"})
	}
	has, err := h.Backups.PreviewDelete(t)
	if err != nil {
		h.logError("TENANT", "PreviewTenantMove: failed", h.reqFields(c, map[string]interface{}{"error": err.Error(), "tenant_id": t.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't count what the tenant has"})
	}
	out := fiber.Map{"files": has.Files, "file_bytes": has.FileBytes, "trunks": h.signedInHere()}
	if n, err := h.TenantsHere().Calls(t.ID); err == nil {
		out["calls"] = n
	}
	return c.JSON(fiber.Map{"data": out})
}

// signedInHere names the provider's trunks that sign in from this server, so
// that only its tenants can use them.
func (h *Handler) signedInHere() []string {
	names := []string{}
	h.DB.Model(&models.Gateway{}).Where("by_tenant = ? AND register = ? AND enabled = ? AND server = ?", false, true, true, models.ThisServer()).
		Order("gateway_name").Pluck("gateway_name", &names)
	return names
}

// moveRequest is how a move is done.
type moveRequest struct {
	WhenIdle bool `json:"when_idle"` // wait until nobody is on a call
	// EvenLost moves a tenant whose server doesn't run, without its files.
	EvenLost bool `json:"even_lost"`
}

func moveProblem(err error) (int, string) {
	switch {
	case errors.Is(err, moving.ErrNoTenant):
		return http.StatusNotFound, "Tenant not found"
	case errors.Is(err, moving.ErrAlready):
		return http.StatusConflict, "The tenant is on that server already"
	case errors.Is(err, moving.ErrMoving):
		return http.StatusConflict, "The tenant is being moved already, or its last move isn't cleared up yet"
	case errors.Is(err, moving.ErrBusy):
		return http.StatusConflict, "An export of the tenant is running. Try again when it's done"
	case errors.Is(err, moving.ErrNotRunning):
		return http.StatusConflict, "The tenant's server isn't running. It can be moved without its files, which follow when that server is back"
	}
	return http.StatusInternalServerError, "The move couldn't be started"
}

// mayMoveTo checks a request to move tenants to this server, the one in
// ?server=, and answers it when it can't be done.
func (h *Handler) mayMoveTo(c *fiber.Ctx, req *moveRequest) (ok bool, err error) {
	if h.Moves == nil {
		return false, c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Only one server works here. Tenants can move when several share the load"})
	}
	if c.Query("server") != models.ThisServer() {
		return false, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose the server to move to", "field": "server"})
	}
	if len(c.Body()) > 0 && c.BodyParser(req) != nil {
		return false, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	return true, nil
}

// MoveTenant: POST /api/system/tenants/:id/move?server=name {when_idle,
// even_lost} starts a move to that server.
func (h *Handler) MoveTenant(c *fiber.Ctx) error {
	var req moveRequest
	if ok, err := h.mayMoveTo(c, &req); !ok {
		return err
	}
	mv, err := h.Moves.Start(paramTenant(c), middleware.GetUserID(c), req.WhenIdle, req.EvenLost)
	if err != nil {
		status, why := moveProblem(err)
		if status == http.StatusInternalServerError {
			h.logError("TENANT", "MoveTenant: not started", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		}
		return c.Status(status).JSON(fiber.Map{"error": why})
	}
	h.logInfo("TENANT", "MoveTenant: started", h.reqFields(c, map[string]interface{}{"tenant_id": mv.TenantID, "from": mv.From, "to": mv.To}))
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"data": mv})
}

// CancelTenantMove: DELETE /api/system/tenants/:id/move
func (h *Handler) CancelTenantMove(c *fiber.Ctx) error {
	id := paramTenant(c)
	ok, err := moving.Cancel(h.DB, id)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The move couldn't be cancelled"})
	}
	if !ok {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "There is no move to cancel: the tenant already works on the new server, or isn't being moved"})
	}
	return h.GetTenantMove(c)
}

// MoveServersTenants: POST /api/system/servers/:name/move-tenants?server=other
// moves all tenants of a server to another one.
func (h *Handler) MoveServersTenants(c *fiber.Ctx) error {
	var req moveRequest
	if ok, err := h.mayMoveTo(c, &req); !ok {
		return err
	}
	from, err := url.PathUnescape(c.Params("name"))
	if err != nil {
		from = c.Params("name")
	}
	if from == models.ThisServer() {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose another server to move them to", "field": "server"})
	}
	var tenants []models.Tenant
	if err := h.DB.Select("id", "name").Where("server = ?", from).Order("id").Find(&tenants).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Its tenants couldn't be read"})
	}
	started, problems := 0, []string{}
	for _, t := range tenants {
		if _, err := h.Moves.Start(t.ID, middleware.GetUserID(c), req.WhenIdle, req.EvenLost); err != nil {
			_, why := moveProblem(err)
			problems = append(problems, t.Name+": "+why)
			continue
		}
		started++
	}
	h.logInfo("TENANT", "MoveServersTenants: started", h.reqFields(c, map[string]interface{}{"from": from, "to": models.ThisServer(), "tenants": started, "problems": problems}))
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"data": fiber.Map{"started": started, "problems": problems}})
}
