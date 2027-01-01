package handlers

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// liveRegistration is one registration in sofia's table, the one that
// sofia_contact (and so ringing) reads. FreeSWITCH's core "show registrations"
// table can keep rows that sofia has already flushed, so it isn't used here.
type liveRegistration struct {
	User        string `xml:"user"` // user@realm
	Contact     string `xml:"contact"`
	NetworkIP   string `xml:"network-ip"`
	NetworkPort string `xml:"network-port"`
	Agent       string `xml:"agent"`
	CallID      string `xml:"call-id"`
	Status      string `xml:"status"` // Registered(UDP)(unknown) exp(2026-12-30 10:06:57) expsecs(47)
}

var regStatusRe = regexp.MustCompile(`^\w+\((\w+)[^)]*\).*expsecs\((-?\d+)\)`)

var contactTransportRe = regexp.MustCompile(`(?i);transport=(\w+)`)

// status is how it's connected (UDP, TCP, TLS, WS, WSS), and in how many
// seconds it ends unless it's renewed.
func (r *liveRegistration) status() (transport string, expires int, ok bool) {
	m := regStatusRe.FindStringSubmatch(r.Status)
	if m == nil {
		return "", 0, false
	}
	expires, err := strconv.Atoi(m[2])
	transport = m[1]
	// A browser that came through the website's proxy says AUTO here.
	if t := contactTransportRe.FindStringSubmatch(r.Contact); t != nil {
		if t := strings.ToUpper(t[1]); transport == "AUTO" || transport == "WS" && t == "WSS" {
			transport = t
		}
	}
	return transport, expires, err == nil
}

// regGrace is how long after it ended FreeSWITCH may still be clearing a
// registration up.
const regGrace = 120

// liveRegistrations returns the domain's current registrations on the internal
// profile, keyed by registration user. Empty (not an error) when FreeSWITCH
// isn't reachable.
func (h *Handler) liveRegistrations(domain string) map[string][]liveRegistration {
	regs, _ := h.readRegistrations(domain)
	return regs
}

// readRegistrations is liveRegistrations that also reports whether
// FreeSWITCH answered.
func (h *Handler) readRegistrations(domain string) (map[string][]liveRegistration, bool) {
	regs, live := h.allRegistrations(domain)
	for user, rs := range regs {
		// FreeSWITCH only clears up its own host name's: after a rename the
		// old ones stay in the table for good.
		if rs = slices.DeleteFunc(rs, func(r liveRegistration) bool { return r.over(regGrace) }); len(rs) > 0 {
			regs[user] = rs
		} else {
			delete(regs, user)
		}
	}
	return regs, live
}

// over reports a registration that ended more than grace seconds ago.
func (r *liveRegistration) over(grace int) bool {
	_, left, ok := r.status()
	return ok && left < -grace
}

// allRegistrations is readRegistrations with those that ended.
func (h *Handler) allRegistrations(domain string) (map[string][]liveRegistration, bool) {
	out := map[string][]liveRegistration{}
	regs, live := h.everyRegistration()
	for _, r := range regs {
		user, realm, ok := strings.Cut(r.User, "@")
		if ok && strings.EqualFold(realm, domain) {
			out[user] = append(out[user], r)
		}
	}
	return out, live
}

// everyRegistration is every tenant's, with those that ended, and whether
// FreeSWITCH answered.
func (h *Handler) everyRegistration() ([]liveRegistration, bool) {
	return h.registrationsOn("internal")
}

// registrationsOn is everyRegistration for one SIP profile.
func (h *Handler) registrationsOn(profile string) ([]liveRegistration, bool) {
	if !fsConnected(h) {
		return nil, false
	}
	raw, err := fsAPIFunc(h, "sofia xmlstatus profile "+profile+" reg")
	if err != nil {
		return nil, false
	}
	// The status is declared ISO-8859-1; registration users and IPs are ASCII.
	if i := strings.Index(raw, "?>"); i >= 0 && strings.HasPrefix(strings.TrimSpace(raw), "<?xml") {
		raw = raw[i+2:]
	}
	var res struct {
		Regs []liveRegistration `xml:"registrations>registration"`
	}
	if xml.Unmarshal([]byte(raw), &res) != nil {
		return nil, false
	}
	return res.Regs, true
}

