package handlers

import (
	"fmt"
	"net/http"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Which registrations are a desk phone. A phone registers either as its own
// identity (d_<mac>, for a device given its own credentials) or, as
// provisioning normally sets it up, as the extension on each of its lines,
// the same identity every other phone on that extension uses. So a phone's
// own registration is picked out by its MAC appearing in the user agent or
// contact, or by the address it last fetched its config from.

// macForms are the ways a MAC address appears in user agents and contacts.
func macForms(mac string) []string {
	m := strings.ToLower(models.NormalizeMAC(mac))
	if len(m) != 12 {
		return nil
	}
	var colon, dash strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			colon.WriteByte(':')
			dash.WriteByte('-')
		}
		colon.WriteString(m[i : i+2])
		dash.WriteString(m[i : i+2])
	}
	return []string{m, colon.String(), dash.String()}
}

// deviceLineUsers are the registration users a device's lines sign in as.
func (h *Handler) deviceLineUsers(d *models.Device) []string {
	var lines []models.DeviceLine
	h.DB.Preload("Extension").Where("device_id = ? AND (line_type = '' OR line_type IN ?)", d.ID, []string{"line", "shared"}).
		Find(&lines)
	seen := map[string]bool{}
	var out []string
	for _, l := range lines {
		u := l.UserID
		if u == "" && l.Extension != nil {
			u = l.Extension.Extension
		}
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// phoneRegistrations returns the live registrations that are this phone
// (exact), and the others on its lines' users that might be (shared): the
// phone and anything else signed in as the same extension.
func phoneRegistrations(d *models.Device, lineUsers []string, live map[string][]liveRegistration) (exact, shared []liveRegistration) {
	if d.RegistrationUser != "" {
		exact = append(exact, live[d.RegistrationUser]...)
	}
	forms := macForms(d.MAC)
	var byIP []liveRegistration
	for _, u := range lineUsers {
		for _, r := range live[u] {
			text := strings.ToLower(r.Agent + " " + r.Contact)
			matched := false
			for _, f := range forms {
				if strings.Contains(text, f) {
					matched = true
					break
				}
			}
			switch {
			case matched:
				exact = append(exact, r)
			default:
				shared = append(shared, r)
				if d.RegistrationIP != "" && r.NetworkIP == d.RegistrationIP {
					byIP = append(byIP, r)
				}
			}
		}
	}
	// A gateway signs in once for each port, all from its one address: a
	// port is the only one from there with its extension.
	if d.Ports > 0 && len(byIP) > 0 {
		here := map[string]int{}
		for _, r := range byIP {
			here[r.User]++
		}
		var rest []liveRegistration
		for _, r := range shared {
			if r.NetworkIP == d.RegistrationIP && here[r.User] == 1 {
				exact = append(exact, r)
			} else {
				rest = append(rest, r)
			}
		}
		return exact, rest
	}
	// The address it last fetched its config from picks it out only if
	// nothing else on its lines signs in from there (phones behind one NAT
	// share an address).
	if len(exact) == 0 && len(byIP) == 1 {
		exact = byIP
		var rest []liveRegistration
		for _, r := range shared {
			if r.CallID != byIP[0].CallID {
				rest = append(rest, r)
			}
		}
		shared = rest
	}
	return exact, shared
}

// ListDeviceStatus reports which of the tenant's phones are signed in.
// GET /devices/status
func (h *Handler) ListDeviceStatus(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	live := h.ESLManager != nil && h.ESLManager.IsConnected()
	out := map[string]fiber.Map{}
	if live {
		regs := h.liveRegistrations(h.tenantDomain(tenantID))
		var devices []models.Device
		h.DB.Where("tenant_id = ?", tenantID).Find(&devices)
		for i := range devices {
			d := &devices[i]
			exact, shared := phoneRegistrations(d, h.deviceLineUsers(d), regs)
			v := fiber.Map{"registered": len(exact) > 0, "on_lines": len(shared)}
			if len(exact) > 0 {
				v["network_ip"], v["agent"] = exact[0].NetworkIP, exact[0].Agent
			}
			if d.Ports > 0 {
				on := []string{} // the extensions whose ports are signed in
				for _, r := range exact {
					user, _, _ := strings.Cut(r.User, "@")
					on = append(on, user)
				}
				v["signed_in"] = on
			}
			out[fmt.Sprint(d.ID)] = v
		}
	}
	return c.JSON(fiber.Map{"data": out, "live": live})
}

// signalPhone reboots or resyncs a phone through its own registrations.
// When the phone's own registration can't be told apart from the others on
// its extension, it asks first; the caller can then send to all of them
// ("all_on_lines": true).
func (h *Handler) signalPhone(c *fiber.Ctx, reboot bool) error {
	tenantID := middleware.GetTenantID(c)
	d, err := lookupDeviceRef(h.DB, tenantID, c.Params("id"))
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Device not found"})
	}
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The phone system isn't connected right now. Try again in a moment."})
	}
	var req struct {
		AllOnLines bool `json:"all_on_lines"`
	}
	c.BodyParser(&req)

	exact, shared := phoneRegistrations(d, h.deviceLineUsers(d), h.liveRegistrations(h.tenantDomain(tenantID)))
	targets := exact
	if d.Ports > 0 && len(targets) > 1 {
		targets = targets[:1] // one box, signed in once for each port
	}
	if len(targets) == 0 {
		if len(shared) == 0 {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This phone isn't signed in, so it can't be reached. Check it's powered on and has fetched its settings."})
		}
		if !req.AllOnLines {
			return c.Status(http.StatusConflict).JSON(fiber.Map{
				"error":    fmt.Sprintf("Can't tell which of the %d phones and apps signed in on this phone's extension is this one.", len(shared)),
				"code":     "ambiguous_registration",
				"on_lines": len(shared),
			})
		}
		targets = shared
	}

	sent := h.signalRegistrations(targets, reboot)
	what := "Resync"
	if reboot {
		what = "Reboot"
	}
	return c.JSON(fiber.Map{"message": fmt.Sprintf("%s sent to %d %s", what, sent, plural(sent, "registration", "registrations")), "sent": sent})
}

