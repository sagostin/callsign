package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/certs"
	"crypto/subtle"
	"fmt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// ==================
// Device Handlers
// ==================

// ListDevices returns all devices for the current tenant
func (h *Handler) ListDevices(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var devices []models.Device
	query := h.DB.Where("tenant_id = ?", tenantID).
		Preload("User").
		Preload("Template").
		Preload("Lines").
		Preload("Lines.Extension")

	// Optional filters
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if deviceType := c.Query("type"); deviceType != "" {
		query = query.Where("device_type = ?", deviceType)
	}
	if manufacturer := c.Query("manufacturer"); manufacturer != "" {
		query = query.Where("manufacturer = ?", manufacturer)
	}
	// Devices with a line for an extension, or with no extension lines at all.
	if extID := c.Query("extension_id"); extID != "" {
		query = query.Where("id IN (?)", h.DB.Model(&models.DeviceLine{}).Select("device_id").Where("extension_id = ?", extID))
	}
	if c.Query("unassigned") == "true" {
		query = query.Where("id NOT IN (?)", h.DB.Model(&models.DeviceLine{}).Select("device_id").Where("extension_id IS NOT NULL"))
	}
	if userID := c.Query("user_id"); userID != "" {
		if userID == "unassigned" {
			query = query.Where("user_id IS NULL")
		} else {
			query = query.Where("user_id = ?", userID)
		}
	}

	query.Order("created_at DESC").Find(&devices)

	return c.JSON(fiber.Map{"data": devices})
}

// deviceInput is what a tenant admin may set on a device. The model's
// associations (user, template, profile, lines' extensions) are left out
// on purpose: parsed into models.Device, gorm would save them as rows.
type deviceInput struct {
	MAC               string            `json:"mac"`
	Name              string            `json:"name"`
	DeviceType        models.DeviceType `json:"device_type"`
	Manufacturer      string            `json:"manufacturer"`
	Model             string            `json:"model"`
	TemplateID        *uint             `json:"template_id"`
	ProfileID         *uint             `json:"profile_id"`
	UserID            *uint             `json:"user_id"`
	LocationID        *uint             `json:"location_id"`
	SIPServer         string            `json:"sip_server"`
	SIPProxy          string            `json:"sip_proxy"`
	SIPTransport      string            `json:"sip_transport"`
	SIPPort           int               `json:"sip_port"`
	EarlyMedia        bool              `json:"early_media"`
	SupportedCodecs   string            `json:"supported_codecs"`
	T38Enabled        bool              `json:"t38_enabled"`
	EncryptionEnabled bool              `json:"encryption_enabled"`
	HotDesking        bool              `json:"hot_desking"`
	Ports             int               `json:"ports"`
	ConfigAdditions   string            `json:"config_additions"`
	PortAdditions     string            `json:"port_additions"`
	Enabled           *bool             `json:"enabled"`
	ProvisionToken    string            `json:"provision_token"`
	Lines             []deviceLineInput `json:"lines"`
}

// deviceLineInput is the editable part of a device line.
type deviceLineInput struct {
	LineNumber   int    `json:"line_number"`
	ExtensionID  *uint  `json:"extension_id"`
	Label        string `json:"label"`
	UserID       string `json:"user_id_override"`
	AuthUser     string `json:"auth_user_override"`
	LineType     string `json:"line_type"`
	BLFExtension string `json:"blf_extension"`
	SpeedDial    string `json:"speed_dial"`
	HotDesk      bool   `json:"hot_desk"`
	Enabled      *bool  `json:"enabled"`

	ConfigAdditions string `json:"config_additions"`
}

// linesProblem says what is wrong with a device's lines, or "". ports is how
// many a gateway has, 0 for a phone.
func linesProblem(lines []deviceLineInput, ports int) string {
	what := "Line"
	if ports > 0 {
		what = "Port"
	}
	seen := map[int]bool{}
	for i, in := range lines {
		l := in.line(0, i+1)
		switch {
		case l.LineNumber < 1:
			return fmt.Sprintf("%s numbers start at 1", what)
		case ports > 0 && l.LineNumber > ports:
			return fmt.Sprintf("Port %d doesn't exist: the gateway has %d", l.LineNumber, ports)
		case ports > 0 && (l.LineType == "blf" || l.LineType == "speed_dial"):
			return "A gateway's ports have no keys, only extensions"
		case seen[l.LineNumber]:
			return fmt.Sprintf("%s %d is there twice", what, l.LineNumber)
		}
		seen[l.LineNumber] = true
		if err := models.CheckConfigAdditions(in.ConfigAdditions, true); err != nil {
			return fmt.Sprintf("%s %d's settings: %s", what, l.LineNumber, err)
		}
	}
	return ""
}

// additionsProblem says what is wrong with the settings a device or profile
// adds, or "".
func additionsProblem(whole, each string) string {
	if err := models.CheckConfigAdditions(whole, false); err != nil {
		return "Extra settings: " + err.Error()
	}
	if err := models.CheckConfigAdditions(each, true); err != nil {
		return "Extra settings for each port: " + err.Error()
	}
	return ""
}

func (in deviceLineInput) line(deviceID uint, n int) models.DeviceLine {
	l := models.DeviceLine{
		DeviceID:     deviceID,
		LineNumber:   in.LineNumber,
		ExtensionID:  in.ExtensionID,
		Label:        in.Label,
		UserID:       in.UserID,
		AuthUser:     in.AuthUser,
		LineType:     in.LineType,
		BLFExtension: in.BLFExtension,
		SpeedDial:    in.SpeedDial,
		HotDesk:      in.HotDesk,
		Enabled:      in.Enabled == nil || *in.Enabled,

		ConfigAdditions: in.ConfigAdditions,
	}
	if l.LineNumber == 0 {
		l.LineNumber = n
	}
	return l
}