// RegisteredFrom lists the addresses phones are signed in from now, and
// whether FreeSWITCH answered.
func (h *Handler) RegisteredFrom() (ips []string, live bool) {
	regs, live := h.everyRegistration()
	for _, r := range regs {
		if !r.over(0) {
			ips = append(ips, r.NetworkIP)
		}
	}
	return ips, live
}

// flushDirectoryUsers drops cached directory entries so FreeSWITCH picks up a
// changed endpoint set on the next call rather than after its cache expires.
func (h *Handler) flushDirectoryUsers(domain string, users []string) {
	h.flushXMLCache()
	if h.ESLManager == nil || !h.ESLManager.IsConnected() || domain == "" {
		return
	}
	for _, u := range users {
		if u == "" {
			continue
		}
		if _, err := h.ESLManager.API(fmt.Sprintf("xml_flush_cache id %s %s", u, domain)); err != nil {
			log.Debugf("xml_flush_cache %s@%s: %v", u, domain, err)
		}
	}
}

func (h *Handler) loadTenantExtension(c *fiber.Ctx) (*models.Extension, error) {
	tenantID := middleware.GetTenantID(c)
	var ext models.Extension
	if err := h.DB.Where("id = ? AND tenant_id = ?", c.Params("ext"), tenantID).First(&ext).Error; err != nil {
		return nil, err
	}
	return &ext, nil
}

type endpointView struct {
	models.Endpoint
	DeviceName  string `json:"device_name,omitempty"`
	MAC         string `json:"mac,omitempty"`
	Model       string `json:"model,omitempty"`
	OtherLines  int    `json:"other_lines"`
	Registered  bool   `json:"registered"`
	NetworkIP   string `json:"network_ip,omitempty"`
	EndpointRaw string `json:"endpoint_type,omitempty"`

	// On a gateway, LineNumber is the port.
	Manufacturer    string `json:"manufacturer,omitempty"`
	Ports           int    `json:"ports,omitempty"`
	ConfigAdditions string `json:"config_additions,omitempty"`
}

