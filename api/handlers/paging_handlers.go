package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// Paging Groups
// =====================

func (h *Handler) ListPageGroups(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var groups []models.PageGroup
	h.DB.Where("tenant_id = ?", tenantID).Preload("Destinations").Order("name").Find(&groups)

	return c.JSON(groups)
}

// pageMembersInput is the member list a page group save carries:
// extensions or ranges ("1000-1099").
type pageMembersInput struct {
	Destinations *[]struct {
		Destination string `json:"destination"`
	} `json:"destinations"`
}

// pageGroupDestinations checks a member list and turns it into rows.
func pageGroupDestinations(in pageMembersInput, tenantID uint) ([]models.PageGroupDestination, error) {
	var rows []models.PageGroupDestination
	seen := map[string]bool{}
	for _, d := range *in.Destinations {
		v := strings.TrimSpace(d.Destination)
		if v == "" || seen[v] {
			continue
		}
		if _, _, err := models.PageMemberSpec(v); err != nil {
			return nil, err
		}
		seen[v] = true
		rows = append(rows, models.PageGroupDestination{TenantID: tenantID, DestinationType: "extension", Destination: v, Enabled: true})
	}
	return rows, nil
}

// savePageGroup writes group and, if the body carried a member list,
// replaces its members (saves used to drop or duplicate them). off: what a
// new group turns off, see turnedOff.
func (h *Handler) savePageGroup(group *models.PageGroup, in pageMembersInput, create bool, off map[string]interface{}) error {
	var rows []models.PageGroupDestination
	if in.Destinations != nil {
		var err error
		if rows, err = pageGroupDestinations(in, group.TenantID); err != nil {
			return inputError(err.Error())
		}
	}
	group.Destinations = nil
	return h.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		if create {
			err = createWithOff(tx.Omit("Destinations"), group, off)
		} else {
			err = tx.Omit("Destinations").Save(group).Error
		}
		if err != nil || in.Destinations == nil {
			return err
		}
		if err := tx.Unscoped().Where("page_group_id = ?", group.ID).Delete(&models.PageGroupDestination{}).Error; err != nil {
			return err
		}
		for i := range rows {
			rows[i].PageGroupID = group.ID
		}
		if len(rows) > 0 {
			return tx.Create(&rows).Error
		}
		return nil
	})
}

var pageNumberRE = regexp.MustCompile(`^[0-9*#]+$`)

// cleanPageGroup trims a group's name and number and says what is wrong
// with them.
func cleanPageGroup(g *models.PageGroup) string {
	g.Name, g.Extension = strings.TrimSpace(g.Name), strings.TrimSpace(g.Extension)
	if g.Name == "" {
		return "Enter a name"
	}
	if !pageNumberRE.MatchString(g.Extension) {
		return "The number to dial can have digits, * and # only"
	}
	return ""
}

func (h *Handler) CreatePageGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var group models.PageGroup
	if err := c.BodyParser(&group); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	var members pageMembersInput
	_ = c.BodyParser(&members)

	group.ID = 0
	group.TenantID = tenantID
	if msg := cleanPageGroup(&group); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	off := turnedOff(c.Body(), map[string]bool{"enabled": group.Enabled, "check_busy": group.CheckBusy,
		"is_moderator": group.IsModerator, "end_conf_on_leave": group.EndConfOnLeave})
	if resp, blocked := rejectNumberConflict(c, h.DB, tenantID, models.LiteralCandidate(models.NumberKindPageGroup, 0, group.Extension)); blocked {
		return resp
	}

	if err := h.savePageGroup(&group, members, true, off); err != nil {
		return h.pageGroupError(c, err)
	}
	h.DB.Preload("Destinations").First(&group, group.ID)
	h.reloadXML()
	return c.Status(http.StatusCreated).JSON(group)
}

// pageGroupError answers a failed save: 400 for bad input, else 500.
func (h *Handler) pageGroupError(c *fiber.Ctx, err error) error {
	var ie inputError
	if errors.As(err, &ie) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Members: " + err.Error()})
	}
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
}

func (h *Handler) GetPageGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var group models.PageGroup
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Destinations").First(&group).Error; err != nil {
		h.logWarn("PAGING", "GetPageGroup: Page group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Page group not found"})
	}

	return c.JSON(group)
}