// saveDeviceLines writes lines as rows of their own, never their
// associations (a nested "extension" would otherwise be saved too).
func saveDeviceLines(tx *gorm.DB, deviceID uint, lines []deviceLineInput) error {
	for i, in := range lines {
		l := in.line(deviceID, i+1)
		if err := tx.Omit(clause.Associations).Create(&l).Error; err != nil {
			return err
		}
		if !l.Enabled { // gorm writes the column default for a false bool
			if err := tx.Model(&l).Update("enabled", false).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// lineExtensionIDs lists the extensions lines point at.
func lineExtensionIDs(lines []deviceLineInput) []uint {
	var ids []uint
	for _, l := range lines {
		if l.ExtensionID != nil {
			ids = append(ids, *l.ExtensionID)
		}
	}
	return ids
}

// ownExtensions reports whether every id is one of the tenant's extensions:
// provisioning hands a line's extension SIP password to the device.
func (h *Handler) ownExtensions(tenantID uint, ids []uint) bool {
	if len(ids) == 0 {
		return true
	}
	uniq := map[uint]bool{}
	for _, id := range ids {
		uniq[id] = true
	}
	var n int64
	h.DB.Model(&models.Extension{}).Where("id IN ? AND tenant_id = ?", ids, tenantID).Distinct("id").Count(&n)
	return int(n) == len(uniq)
}

// tenantRow reports whether model has a row with this id in the tenant
// (or, with orSystem, one with no tenant: a system row, read-only to the
// tenant but usable).
func (h *Handler) tenantRow(model interface{}, id *uint, tenantID uint, orSystem bool) bool {
	if id == nil {
		return true
	}
	q := h.DB.Model(model).Where("id = ?", *id)
	if orSystem {
		q = q.Where("tenant_id = ? OR tenant_id IS NULL", tenantID)
	} else {
		q = q.Where("tenant_id = ?", tenantID)
	}
	var n int64
	q.Count(&n)
	return n > 0
}

// checkDeviceRefs checks a device's foreign ids belong to the tenant; it
// returns what is wrong, or "".
func (h *Handler) checkDeviceRefs(tenantID uint, in *deviceInput) string {
	switch {
	case !h.tenantRow(&models.DeviceTemplate{}, in.TemplateID, tenantID, true):
		return "Template not found"
	case !h.tenantRow(&models.DeviceProfile{}, in.ProfileID, tenantID, false):
		return "Profile not found"
	case !h.tenantRow(&models.User{}, in.UserID, tenantID, false):
		return "User not found"
	case !h.tenantRow(&models.Location{}, in.LocationID, tenantID, false):
		return "Location not found"
	case !h.ownExtensions(tenantID, lineExtensionIDs(in.Lines)):
		return "A line points at an extension that doesn't exist"
	case in.Ports < 0 || in.Ports > models.MaxDevicePorts:
		return fmt.Sprintf("A gateway can have 1 to %d ports", models.MaxDevicePorts)
	}
	return additionsProblem(in.ConfigAdditions, in.PortAdditions)
}

// CreateDevice creates a new device
func (h *Handler) CreateDevice(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var in deviceInput
	if err := c.BodyParser(&in); err != nil {
		h.logWarn("DEVICE", "CreateDevice: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// Normalize MAC address
	mac := strings.ToLower(models.NormalizeMAC(in.MAC))
	if mac == "" {
		h.logWarn("DEVICE", "CreateDevice: MAC address is required", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "MAC address is required"})
	}

	msg := h.checkDeviceRefs(tenantID, &in)
	if msg == "" {
		msg = linesProblem(in.Lines, in.Ports)
	}
	if msg != "" {
		h.logWarn("DEVICE", "CreateDevice: "+msg, h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	// Check for duplicate MAC
	var existing models.Device
	if err := h.DB.Where("mac = ?", mac).First(&existing).Error; err == nil {
		h.logWarn("DEVICE", "CreateDevice: Device with this MAC address already exists", h.reqFields(c, nil))
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Device with this MAC address already exists"})
	}

	if resp, blocked := enforceLimit(c, h.DB, tenantID, models.LimitDevices, 1); blocked {
		return resp
	}

	device := models.Device{
		TenantID:          tenantID,
		MAC:               mac,
		Name:              in.Name,
		DeviceType:        in.DeviceType,
		Manufacturer:      in.Manufacturer,
		Model:             in.Model,
		TemplateID:        in.TemplateID,
		ProfileID:         in.ProfileID,
		UserID:            in.UserID,
		LocationID:        in.LocationID,
		SIPServer:         in.SIPServer,
		SIPProxy:          in.SIPProxy,
		SIPTransport:      in.SIPTransport,
		SIPPort:           in.SIPPort,
		EarlyMedia:        in.EarlyMedia,
		SupportedCodecs:   in.SupportedCodecs,
		T38Enabled:        in.T38Enabled,
		EncryptionEnabled: in.EncryptionEnabled,
		HotDesking:        in.HotDesking && in.Ports == 0,
		Ports:             in.Ports,
		ConfigAdditions:   in.ConfigAdditions,
		PortAdditions:     in.PortAdditions,
		Enabled:           in.Enabled == nil || *in.Enabled,
		ProvisionToken:    in.ProvisionToken,
	}

	// Set default device type
	if device.DeviceType == "" {
		if device.Manufacturer != "" {
			device.DeviceType = models.DeviceTypeProvisioned
		} else {
			device.DeviceType = models.DeviceTypeGenericSIP
		}
	}

	lines := in.Lines
	if len(lines) == 0 && in.Ports == 0 {
		// A default, unassigned Line 1.
		lines = []deviceLineInput{{LineNumber: 1}}
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(&device).Error; err != nil {
			return err
		}
		if !device.Enabled { // gorm writes the column default for a false bool
			if err := tx.Model(&device).Update("enabled", false).Error; err != nil {
				return err
			}
		}
		return saveDeviceLines(tx, device.ID, lines)
	})
	if err != nil {
		h.logError("DEVICE", "CreateDevice: Failed to create device", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create device"})
	}
	if ids := lineExtensionIDs(lines); len(ids) > 0 {
		h.flushDirectoryUsers(h.tenantDomain(tenantID), models.DeviceExtensionNumbers(h.DB, ids))
	}

	h.DB.Preload("Lines").Preload("Lines.Extension").First(&device, device.ID)
	return c.JSON(fiber.Map{"data": device, "message": "Device created"})
}

// GetDevice returns a single device by ID or MAC
func (h *Handler) GetDevice(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	idOrMac := c.Params("id")

	// By id or by MAC (the old chained query carried the failed id
	// condition into the MAC lookup, so a MAC never matched).
	found, err := lookupDeviceRef(h.DB, tenantID, idOrMac)
	var device models.Device
	if err == nil {
		err = h.DB.Preload("User").Preload("Template").Preload("Lines").Preload("Lines.Extension").
			First(&device, found.ID).Error
	}
	if err != nil {
		h.logWarn("DEVICE", "GetDevice: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	// Return device data with ProvisionToken exposed
	return c.JSON(fiber.Map{
		"data": fiber.Map{
			"id":                  device.ID,
			"uuid":                device.UUID,
			"created_at":          device.CreatedAt,
			"updated_at":          device.UpdatedAt,
			"tenant_id":           device.TenantID,
			"mac":                 device.MAC,
			"name":                device.Name,
			"device_type":         device.DeviceType,
			"manufacturer":        device.Manufacturer,
			"model":               device.Model,
			"template_id":         device.TemplateID,
			"template":            device.Template,
			"profile_id":          device.ProfileID,
			"profile":             device.Profile,
			"user_id":             device.UserID,
			"user":                device.User,
			"lines":               device.Lines,
			"registration_prefix": device.RegistrationPrefix,
			"registration_user":   device.RegistrationUser,
			"sip_server":          device.SIPServer,
			"sip_proxy":           device.SIPProxy,
			"sip_transport":       device.SIPTransport,
			"sip_port":            device.SIPPort,
			"provision_url":       device.ProvisionURL,
			"provision_token":     device.ProvisionToken, // Exposed for admin
			"last_provision":      device.LastProvision,
			"provision_count":     device.ProvisionCount,
			"status":              device.Status,
			"registered":          device.Registered,
			"registration_ip":     device.RegistrationIP,
			"user_agent":          device.UserAgent,
			"last_seen":           device.LastSeen,
			"location_id":         device.LocationID,
			"enabled":             device.Enabled,
			// The edit form saves these back; leaving them out reset them.
			"early_media":        device.EarlyMedia,
			"supported_codecs":   device.SupportedCodecs,
			"t38_enabled":        device.T38Enabled,
			"encryption_enabled": device.EncryptionEnabled,
			"hot_desking":        device.HotDesking,
			"ports":              device.Ports,
			"config_additions":   device.ConfigAdditions,
			"port_additions":     device.PortAdditions,
		},
	})
}

// UpdateDevice updates a device
func (h *Handler) UpdateDevice(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var device models.Device
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&device).Error; err != nil {
		h.logWarn("DEVICE", "UpdateDevice: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	var input deviceInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "UpdateDevice: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	// Lines are saved by PUT /devices/:id/lines, not here.
	input.Lines = nil
	if msg := h.checkDeviceRefs(tenantID, &input); msg != "" {
		h.logWarn("DEVICE", "UpdateDevice: "+msg, h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	// Only the fields the request names: one that leaves out, say, the
	// location used to clear it.
	updates := onlyNamed(c.Body(), map[string]interface{}{
		"name":               input.Name,
		"device_type":        input.DeviceType,
		"manufacturer":       input.Manufacturer,
		"model":              input.Model,
		"template_id":        input.TemplateID,
		"profile_id":         input.ProfileID,
		"user_id":            input.UserID,
		"sip_server":         input.SIPServer,
		"sip_proxy":          input.SIPProxy,
		"sip_transport":      input.SIPTransport,
		"sip_port":           input.SIPPort,
		"early_media":        input.EarlyMedia,
		"supported_codecs":   input.SupportedCodecs,
		"t38_enabled":        input.T38Enabled,
		"encryption_enabled": input.EncryptionEnabled,
		"location_id":        input.LocationID,
		"hot_desking":        input.HotDesking,
		"ports":              input.Ports,
		"config_additions":   input.ConfigAdditions,
		"port_additions":     input.PortAdditions,
	})
	if _, named := updates["ports"]; !named {
		input.Ports = device.Ports
	}
	if input.Ports > 0 {
		updates["hot_desking"] = false // it moves every line along
		if input.Ports != device.Ports {
			var odd models.DeviceLine
			if h.DB.Where("device_id = ? AND (line_number > ? OR line_type IN ? OR hot_desk = ?)", device.ID, input.Ports, []string{"blf", "speed_dial"}, true).
				Order("line_number DESC").Limit(1).Find(&odd).RowsAffected > 0 {
				msg := fmt.Sprintf("Port %d is in use: take its extension off first", odd.LineNumber)
				if odd.LineNumber <= input.Ports {
					msg = "Remove its keys and hot desk login first: a gateway's ports have only extensions"
				}
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
			}
		}
	}
	// The SIP ones are saved by field: gorm names their columns s_ip_*, and
	// "sip_port" made every save fail.
	for col, field := range map[string]string{"sip_server": "SIPServer", "sip_proxy": "SIPProxy", "sip_transport": "SIPTransport", "sip_port": "SIPPort"} {
		if v, ok := updates[col]; ok {
			delete(updates, col)
			updates[field] = v
		}
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
	}

	// Only update token if provided and non-empty (allow generation)
	if input.ProvisionToken != "" {
		updates["provision_token"] = input.ProvisionToken
	}

	if err := h.DB.Model(&device).Updates(updates).Error; err != nil {
		h.logError("DEVICE", "UpdateDevice: "+err.Error(), h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the device"})
	}

	// Reload with associations
	h.DB.Preload("User").Preload("Template").Preload("Lines").Preload("Lines.Extension").First(&device)

	return c.JSON(fiber.Map{"data": device, "message": "Device updated"})
}

// DeleteDevice deletes a device and its lines. The device is found within
// the tenant first: its id alone says nothing about whose it is.
func (h *Handler) DeleteDevice(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var device models.Device
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&device).Error; err != nil {
		h.logWarn("DEVICE", "DeleteDevice: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("device_id = ?", device.ID).Delete(&models.DeviceLine{}).Error; err != nil {
			return err
		}
		return tx.Delete(&device).Error
	})
	if err != nil {
		h.logError("DEVICE", "DeleteDevice: delete failed", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete device"})
	}

	return c.JSON(fiber.Map{"message": "Device deleted"})
}

// AssignDeviceToUser assigns a device to a user
func (h *Handler) AssignDeviceToUser(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var input struct {
		UserID *uint `json:"user_id"`
	}
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "AssignDeviceToUser: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if !h.tenantRow(&models.User{}, input.UserID, tenantID, false) {
		h.logWarn("DEVICE", "AssignDeviceToUser: User not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "User not found"})
	}

	result := h.DB.Model(&models.Device{}).
		Where("id = ? AND tenant_id = ?", id, tenantID).
		Update("user_id", input.UserID)

	if result.RowsAffected == 0 {
		h.logWarn("DEVICE", "AssignDeviceToUser: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	return c.JSON(fiber.Map{"message": "Device assigned to user"})
}

// ==================
// Device Line Handlers
// ==================

// UpdateDeviceLines updates lines for a device
func (h *Handler) UpdateDeviceLines(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	deviceID := c.Params("id")

	// Verify device belongs to tenant
	var device models.Device
	if err := h.DB.Where("id = ? AND tenant_id = ?", deviceID, tenantID).First(&device).Error; err != nil {
		h.logWarn("DEVICE", "UpdateDeviceLines: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	var input []deviceLineInput
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "UpdateDeviceLines: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	extIDs := lineExtensionIDs(input)
	if !h.ownExtensions(tenantID, extIDs) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "A line points at an extension that doesn't exist"})
	}

	if msg := linesProblem(input, device.Ports); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	// Extensions whose endpoint set changes: the old lines' and the new ones'.
	var oldExtIDs []uint
	h.DB.Model(&models.DeviceLine{}).Where("device_id = ? AND extension_id IS NOT NULL", device.ID).Pluck("extension_id", &oldExtIDs)

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("device_id = ?", device.ID).Delete(&models.DeviceLine{}).Error; err != nil {
			return err
		}
		return saveDeviceLines(tx, device.ID, input)
	})
	if err != nil {
		h.logError("DEVICE", "UpdateDeviceLines: save failed", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save lines"})
	}
	users := models.DeviceExtensionNumbers(h.DB, append(oldExtIDs, extIDs...))
	h.flushDirectoryUsers(h.tenantDomain(tenantID), append(users, device.RegistrationUser))

	// Reload
	var lines []models.DeviceLine
	h.DB.Where("device_id = ?", device.ID).Order("line_number").Preload("Extension").Find(&lines)

	return c.JSON(fiber.Map{"data": lines, "message": "Device lines updated"})
}

// ==================
// Provisioning Handlers
// ==================

// GetDeviceConfigSecure returns provisioning config with tenant secret verification
// URL: /provision/{tenant_uuid}/{secret}/{mac}.cfg
//
// Every phone carries the tenant's secret in its URL, so the secret alone
// can't keep a reader of that URL from walking MACs to collect SIP
// passwords. Every refusal therefore looks the same (an unknown tenant, a
// wrong secret, an unknown, disabled or mismatched MAC), the reason goes
// only to the log, and an address refused too often is turned away for a
// while.
func (h *Handler) GetDeviceConfigSecure(c *fiber.Ctx) error {
	tenantUUID := c.Params("tenant")
	secret := c.Params("secret")
	mac := c.Params("mac")
	clientIP := c.IP()
	userAgent := c.Get("User-Agent")

	if h.ProvisionLimits != nil {
		if w := h.ProvisionLimits.Wait(clientIP); w > 0 {
			c.Set("Retry-After", fmt.Sprintf("%d", int(w.Seconds())+1))
			c.Status(fiber.StatusTooManyRequests)
			return c.SendString("Too many requests")
		}
	}

	// Remove extension if present (.cfg, .xml, etc.)
	if idx := strings.LastIndex(mac, "."); idx > 0 {
		mac = mac[:idx]
	}
	normalizedMAC := macFromFileName(mac)

	refuse := func(logType, reason, message string, tenant string) error {
		fields := map[string]interface{}{
			"reason":      reason,
			"ip":          clientIP,
			"tenant_uuid": tenantUUID,
			"mac":         mac,
			"user_agent":  userAgent,
		}
		if tenant != "" {
			fields["tenant"] = tenant
		}
		if h.LogManager != nil {
			h.LogManager.Warn(logType, message, fields)
		}
		if h.ProvisionLimits != nil && h.ProvisionLimits.Failed(clientIP) && h.LogManager != nil {
			h.LogManager.Warn("PROVISION_BRUTE_FORCE", "Too many refused provisioning fetches; address turned away for a while", fields)
		}
		c.Status(fiber.StatusNotFound)
		return c.SendString("Not found")
	}

	// Verify tenant exists and secret matches
	var tenant models.Tenant
	if err := h.DB.Where("uuid = ? AND enabled = ?", tenantUUID, true).First(&tenant).Error; err != nil {
		return refuse("PROVISION_BRUTE_FORCE", "invalid_tenant", "Provisioning attempt with invalid tenant UUID", "")
	}

	// Verify secret before anything else about the tenant is told
	if tenant.ProvisioningSecret == "" || subtle.ConstantTimeCompare([]byte(tenant.ProvisioningSecret), []byte(secret)) != 1 {
		return refuse("PROVISION_BRUTE_FORCE", "invalid_secret", "Provisioning attempt with invalid secret", tenant.Domain)
	}

	if !tenant.ProvisioningEnabled {
		return refuse("PROVISION_DENIED", "disabled", "Provisioning disabled for tenant", tenant.Domain)
	}

	// The shared contacts, for the whole company's phones. A phone's own
	// directory (…-directory.xml) isn't kept here; with none, it takes the
	// shared one.
	if book := models.PhonebookFile(c.Params("mac")); book != nil && tenant.PhonebookOnPhones {
		list, err := models.Phonebook(h.DB, tenant.ID, book.Max)
		if err != nil {
			h.logError("DEVICE", "GetDeviceConfigSecure: contacts: "+err.Error(), nil)
			return c.Status(fiber.StatusInternalServerError).SendString("Error")
		}
		c.Set("Content-Type", "text/xml; charset=utf-8")
		return c.Send(book.Write(list))
	}

	// Phones ask for files CallSign doesn't have, besides their own: one
	// for their model (y000000000108.cfg, cfggxp2130.xml) or a boot file.
	// That isn't walking MACs, so it isn't counted.
	if sharedPhoneFile(c.Params("mac")) {
		return c.Status(fiber.StatusNotFound).SendString("Not found")
	}

	// Find device
	var device models.Device
	if err := h.DB.Where("mac = ? AND tenant_id = ?", normalizedMAC, tenant.ID).
		Preload("Template").
		Preload("Profile").
		Preload("Lines").
		Preload("Lines.Extension").
		First(&device).Error; err != nil {
		return refuse("PROVISION_BRUTE_FORCE", "unknown_mac", "Provisioning attempt for an unknown MAC", tenant.Domain)
	}

	if !device.Enabled {
		return refuse("PROVISION_DENIED", "device_disabled", "Provisioning attempt for a disabled device", tenant.Domain)
	}

	// Get template (from device, profile, or default for manufacturer)
	tmpl := h.findDeviceTemplate(&device)

	if tmpl.ID == 0 || tmpl.ConfigTemplate == "" {
		return refuse("PROVISION_DENIED", "no_template", "No template available for this device", tenant.Domain)
	}

	// Verify User-Agent if pattern is set
	if tmpl.UserAgentPattern != "" {
		matched, _ := regexp.MatchString(tmpl.UserAgentPattern, userAgent)
		if !matched {
			return refuse("PROVISION_DENIED", "user_agent_mismatch", "Provisioning User-Agent does not match the template", tenant.Domain)
		}
	}

	// Verify MAC pattern if set
	if tmpl.MACPattern != "" {
		matched, _ := regexp.MatchString(tmpl.MACPattern, normalizedMAC)
		if !matched {
			return refuse("PROVISION_DENIED", "mac_mismatch", "Provisioning MAC does not match the template", tenant.Domain)
		}
	}

	return h.renderDeviceConfig(c, &device, &tmpl, &tenant)
}

// macInFileName finds a MAC inside vendor file names such as
// cfg001565aabbcc (Grandstream), SEP001565AABBCC (Cisco) or spa001565aabbcc.
var macInFileName = regexp.MustCompile(`[0-9a-f]{12}`)

var yealinkModelFile = regexp.MustCompile(`^y[0-9]{12}\.`)

// sharedPhoneFile reports whether a requested name isn't one phone's
// settings: it has no MAC, or it's a model's, a boot file
// or a directory.
func sharedPhoneFile(name string) bool {
	name = strings.ToLower(name)
	mac := macFromFileName(strings.TrimSuffix(name, filepath.Ext(name)))
	return !macInFileName.MatchString(mac) || mac == "000000000000" || strings.HasSuffix(name, "-directory.xml") ||
		yealinkModelFile.MatchString(name) || strings.HasSuffix(name, ".boot")
}

// phoneBaseURL is this server's address for phones: PUBLIC_URL, else the
// address the phone just used.
func (h *Handler) phoneBaseURL(c *fiber.Ctx) string {
	if h.Config != nil && h.Config.PublicURL != "" {
		return h.Config.PublicURL
	}
	return strings.TrimRight(c.BaseURL(), "/")
}

// macFromFileName normalizes the MAC part of a requested config file name.
func macFromFileName(name string) string {
	mac := strings.ToLower(models.NormalizeMAC(name))
	if len(mac) != 12 {
		if m := macInFileName.FindString(mac); m != "" {
			return m
		}
	}
	return mac
}

// findDeviceTemplate picks the template for a device: its own, then its
// profile's, then the best enabled match for its manufacturer/model
// (the tenant's own before system templates, exact model before generic).
// Only the device's tenant's templates and system templates qualify.
func (h *Handler) findDeviceTemplate(device *models.Device) models.DeviceTemplate {
	var tmpl models.DeviceTemplate
	visible := h.DB.Where("tenant_id = ? OR tenant_id IS NULL", device.TenantID)
	if device.TemplateID != nil {
		h.DB.Where(visible).Where("id = ?", *device.TemplateID).First(&tmpl)
	} else if device.Profile != nil && device.Profile.TemplateID != nil {
		h.DB.Where(visible).Where("id = ?", *device.Profile.TemplateID).First(&tmpl)
	} else if device.Manufacturer != "" {
		h.DB.Where(visible).
			Where("LOWER(manufacturer) = LOWER(?) AND (LOWER(model) = LOWER(?) OR model = '' OR model IS NULL) AND enabled = ?",
				device.Manufacturer, device.Model, true).
			Order("CASE WHEN tenant_id IS NULL THEN 1 ELSE 0 END, model DESC, id").
			First(&tmpl)
	}
	return tmpl
}

// provisioningVariables is what a device's template is filled with.
func (h *Handler) provisioningVariables(c *fiber.Ctx, device *models.Device, tmpl *models.DeviceTemplate, tenant *models.Tenant) models.ProvisioningVariables {
	pbx := ""
	if h.Config != nil {
		pbx = certs.Host(h.Config.PublicURL)
	}
	vars := models.BuildProvisioningVariables(device.ConnectingVia(pbx), tmpl, tenant, time.Now())
	base, dir := h.phoneBaseURL(c), "/api/provision/"+tenant.UUID.String()+"/"+tenant.ProvisioningSecret+"/"
	vars.SetPhoneURLs(device, tmpl, base, dir, models.ChooseFirmware(h.DB, device, tmpl))
	if err := vars.SetPhonebook(h.DB, device, tmpl, tenant, base, dir); err != nil {
		h.logError("DEVICE", "provisioningVariables: contacts: "+err.Error(), nil)
	}
	return vars
}

// renderDeviceConfig renders the provisioning template
func (h *Handler) renderDeviceConfig(c *fiber.Ctx, device *models.Device, tmpl *models.DeviceTemplate, tenant *models.Tenant) error {
	vars := h.provisioningVariables(c, device, tmpl, tenant)
	out, _, err := models.RenderDevice(device, tmpl, vars)
	if err != nil {
		h.logError("DEVICE", "renderDeviceConfig: "+err.Error(), map[string]interface{}{"template_id": tmpl.ID})
		c.Status(fiber.StatusInternalServerError)
		return c.SendString("Template error")
	}

	// Set content type based on config type
	switch tmpl.ConfigType {
	case "xml":
		c.Set("Content-Type", "application/xml")
	case "json":
		c.Set("Content-Type", "application/json")
	default:
		c.Set("Content-Type", "text/plain")
	}

	// Update last provision time
	// Remember where the phone fetched its settings from: reboot, resync
	// and status use the address to tell it apart from other registrations
	// on its extension when it doesn't show its MAC.
	h.DB.Model(device).Updates(map[string]interface{}{
		"last_provision":  time.Now(),
		"provision_count": device.ProvisionCount + 1,
		"registration_ip": c.IP(),
		"user_agent":      c.Get("User-Agent"),
	})

	return c.SendString(out)
}

// PreviewDevice shows the settings file a device would be given, saved or
// not, with its passwords left out, and which settings were added to it.
// POST /devices/preview, with what a device is saved with
func (h *Handler) PreviewDevice(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in deviceInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	msg := h.checkDeviceRefs(tenantID, &in)
	if msg == "" {
		msg = linesProblem(in.Lines, in.Ports)
	}
	if msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	const hidden = "••••••••"
	device := models.Device{TenantID: tenantID, MAC: strings.ToLower(models.NormalizeMAC(in.MAC)), Name: in.Name,
		Manufacturer: in.Manufacturer, Model: in.Model, TemplateID: in.TemplateID, ProfileID: in.ProfileID,
		SIPServer: in.SIPServer, SIPProxy: in.SIPProxy, SIPTransport: in.SIPTransport, SIPPort: in.SIPPort,
		Ports: in.Ports, ConfigAdditions: in.ConfigAdditions, PortAdditions: in.PortAdditions}
	if in.ProfileID != nil {
		var p models.DeviceProfile
		if h.DB.Where("id = ? AND tenant_id = ?", *in.ProfileID, tenantID).First(&p).Error == nil {
			device.Profile = &p
		}
	}
	exts := map[uint]*models.Extension{}
	if ids := lineExtensionIDs(in.Lines); len(ids) > 0 {
		var rows []models.Extension
		h.DB.Where("id IN ? AND tenant_id = ?", ids, tenantID).Find(&rows)
		for i := range rows {
			rows[i].Password = hidden
			exts[rows[i].ID] = &rows[i]
		}
	}
	for i, l := range in.Lines {
		line := l.line(0, i+1)
		if line.ExtensionID != nil {
			line.Extension = exts[*line.ExtensionID]
		}
		device.Lines = append(device.Lines, line)
	}
	tmpl := h.findDeviceTemplate(&device)
	if tmpl.ID == 0 || tmpl.ConfigTemplate == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "No template goes with this model, so there is no settings file"})
	}
	var tenant models.Tenant
	if err := h.DB.First(&tenant, tenantID).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	tenant.ProvisioningSecret = hidden
	vars := h.provisioningVariables(c, &device, &tmpl, &tenant)
	out, added, err := models.RenderDevice(&device, &tmpl, vars)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "The settings file can't be made: " + err.Error()})
	}
	if added == nil {
		added = []models.ConfigAddition{}
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"config": out, "template": tmpl.Name, "added": added}})
}

// ReprovisionDevice triggers a re-provision (SIP NOTIFY)
func (h *Handler) ReprovisionDevice(c *fiber.Ctx) error {
	// A check-sync NOTIFY: the phone fetches its settings again.
	return h.signalPhone(c, false)
}

// RebootDevice asks the phone to restart, through its own registration.
func (h *Handler) RebootDevice(c *fiber.Ctx) error {
	return h.signalPhone(c, true)
}

// ==================
// Device Profile Handlers (Tenant)
// ==================

// ListDeviceProfiles returns all device profiles for a tenant
func (h *Handler) ListDeviceProfiles(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var profiles []models.DeviceProfile
	h.DB.Where("tenant_id = ?", tenantID).
		Preload("Template").
		Preload("Firmware").
		Order("name ASC").
		Find(&profiles)

	// Add device counts
	for i := range profiles {
		h.DB.Model(&models.Device{}).Where("profile_id = ?", profiles[i].ID).Count(&profiles[i].DeviceCount)
	}

	return c.JSON(fiber.Map{"data": profiles})
}

// checkProfileRefs checks a profile's template is the tenant's own or a
// system one, and its firmware exists (firmware is shared by all tenants).
func (h *Handler) checkProfileRefs(tenantID uint, templateID, firmwareID *uint) string {
	if !h.tenantRow(&models.DeviceTemplate{}, templateID, tenantID, true) {
		return "Template not found"
	}
	if firmwareID != nil {
		var n int64
		h.DB.Model(&models.Firmware{}).Where("id = ?", *firmwareID).Count(&n)
		if n == 0 {
			return "Firmware not found"
		}
	}
	return ""
}

// profileColumns are the profile's columns the request body names.
func profileColumns(body []byte, in models.DeviceProfile) map[string]interface{} {
	keys, _ := models.DeviceKeysColumn(in.Keys)
	return onlyNamed(body, map[string]interface{}{
		"name":                 in.Name,
		"description":          in.Description,
		"color":                in.Color,
		"manufacturer":         in.Manufacturer,
		"model":                in.Model,
		"template_id":          in.TemplateID,
		"config_overrides":     in.ConfigOverrides,
		"keys":                 keys,
		"config_additions":     in.ConfigAdditions,
		"port_additions":       in.PortAdditions,
		"timezone":             in.Timezone,
		"language":             in.Language,
		"date_format":          in.DateFormat,
		"time_format":          in.TimeFormat,
		"ringtone_url":         in.RingtoneURL,
		"background_url":       in.BackgroundURL,
		"ntp_server":           in.NTPServer,
		"syslog_server":        in.SyslogServer,
		"default_volume":       in.DefaultVolume,
		"vad_enabled":          in.VADEnabled,
		"echo_cancellation":    in.EchoCancellation,
		"early_media":          in.EarlyMedia,
		"supported_codecs":     in.SupportedCodecs,
		"t38_enabled":          in.T38Enabled,
		"encryption_enabled":   in.EncryptionEnabled,
		"directory_enabled":    in.DirectoryEnabled,
		"call_waiting_enabled": in.CallWaitingEnabled,
		"call_record_enabled":  in.CallRecordEnabled,
		"auto_answer_enabled":  in.AutoAnswerEnabled,
		"blf_enabled":          in.BLFEnabled,
		"firmware_id":          in.FirmwareID,
		"is_default":           in.IsDefault,
		"enabled":              in.Enabled,
	})
}

// CreateDeviceProfile creates a new device profile
func (h *Handler) CreateDeviceProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	country := models.TenantCountry(h.DB, tenantID)
	profile := models.DeviceProfile{Timezone: models.TenantZone(h.DB, tenantID),
		DateFormat: country.DateFormat(), TimeFormat: country.TimeFormat()}
	if err := c.BodyParser(&profile); err != nil {
		h.logWarn("DEVICE", "CreateDeviceProfile: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// Only the profile's own columns: nested template/firmware objects
	// would otherwise be saved as rows of their own.
	profile.ID = 0
	profile.TenantID = tenantID
	profile.Tenant = models.Tenant{}
	profile.Template = nil
	profile.Firmware = nil
	if msg := h.checkProfileRefs(tenantID, profile.TemplateID, profile.FirmwareID); msg != "" {
		h.logWarn("DEVICE", "CreateDeviceProfile: "+msg, h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	if strings.TrimSpace(profile.Name) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Give the profile a name"})
	}
	if msg := additionsProblem(profile.ConfigAdditions, profile.PortAdditions); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	keys, err := models.CleanDeviceKeys(profile.Keys)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	profile.Keys = keys
	cols := profileColumns(c.Body(), profile)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(clause.Associations).Create(&profile).Error; err != nil {
			return err
		}
		// Create writes the column default for anything turned off or empty.
		return tx.Model(&profile).Updates(cols).Error
	})
	if err != nil {
		h.logError("DEVICE", "CreateDeviceProfile: Failed to create profile", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create profile"})
	}

	return c.JSON(fiber.Map{"data": profile, "message": "Device profile created"})
}

// GetDeviceProfile returns a single device profile
func (h *Handler) GetDeviceProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var profile models.DeviceProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Template").
		Preload("Firmware").
		First(&profile).Error; err != nil {
		h.logWarn("DEVICE", "GetDeviceProfile: Profile not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}

	return c.JSON(fiber.Map{"data": profile})
}

// UpdateDeviceProfile updates a device profile
func (h *Handler) UpdateDeviceProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	var profile models.DeviceProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&profile).Error; err != nil {
		h.logWarn("DEVICE", "UpdateDeviceProfile: Profile not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}

	var input models.DeviceProfile
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "UpdateDeviceProfile: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if msg := h.checkProfileRefs(tenantID, input.TemplateID, input.FirmwareID); msg != "" {
		h.logWarn("DEVICE", "UpdateDeviceProfile: "+msg, h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}

	if msg := additionsProblem(input.ConfigAdditions, input.PortAdditions); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	keys, err := models.CleanDeviceKeys(input.Keys)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	input.Keys = keys
	updates := profileColumns(c.Body(), input)
	if _, named := updates["name"]; named && strings.TrimSpace(input.Name) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Give the profile a name"})
	}

	if err := h.DB.Model(&profile).Updates(updates).Error; err != nil {
		h.logError("DEVICE", "UpdateDeviceProfile: "+err.Error(), h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the profile"})
	}

	// If setting as default, clear other defaults
	if input.IsDefault {
		h.DB.Model(&models.DeviceProfile{}).
			Where("tenant_id = ? AND id != ?", tenantID, profile.ID).
			Update("is_default", false)
	}

	return c.JSON(fiber.Map{"data": profile, "message": "Device profile updated"})
}

// DeleteDeviceProfile deletes a device profile
func (h *Handler) DeleteDeviceProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id := c.Params("id")

	// Check if any devices are using this profile
	var count int64
	h.DB.Model(&models.Device{}).Where("profile_id = ?", id).Count(&count)
	if count > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Profile is in use by devices", "device_count": count})
	}

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.DeviceProfile{})
	if result.RowsAffected == 0 {
		h.logWarn("DEVICE", "DeleteDeviceProfile: Profile not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
	}

	return c.JSON(fiber.Map{"message": "Device profile deleted"})
}

// AssignDeviceToProfile assigns a device to a profile
func (h *Handler) AssignDeviceToProfile(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	deviceID := c.Params("id")

	var input struct {
		ProfileID *uint `json:"profile_id"`
	}
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "AssignDeviceToProfile: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// Verify profile belongs to tenant (if provided)
	if input.ProfileID != nil {
		var profile models.DeviceProfile
		if err := h.DB.Where("id = ? AND tenant_id = ?", *input.ProfileID, tenantID).First(&profile).Error; err != nil {
			h.logWarn("DEVICE", "AssignDeviceToProfile: Profile not found", h.reqFields(c, nil))
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Profile not found"})
		}
	}

	result := h.DB.Model(&models.Device{}).
		Where("id = ? AND tenant_id = ?", deviceID, tenantID).
		Update("profile_id", input.ProfileID)

	if result.RowsAffected == 0 {
		h.logWarn("DEVICE", "AssignDeviceToProfile: Device not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	return c.JSON(fiber.Map{"message": "Device assigned to profile"})
}

// ==================
// Device Manufacturer Handlers (System Admin)
// ==================

// ListDeviceManufacturers returns all device manufacturers
func (h *Handler) ListDeviceManufacturers(c *fiber.Ctx) error {
	var manufacturers []models.DeviceManufacturer
	h.DB.Where("enabled = ?", true).Order("sort_order ASC, name ASC").Find(&manufacturers)

	// Get template counts per manufacturer
	for i := range manufacturers {
		var count int64
		h.DB.Model(&models.DeviceTemplate{}).
			Where("LOWER(manufacturer) = ?", manufacturers[i].Code).
			Count(&count)
		// We can add this as a computed field in response
		manufacturers[i].SortOrder = int(count) // Reusing SortOrder for count (temporary)
	}

	return c.JSON(fiber.Map{"data": manufacturers})
}

// CreateDeviceManufacturer creates a new manufacturer (system admin only)
func (h *Handler) CreateDeviceManufacturer(c *fiber.Ctx) error {
	var mfg models.DeviceManufacturer
	if err := c.BodyParser(&mfg); err != nil {
		h.logWarn("DEVICE", "CreateDeviceManufacturer: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	// Normalize code to lowercase
	mfg.Code = strings.ToLower(mfg.Code)
	if mfg.Code == "" || mfg.Name == "" {
		h.logWarn("DEVICE", "CreateDeviceManufacturer: Code and name are required", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Code and name are required"})
	}

	// Check for duplicate code
	var existing models.DeviceManufacturer
	if err := h.DB.Where("code = ?", mfg.Code).First(&existing).Error; err == nil {
		h.logWarn("DEVICE", "CreateDeviceManufacturer: Manufacturer code already exists", h.reqFields(c, nil))
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Manufacturer code already exists"})
	}

	if err := h.DB.Create(&mfg).Error; err != nil {
		h.logError("DEVICE", "CreateDeviceManufacturer: Failed to create manufacturer", h.reqFields(c, nil))
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create manufacturer"})
	}

	return c.JSON(fiber.Map{"data": mfg, "message": "Manufacturer created"})
}

// UpdateDeviceManufacturer updates a manufacturer
func (h *Handler) UpdateDeviceManufacturer(c *fiber.Ctx) error {
	id := c.Params("id")

	var mfg models.DeviceManufacturer
	if err := h.DB.Where("id = ?", id).First(&mfg).Error; err != nil {
		h.logWarn("DEVICE", "UpdateDeviceManufacturer: Manufacturer not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Manufacturer not found"})
	}

	var input models.DeviceManufacturer
	if err := c.BodyParser(&input); err != nil {
		h.logWarn("DEVICE", "UpdateDeviceManufacturer: Invalid request body", h.reqFields(c, nil))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	updates := map[string]interface{}{
		"name":               input.Name,
		"description":        input.Description,
		"logo_url":           input.LogoURL,
		"color":              input.Color,
		"user_agent_pattern": input.UserAgentPattern,
		"mac_prefix":         input.MACPrefix,
		"sort_order":         input.SortOrder,
		"is_default":         input.IsDefault,
		"enabled":            input.Enabled,
	}

	// Only update code if changing and not in use
	if input.Code != "" && input.Code != mfg.Code {
		var count int64
		h.DB.Model(&models.DeviceTemplate{}).Where("LOWER(manufacturer) = ?", mfg.Code).Count(&count)
		if count > 0 {
			h.logWarn("DEVICE", "UpdateDeviceManufacturer: Cannot change code while templates exist", h.reqFields(c, nil))
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Cannot change code while templates exist"})
		}
		updates["code"] = strings.ToLower(input.Code)
	}

	h.DB.Model(&mfg).Updates(updates)

	return c.JSON(fiber.Map{"data": mfg, "message": "Manufacturer updated"})
}

// DeleteDeviceManufacturer deletes a manufacturer
func (h *Handler) DeleteDeviceManufacturer(c *fiber.Ctx) error {
	id := c.Params("id")

	// Check if any templates are using this manufacturer
	var mfg models.DeviceManufacturer
	if err := h.DB.Where("id = ?", id).First(&mfg).Error; err != nil {
		h.logWarn("DEVICE", "DeleteDeviceManufacturer: Manufacturer not found", h.reqFields(c, nil))
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Manufacturer not found"})
	}

	var count int64
	h.DB.Model(&models.DeviceTemplate{}).Where("LOWER(manufacturer) = ?", mfg.Code).Count(&count)
	if count > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Manufacturer has templates", "template_count": count})
	}

	h.DB.Delete(&mfg)

	return c.JSON(fiber.Map{"message": "Manufacturer deleted"})
}