// GetExtensionEndpoints lists everything that rings for an extension: phones
// registered as the extension itself, devices with a line for it, and its
// softphones and apps, each with live registration state.
// GET /api/extensions/:id/endpoints
func (h *Handler) GetExtensionEndpoints(c *fiber.Ctx) error {
	ext, err := h.loadTenantExtension(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	domain := h.tenantDomain(ext.TenantID)
	live := h.liveRegistrations(domain)

	endpoints, err := models.ExtensionEndpoints(h.DB, ext)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to list endpoints"})
	}

	// Devices with a line for this extension, including ones that register
	// per line with the extension's own credentials (the usual provisioned
	// case) and so aren't in the endpoint list.
	var lines []models.DeviceLine
	h.DB.Joins("JOIN devices ON devices.id = device_lines.device_id AND devices.deleted_at IS NULL").
		Where("device_lines.extension_id = ? AND devices.tenant_id = ?", ext.ID, ext.TenantID).
		Order("device_lines.device_id, device_lines.line_number").Find(&lines)
	deviceIDs := []uint{}
	for _, l := range lines {
		deviceIDs = append(deviceIDs, l.DeviceID)
	}
	devices := map[uint]models.Device{}
	lineCounts := map[uint]int64{}
	if len(deviceIDs) > 0 {
		var ds []models.Device
		h.DB.Where("id IN ?", deviceIDs).Find(&ds)
		for _, d := range ds {
			devices[d.ID] = d
		}
		type cnt struct {
			DeviceID uint
			N        int64
		}
		var cs []cnt
		h.DB.Model(&models.DeviceLine{}).Select("device_id, count(*) AS n").
			Where("device_id IN ? AND extension_id IS NOT NULL AND extension_id <> ? AND line_type IN ?", deviceIDs, ext.ID, []string{"line", "shared", ""}).
			Group("device_id").Scan(&cs)
		for _, x := range cs {
			lineCounts[x.DeviceID] = x.N
		}
	}

	var deviceViews []endpointView
	claimed := map[string]bool{} // registrations that are a known desk phone
	for _, l := range lines {
		d := devices[l.DeviceID]
		lid, did := l.ID, d.ID
		v := endpointView{
			Endpoint: models.Endpoint{
				RegistrationUser: d.RegistrationUser,
				Kind:             models.EndpointKindDesk,
				Label:            l.Label,
				DeviceID:         &did,
				DeviceLineID:     &lid,
				LineNumber:       l.LineNumber,
			},
			DeviceName: d.Name,
			MAC:        d.MAC,
			Model:      d.Model,
			OtherLines: int(lineCounts[d.ID]),

			Manufacturer:    d.Manufacturer,
			Ports:           d.Ports,
			ConfigAdditions: l.ConfigAdditions,
		}
		// Its own registration, under its own identity or picked out of
		// the extension's by MAC or address.
		users := []string{ext.Extension} // a gateway's ports sign in one by one
		if d.Ports == 0 {
			users = h.deviceLineUsers(&d)
		}
		if exact, _ := phoneRegistrations(&d, users, live); len(exact) > 0 {
			v.Registered, v.NetworkIP = true, exact[0].NetworkIP
			for _, r := range exact {
				claimed[r.CallID] = true
			}
		}
		deviceViews = append(deviceViews, v)
	}

	var apps []endpointView
	for _, e := range endpoints {
		if e.ClientRegistrationID == nil {
			continue
		}
		v := endpointView{Endpoint: e}
		if regs := live[e.RegistrationUser]; len(regs) > 0 {
			v.Registered, v.NetworkIP = true, regs[0].NetworkIP
		}
		apps = append(apps, v)
	}

	direct := []fiber.Map{}
	for _, r := range live[ext.Extension] {
		if r.CallID != "" && claimed[r.CallID] {
			continue // shown as its desk phone above
		}
		direct = append(direct, fiber.Map{"network_ip": r.NetworkIP, "contact": r.Contact, "agent": r.Agent})
	}

	moduleOn := models.ModuleEnabled(h.DB, ext.TenantID, models.ModuleSoftphone)
	return c.JSON(fiber.Map{"data": fiber.Map{
		"extension": ext.Extension,
		"direct":    direct,
		"devices":   nonNil(deviceViews),
		"apps":      nonNil(apps),
		// What it adds to the settings of devices it's on, by type.
		"device_configs": ext.DeviceConfigs,
		"softphone": fiber.Map{
			"allowed":           models.SoftphoneAllowed(h.DB, ext),
			"module_enabled":    moduleOn,
			"extension_enabled": ext.SoftphoneEnabled == nil || *ext.SoftphoneEnabled,
		},
		"live": h.ESLManager != nil && h.ESLManager.IsConnected(),
	}})
}

func nonNil(v []endpointView) []endpointView {
	if v == nil {
		return []endpointView{}
	}
	return v
}