func (h *Handler) UpdatePageGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var group models.PageGroup
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
		h.logWarn("PAGING", "UpdatePageGroup: Page group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Page group not found"})
	}

	beforeExt, wasEnabled := group.Extension, group.Enabled
	if err := bindRecord(c, &group); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	group.TenantID = tenantID
	if msg := cleanPageGroup(&group); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if resp, blocked := h.rejectChangedNumbers(c, tenantID, models.NumberKindPageGroup, group.ID,
		[]string{beforeExt}, []string{group.Extension}, wasEnabled, group.Enabled); blocked {
		return resp
	}
	var members pageMembersInput
	_ = c.BodyParser(&members)
	if err := h.savePageGroup(&group, members, false, nil); err != nil {
		return h.pageGroupError(c, err)
	}
	h.DB.Preload("Destinations").First(&group, group.ID)
	h.reloadXML()
	return c.JSON(group)
}

func (h *Handler) DeletePageGroup(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var group models.PageGroup
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
		h.logWarn("PAGING", "DeletePageGroup: Page group not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Page group not found"})
	}

	h.DB.Where("page_group_id = ?", group.ID).Delete(&models.PageGroupDestination{})
	h.DB.Delete(&group)
	h.reloadXML()
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Provisioning Templates
// =====================

func (h *Handler) ListProvisioningTemplates(c *fiber.Ctx) error {
	var templates []models.ProvisioningTemplate

	// System templates (tenant_id is null) + tenant-specific
	tenantID := middleware.GetTenantID(c)
	h.DB.Where("tenant_id IS NULL OR tenant_id = ?", tenantID).Order("vendor, priority").Find(&templates)

	return c.JSON(templates)
}

func (h *Handler) CreateProvisioningTemplate(c *fiber.Ctx) error {
	var tmpl models.ProvisioningTemplate
	if err := c.BodyParser(&tmpl); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// System admin can create system templates (nil tenant_id)
	claims := middleware.GetClaims(c)
	if claims != nil && claims.Role != "system_admin" {
		tenantID := middleware.GetTenantID(c)
		tmpl.TenantID = &tenantID
	}

	if err := h.DB.Create(&tmpl).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(tmpl)
}

