package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// lastCallWindow is how far back "last call" looks.
const lastCallWindow = 90 * 24 * time.Hour

// extensionStatus is what an extension is doing and what it can be reached
// on: its presence, the softphones and apps signed in as it, and its desk
// phones, signed in or not.
type extensionStatus struct {
	Presence models.PresenceState `json:"presence"`
	Note     string               `json:"note,omitempty"` // its user's own, with their status
	Apps     []extensionEndpoint  `json:"apps"`           // signed in now
	Phones   []extensionEndpoint  `json:"phones"`         // every phone with a line for it
	LastCall *time.Time           `json:"last_call_at,omitempty"`
}

type extensionEndpoint struct {
	Kind     models.EndpointKind `json:"kind"`
	Name     string              `json:"name"`
	DeviceID uint                `json:"device_id,omitempty"`
	Online   bool                `json:"online"`
}

// ListExtensionStatus reports the live state of the tenant's extensions, by
// ID. "live" is false when FreeSWITCH can't be asked: nothing is known then,
// which isn't the same as everyone being signed out. ?last_call=1 adds when
// each last made or took a call.
// GET /api/extensions/status
func (h *Handler) ListExtensionStatus(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	fail := func(err error) error {
		h.logError("API", "ListExtensionStatus: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the extensions' status"})
	}
	panel, _, live, err := h.panelNow(tenantID)
	if err != nil {
		return fail(err)
	}
	out := make(map[uint]*extensionStatus, len(panel))
	for _, e := range panel {
		out[e.ID] = &extensionStatus{Presence: e.Presence, Note: e.StatusNote, Apps: []extensionEndpoint{}, Phones: []extensionEndpoint{}}
	}
	var regs map[string][]liveRegistration
	if live {
		regs = h.liveRegistrations(h.tenantDomain(tenantID))
	}
	if err := h.addPhones(tenantID, panel, out, regs); err != nil {
		return fail(err)
	}
	if err := h.addApps(tenantID, out, regs); err != nil {
		return fail(err)
	}
	if c.QueryBool("last_call") {
		if err := h.addLastCalls(tenantID, panel, out); err != nil {
			return fail(err)
		}
	}
	return c.JSON(fiber.Map{"data": out, "live": live})
}

// addPhones adds the desk phones: devices with a line for the extension, and
// phones set up by hand that are signed in as it.
func (h *Handler) addPhones(tenantID uint, exts []panelExtension, out map[uint]*extensionStatus, regs map[string][]liveRegistration) error {
	number := map[uint]string{}
	for _, e := range exts {
		number[e.ID] = e.Extension
	}
	var devices []models.Device
	if err := h.DB.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("name, id").Find(&devices).Error; err != nil {
		return err
	}
	var lines []models.DeviceLine
	if err := h.DB.Where("enabled = ? AND (line_type = '' OR line_type IN ?)", true, []string{"line", "shared"}).
		Where("device_id IN (?)", h.DB.Model(&models.Device{}).Select("id").Where("tenant_id = ? AND enabled = ?", tenantID, true)).
		Order("line_number").Find(&lines).Error; err != nil {
		return err
	}
	byDevice := map[uint][]models.DeviceLine{}
	for _, l := range lines {
		byDevice[l.DeviceID] = append(byDevice[l.DeviceID], l)
	}

	claimed := map[string]bool{} // registrations that are a known phone
	for i := range devices {
		d := &devices[i]
		var users []string
		var on []uint
		seenUser, seenExt := map[string]bool{}, map[uint]bool{}
		for _, l := range byDevice[d.ID] {
			u := l.UserID
			if l.ExtensionID != nil {
				if u == "" {
					u = number[*l.ExtensionID]
				}
				if !seenExt[*l.ExtensionID] {
					seenExt[*l.ExtensionID] = true
					on = append(on, *l.ExtensionID)
				}
			}
			if u != "" && !seenUser[u] {
				seenUser[u] = true
				users = append(users, u)
			}
		}
		exact, _ := phoneRegistrations(d, users, regs)
		for _, r := range exact {
			claimed[r.CallID] = true
		}
		name := d.Name
		if name == "" {
			if name = strings.TrimSpace(d.Manufacturer + " " + d.Model); name == "" {
				name = d.MAC
			}
		}
		for _, id := range on {
			if s := out[id]; s != nil {
				s.Phones = append(s.Phones, extensionEndpoint{Kind: models.EndpointKindDesk, Name: name, DeviceID: d.ID, Online: len(exact) > 0})
			}
		}
	}
	for _, e := range exts {
		n := 0
		for _, r := range regs[e.Extension] {
			if r.CallID == "" || !claimed[r.CallID] {
				n++
			}
		}
		if n > 0 {
			name := "Phone"
			if n > 1 {
				name = fmt.Sprintf("%d phones", n)
			}
			out[e.ID].Phones = append(out[e.ID].Phones, extensionEndpoint{Kind: models.EndpointKindDesk, Name: name, Online: true})
		}
	}
	return nil
}