// AddExtensionToDevice puts the extension on a device as a new line, after the
// device's existing lines. A device can carry lines for several extensions.
// On a gateway it gets the port asked for, else the first free one.
// POST /api/extensions/:id/device-lines  {device_id, port?, label?, line_type?}
func (h *Handler) AddExtensionToDevice(c *fiber.Ctx) error {
	ext, err := h.loadTenantExtension(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	var in struct {
		DeviceID uint   `json:"device_id"`
		Port     int    `json:"port"`
		Label    string `json:"label"`
		LineType string `json:"line_type"`
	}
	if err := c.BodyParser(&in); err != nil || in.DeviceID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "device_id is required"})
	}
	if in.LineType == "" {
		in.LineType = "line"
	}
	if in.LineType != "line" && in.LineType != "shared" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "line_type must be line or shared"})
	}

	var device models.Device
	if err := h.DB.Where("id = ? AND tenant_id = ?", in.DeviceID, ext.TenantID).First(&device).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}

	var line models.DeviceLine
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		var n int64
		tx.Model(&models.DeviceLine{}).Where("device_id = ? AND extension_id = ? AND line_type IN ?",
			device.ID, ext.ID, []string{"line", "shared", ""}).Count(&n)
		if n > 0 {
			return errDuplicateLine
		}
		var maxLine int
		tx.Model(&models.DeviceLine{}).Where("device_id = ?", device.ID).
			Select("COALESCE(MAX(line_number), 0)").Scan(&maxLine)
		number := maxLine + 1
		if device.Ports > 0 {
			if number, err = freePort(tx, &device, in.Port, 0); err != nil {
				return err
			}
		}
		label := in.Label
		if label == "" {
			label = ext.Extension
			if ext.EffectiveCallerIDName != "" {
				label = ext.EffectiveCallerIDName
			}
		}
		extID := ext.ID
		line = models.DeviceLine{
			DeviceID:    device.ID,
			LineNumber:  number,
			ExtensionID: &extID,
			Label:       label,
			LineType:    in.LineType,
			Enabled:     true,
		}
		return tx.Create(&line).Error
	})
	if err == errDuplicateLine {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This extension already has a line on that device"})
	}
	var port portError
	if errors.As(err, &port) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": string(port)})
	}
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to add line"})
	}
	h.flushDirectoryUsers(h.tenantDomain(ext.TenantID), []string{ext.Extension, device.RegistrationUser})
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": line, "message": "Extension added to device"})
}

var errDuplicateLine = fmt.Errorf("duplicate line")

// portError says why an extension can't go on a gateway's port.
type portError string

func (e portError) Error() string { return string(e) }

// freePort is the gateway's port want, or with 0 its first free one. line is
// the line being moved, whose own port counts as free.
func freePort(tx *gorm.DB, d *models.Device, want int, line uint) (int, error) {
	if want < 0 || want > d.Ports {
		return 0, portError(fmt.Sprintf("Port %d doesn't exist: the gateway has %d", want, d.Ports))
	}
	var used []int
	if err := tx.Model(&models.DeviceLine{}).Where("device_id = ? AND id <> ?", d.ID, line).Pluck("line_number", &used).Error; err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, n := range used {
		taken[n] = true
	}
	if want > 0 {
		if taken[want] {
			return 0, portError(fmt.Sprintf("Port %d is in use", want))
		}
		return want, nil
	}
	for n := 1; n <= d.Ports; n++ {
		if !taken[n] {
			return n, nil
		}
	}
	return 0, portError("Every port of this gateway is in use")
}

// tenantLine is the extension's line the request names, and its device.
func (h *Handler) tenantLine(c *fiber.Ctx, ext *models.Extension) (line models.DeviceLine, device models.Device, err error) {
	if err = h.DB.Joins("JOIN devices ON devices.id = device_lines.device_id AND devices.deleted_at IS NULL").
		Where("device_lines.id = ? AND device_lines.extension_id = ? AND devices.tenant_id = ?",
			c.Params("lineId"), ext.ID, ext.TenantID).
		First(&line).Error; err != nil {
		return
	}
	err = h.DB.First(&device, line.DeviceID).Error
	return
}