func (h *Handler) GetProvisioningTemplate(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	tenantID := middleware.GetTenantID(c)

	var tmpl models.ProvisioningTemplate
	if err := h.DB.Where("id = ? AND (tenant_id IS NULL OR tenant_id = ?)", id, tenantID).
		First(&tmpl).Error; err != nil {
		h.logWarn("PAGING", "GetProvisioningTemplate: Template not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	return c.JSON(tmpl)
}

func (h *Handler) UpdateProvisioningTemplate(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	tenantID := middleware.GetTenantID(c)

	// System templates (tenant_id IS NULL) are shared by every tenant's
	// phones, so only the tenant's own templates can be edited here.
	var tmpl models.ProvisioningTemplate
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		First(&tmpl).Error; err != nil {
		h.logWarn("PAGING", "UpdateProvisioningTemplate: Template not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	if err := bindRecord(c, &tmpl); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	h.DB.Save(&tmpl)
	return c.JSON(tmpl)
}

func (h *Handler) DeleteProvisioningTemplate(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	tenantID := middleware.GetTenantID(c)

	var tmpl models.ProvisioningTemplate
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&tmpl).Error; err != nil {
		h.logWarn("PAGING", "DeleteProvisioningTemplate: Template not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Template not found"})
	}

	h.DB.Delete(&tmpl)
	c.Status(http.StatusNoContent)
	return nil
}

// =====================
// Device Call Control
// =====================

var transferDestRe = regexp.MustCompile(`^[0-9A-Za-z*#+_.\-]{1,32}$`)

// callerDevice is a desk phone and the extension on its first line, the
// one its calls are placed and controlled through.
type callerDevice struct {
	ID          uint
	ExtensionID uint
	Extension   string
	Domain      string
}

// lookupDeviceRef finds a device in the tenant by id or by MAC address (in
// any common format), for routes that take either.
func lookupDeviceRef(db *gorm.DB, tenantID uint, ref string) (*models.Device, error) {
	var d models.Device
	q := db.Where("tenant_id = ?", tenantID)
	if mac := strings.ToLower(models.NormalizeMAC(ref)); macRe.MatchString(mac) {
		q = q.Where("mac = ?", mac)
	} else if id, err := strconv.ParseUint(ref, 10, 64); err == nil {
		q = q.Where("id = ?", id)
	} else {
		return nil, gorm.ErrRecordNotFound
	}
	if err := q.First(&d).Error; err != nil {
		return nil, err
	}
	return &d, nil
}

var macRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

// deviceForCaller loads a desk phone in the tenant by id or MAC, with the
// extension on its first line. A plain user may only use a phone with one
// of its lines on their own extension.
func (h *Handler) deviceForCaller(c *fiber.Ctx, tenantID uint, ref string) (*callerDevice, error) {
	d, err := lookupDeviceRef(h.DB, tenantID, ref)
	if err != nil {
		return nil, err
	}
	var lines []models.DeviceLine
	h.DB.Where("device_id = ? AND extension_id IS NOT NULL AND (line_type = '' OR line_type = ? OR line_type = ?)", d.ID, "line", "shared").
		Order("line_number ASC").Find(&lines)
	if middleware.GetRole(c) == models.RoleUser {
		own := h.callerExtensionID(c, tenantID)
		mine := false
		for _, l := range lines {
			if own != 0 && *l.ExtensionID == own {
				mine = true
			}
		}
		if !mine {
			return nil, fmt.Errorf("device not found")
		}
	}
	out := &callerDevice{ID: d.ID}
	var tenant models.Tenant
	if h.DB.Select("domain").First(&tenant, tenantID).Error == nil {
		out.Domain = tenant.Domain
	}
	if len(lines) > 0 {
		var ext models.Extension
		if h.DB.Select("id", "extension").Where("id = ? AND tenant_id = ?", *lines[0].ExtensionID, tenantID).First(&ext).Error == nil {
			out.ExtensionID, out.Extension = ext.ID, ext.Extension
		}
	}
	return out, nil
}

// deviceCall finds the phone and the call on its extension, answering
// the request itself when either is missing (handled is then true).
func (h *Handler) deviceCall(c *fiber.Ctx, where string) (dev *callerDevice, uuid string, handled bool, err error) {
	tenantID := middleware.GetTenantID(c)
	dev, e := h.deviceForCaller(c, tenantID, c.Params("mac"))
	if e != nil {
		return nil, "", true, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}
	uuid, _, e = h.getDeviceActiveCallUUID(dev)
	if errors.Is(e, errPhoneSystemOffline) {
		return dev, "", true, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The phone system isn't connected"})
	}
	if e != nil {
		h.logWarn("PAGING", where+": No active call found", h.reqFields(c, nil))
		return dev, "", true, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No active call found"})
	}
	return dev, uuid, false, nil
}

func (h *Handler) DeviceHangup(c *fiber.Ctx) error {
	_, deviceCallUUID, handled, err := h.deviceCall(c, "DeviceHangup")
	if handled {
		return err
	}
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		h.ESLManager.API(fmt.Sprintf("uuid_kill %s", deviceCallUUID))
	}
	return c.JSON(fiber.Map{
		"message":   "Hangup command sent",
		"call_uuid": deviceCallUUID,
	})
}

// DeviceTransfer sends whoever the phone is talking to on to another number
// and ends the phone's own call, like its transfer key. Asking the number
// first needs the person at the phone: they do that with its own keys or the
// tenant's code for it.
func (h *Handler) DeviceTransfer(c *fiber.Ctx) error {
	var req struct {
		Destination string `json:"destination"`
		Type        string `json:"type"` // "blind", the default
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if req.Type != "" && req.Type != "blind" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Only blind transfers can be made for a phone"})
	}

	// The destination is one token in the tenant's own context: it used to
	// go into "uuid_transfer ... XML default" unchecked, so extra words could
	// pick another tenant's context.
	if !transferDestRe.MatchString(req.Destination) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid destination"})
	}
	device, deviceCallUUID, handled, err := h.deviceCall(c, "DeviceTransfer")
	if handled {
		return err
	}
	var ext models.Extension
	if err := h.DB.Where("id = ? AND tenant_id = ?", device.ExtensionID, middleware.GetTenantID(c)).First(&ext).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}
	perms := models.EffectivePermissionsOf(h.DB, &ext)
	if err := esl.TransferOther(h.ESLManager, deviceCallUUID, req.Destination, device.Domain, perms, ext.Extension); err != nil {
		if errors.Is(err, esl.ErrNoOtherParty) {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The phone isn't talking to anyone"})
		}
		h.logWarn("PAGING", "DeviceTransfer: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "The call couldn't be transferred"})
	}
	return c.JSON(fiber.Map{
		"message":     "Call transferred",
		"call_uuid":   deviceCallUUID,
		"destination": req.Destination,
	})
}