// signalRegistrations sends a resync, or a reboot, to registrations and
// returns how many it went to.
func (h *Handler) signalRegistrations(regs []liveRegistration, reboot bool) (sent int) {
	for _, r := range regs {
		if r.CallID == "" || strings.ContainsAny(r.CallID, " \t\r\n") {
			continue
		}
		cmd := "sofia profile internal check_sync " + r.CallID
		if reboot {
			// Ends the registration with a check-sync NOTIFY that asks
			// the phone to reboot; it registers again when it's back.
			cmd = "sofia profile internal flush_inbound_reg " + r.CallID + " reboot"
		}
		if _, err := fsAPIFunc(h, cmd); err == nil {
			sent++
		}
	}
	return sent
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// deskPhonesOn lists the tenant's desk phones with a line on any of the
// extensions, for the portals: id, MAC, name and whether it's signed in
// ("Registered", which the softphone needs before it will place calls
// through the phone).
func (h *Handler) deskPhonesOn(tenantID uint, extIDs []uint) []map[string]interface{} {
	out := make([]map[string]interface{}, 0)
	if len(extIDs) == 0 {
		return out
	}
	var ids []uint
	h.DB.Model(&models.DeviceLine{}).Distinct("device_id").Where("extension_id IN ?", extIDs).Pluck("device_id", &ids)
	if len(ids) == 0 {
		return out
	}
	var devices []models.Device
	h.DB.Where("tenant_id = ? AND id IN ? AND enabled = ?", tenantID, ids, true).Order("id").Find(&devices)
	var regs map[string][]liveRegistration
	if h.ESLManager != nil && h.ESLManager.IsConnected() {
		regs = h.liveRegistrations(h.tenantDomain(tenantID))
	}
	for i := range devices {
		d := &devices[i]
		status := "Unknown"
		if regs != nil {
			status = "Offline"
			if exact, _ := phoneRegistrations(d, h.deviceLineUsers(d), regs); len(exact) > 0 {
				status = "Registered"
			}
		}
		name := d.Name
		if name == "" {
			name = strings.TrimSpace(d.Manufacturer + " " + d.Model)
		}
		out = append(out, map[string]interface{}{
			"id":          d.ID,
			"mac":         d.MAC,
			"name":        name,
			"model":       d.Model,
			"device_type": "desk_phone",
			"status":      status,
		})
	}
	return out
}