// UpdateExtensionLine changes the extension's line on a device: the port of
// a gateway it's on, and the settings it has there.
// PUT /api/extensions/:id/device-lines/:lineId  {port?, config_additions?}
func (h *Handler) UpdateExtensionLine(c *fiber.Ctx) error {
	ext, err := h.loadTenantExtension(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	line, device, err := h.tenantLine(c, ext)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Line not found"})
	}
	var in struct {
		Port            *int    `json:"port"`
		ConfigAdditions *string `json:"config_additions"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	updates := map[string]interface{}{}
	if in.ConfigAdditions != nil {
		if err := models.CheckConfigAdditions(*in.ConfigAdditions, true); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
		updates["config_additions"] = *in.ConfigAdditions
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if in.Port != nil && *in.Port != line.LineNumber {
			if device.Ports == 0 || *in.Port < 1 {
				return portError("Choose one of a gateway's ports")
			}
			n, err := freePort(tx, &device, *in.Port, line.ID)
			if err != nil {
				return err
			}
			updates["line_number"] = n
		}
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(&line).Updates(updates).Error
	})
	var port portError
	if errors.As(err, &port) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": string(port)})
	}
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save"})
	}
	return c.JSON(fiber.Map{"message": "Saved"})
}

// UpdateExtensionDeviceConfigs saves what the extension adds to the settings
// of devices it's on, by type.
// PUT /api/extensions/:id/device-configs  [{manufacturer, model, additions}]
func (h *Handler) UpdateExtensionDeviceConfigs(c *fiber.Ctx) error {
	ext, err := h.loadTenantExtension(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	var in []models.DeviceConfig
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	list, err := models.CleanDeviceConfigs(in)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Model(ext).Select("DeviceConfigs").Updates(&models.Extension{DeviceConfigs: list}).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save"})
	}
	return c.JSON(fiber.Map{"data": list, "message": "Saved"})
}

// RemoveExtensionFromDevice deletes one of the extension's device lines. The
// device keeps its other lines; with none left it is unassigned.
// DELETE /api/extensions/:id/device-lines/:lineId
func (h *Handler) RemoveExtensionFromDevice(c *fiber.Ctx) error {
	ext, err := h.loadTenantExtension(c)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	line, device, err := h.tenantLine(c, ext)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Line not found"})
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&models.DeviceLine{}, line.ID).Error; err != nil {
			return err
		}
		if device.Ports > 0 {
			return nil // the other ports stay where they are
		}
		// Close the gap so line keys stay contiguous on the phone.
		return tx.Model(&models.DeviceLine{}).
			Where("device_id = ? AND line_number > ?", line.DeviceID, line.LineNumber).
			Update("line_number", gorm.Expr("line_number - 1")).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to remove line"})
	}
	h.flushDirectoryUsers(h.tenantDomain(ext.TenantID), []string{ext.Extension, device.RegistrationUser})
	return c.JSON(fiber.Map{"message": "Extension removed from device"})
}

// refreshExtensionEndpoints applies a softphone change to FreeSWITCH: it drops
// cached directory entries (for one extension, or all of the tenant's when ext
// is nil) and clears registrations of softphones and apps that are no longer
// allowed, so they stop showing as registered and must sign in again.
func (h *Handler) refreshExtensionEndpoints(tenantID uint, ext *models.Extension) {
	domain := h.tenantDomain(tenantID)
	var exts []models.Extension
	if ext != nil {
		exts = []models.Extension{*ext}
	} else {
		h.DB.Where("tenant_id = ?", tenantID).Find(&exts)
	}
	users := make([]string, 0, len(exts))
	var blocked []uint
	for i := range exts {
		users = append(users, exts[i].Extension)
		if !models.SoftphoneAllowed(h.DB, &exts[i]) {
			blocked = append(blocked, exts[i].ID)
		}
	}
	var regs []string
	if len(blocked) > 0 {
		h.DB.Model(&models.ClientRegistration{}).
			Where("tenant_id = ? AND extension_id IN ?", tenantID, blocked).
			Pluck("registration_user", &regs)
	}
	h.flushDirectoryUsers(domain, append(users, regs...))
	if h.ESLManager == nil || !h.ESLManager.IsConnected() || domain == "" {
		return
	}
	for _, u := range regs {
		h.ESLManager.API(fmt.Sprintf("sofia profile internal flush_inbound_reg %s@%s", u, domain))
	}
}