func (h *Handler) DeviceHold(c *fiber.Ctx) error {
	var req struct {
		Hold bool `json:"hold"`
	}
	c.BodyParser(&req)
	_, deviceCallUUID, handled, err := h.deviceCall(c, "DeviceHold")
	if handled {
		return err
	}
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		if req.Hold {
			h.ESLManager.API(fmt.Sprintf("uuid_hold %s", deviceCallUUID))
		} else {
			h.ESLManager.API(fmt.Sprintf("uuid_hold off %s", deviceCallUUID))
		}
	}
	return c.JSON(fiber.Map{
		"message":   "Hold command sent",
		"call_uuid": deviceCallUUID,
		"hold":      req.Hold,
	})
}

func (h *Handler) DeviceDial(c *fiber.Ctx) error {
	var req struct {
		Number string `json:"number"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if !dialNumberRe.MatchString(req.Number) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number"})
	}
	device, err := h.deviceForCaller(c, middleware.GetTenantID(c), c.Params("mac"))
	if err != nil || device.Extension == "" {
		h.logWarn("PAGING", "DeviceDial: Device not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	// The call runs through the tenant's dialplan, so outbound routes and
	// toll restrictions apply (it used to bridge straight to sofia/external).
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		h.ESLManager.Client.BgAPI(fmt.Sprintf("originate {origination_caller_id_number=%s}user/%s@%s %s XML %s",
			device.Extension, device.Extension, device.Domain, req.Number, device.Domain))
	}
	return c.JSON(fiber.Map{
		"message": "Dial command sent",
		"from":    device.Extension,
		"to":      req.Number,
	})
}

func (h *Handler) DeviceCallStatus(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	device, err := h.deviceForCaller(c, tenantID, c.Params("mac"))
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}
	deviceCallUUID, callState, err := h.getDeviceActiveCallUUID(device)
	if err != nil {
		return c.JSON(fiber.Map{"active": false})
	}

	// Get call details from ESL if available
	var direction, callerID, destination string
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		direction, _ = h.ESLManager.API(fmt.Sprintf("uuid_getvar %s direction", deviceCallUUID))
		callerID, _ = h.ESLManager.API(fmt.Sprintf("uuid_getvar %s caller_id_number", deviceCallUUID))
		destination, _ = h.ESLManager.API(fmt.Sprintf("uuid_getvar %s destination_number", deviceCallUUID))
	}
	return c.JSON(fiber.Map{
		"active":      true,
		"call_uuid":   deviceCallUUID,
		"direction":   strings.TrimSpace(direction),
		"caller_id":   strings.TrimSpace(callerID),
		"destination": strings.TrimSpace(destination),
		"call_state":  callState,
	})
}

// errPhoneSystemOffline is returned when there's no FreeSWITCH to ask.
var errPhoneSystemOffline = errors.New("the phone system isn't connected")

// getDeviceActiveCallUUID is the phone's own leg of the call on its
// extension, as FreeSWITCH has it now.
func (h *Handler) getDeviceActiveCallUUID(dev *callerDevice) (leg, state string, err error) {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return "", "", errPhoneSystemOffline
	}
	out, err := h.ESLManager.API("show channels as json")
	if err != nil {
		return "", "", err
	}
	leg, state = esl.ExtensionLeg(out, dev.Extension, dev.Domain)
	if leg == "" {
		return "", "", errors.New("no active call")
	}
	return leg, state, nil
}