// addApps adds the softphones and apps that are signed in. One that isn't is
// left out: it's a browser or a phone that was used once, not something the
// extension is missing.
func (h *Handler) addApps(tenantID uint, out map[uint]*extensionStatus, regs map[string][]liveRegistration) error {
	if len(regs) == 0 {
		return nil
	}
	var apps []models.ClientRegistration
	if err := h.DB.Where("tenant_id = ? AND enabled = ? AND extension_id IS NOT NULL AND endpoint_type IN ?", tenantID, true,
		[]models.EndpointType{models.EndpointTypeWebClient, models.EndpointTypeDesktopApp, models.EndpointTypeMobileApp}).
		Order("id").Find(&apps).Error; err != nil {
		return err
	}
	for _, a := range apps {
		s := out[*a.ExtensionID]
		if s == nil || len(regs[a.RegistrationUser]) == 0 {
			continue
		}
		e := extensionEndpoint{Kind: models.EndpointKindSoftphone, Name: "Softphone", Online: true}
		if a.EndpointType == models.EndpointTypeMobileApp {
			e.Kind, e.Name = models.EndpointKindMobile, "Mobile app"
		}
		s.Apps = append(s.Apps, e)
	}
	return nil
}

// addLastCalls adds when each extension last made or took a call.
func (h *Handler) addLastCalls(tenantID uint, exts []panelExtension, out map[uint]*extensionStatus) error {
	id := map[string]uint{}
	numbers := make([]string, 0, len(exts))
	for _, e := range exts {
		id[e.Extension] = e.ID
		numbers = append(numbers, e.Extension)
	}
	since := time.Now().UTC().Add(-lastCallWindow)
	last := map[uint]uint{} // extension -> its newest record
	for _, col := range []string{"caller_id_number", "destination_number", "extension"} {
		var rows []struct {
			Number string
			Newest uint
		}
		if err := h.DB.Model(&models.CallRecord{}).Select(col+" AS number, MAX(id) AS newest").
			Where("tenant_id = ? AND start_time >= ?", tenantID, since).Where(col+" IN ?", numbers).
			Group(col).Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			if e := id[r.Number]; r.Newest > last[e] {
				last[e] = r.Newest
			}
		}
	}
	if len(last) == 0 {
		return nil
	}
	records := make([]uint, 0, len(last))
	for _, r := range last {
		records = append(records, r)
	}
	var calls []models.CallRecord
	if err := h.DB.Select("id", "start_time").Where("id IN ?", records).Find(&calls).Error; err != nil {
		return err
	}
	at := map[uint]time.Time{}
	for _, r := range calls {
		at[r.ID] = r.StartTime
	}
	for e, r := range last {
		if t, ok := at[r]; ok && out[e] != nil {
			out[e].LastCall = &t
		}
	}
	return nil
}
