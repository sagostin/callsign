package handlers

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// The phones and apps signed in to the phone system now, as FreeSWITCH has
// them, and signing one out.

// signedIn is one sign-in. A desk phone has one for each of its lines.
type signedIn struct {
	CallID    string `json:"call_id"` // tells it apart from the others
	User      string `json:"user"`    // what it signed in as
	Extension string `json:"extension"`
	Name      string `json:"name"` // the extension's: "Alice (1001)"
	Kind      string `json:"kind"` // desk, softphone, mobile, or phone for one set up by hand
	Label     string `json:"label"`
	DeviceID  uint   `json:"device_id,omitempty"`
	Agent     string `json:"agent"`
	IP        string `json:"ip"`
	Port      string `json:"port"`
	Transport string `json:"transport"`
	Expires   int    `json:"expires_sec"`
	// CanKeepOut: it can also be stopped from signing in again. Not for a
	// phone that gets its settings from here, which would fetch the new
	// password: that one is removed or changed on its device page.
	CanKeepOut bool `json:"can_keep_out"`

	app *models.ClientRegistration
	ext *models.Extension
	reg liveRegistration
}

const kindPhone = "phone"

// signedInNow lists the tenant's sign-ins by extension; false when
// FreeSWITCH can't be asked.
func (h *Handler) signedInNow(tenantID uint) ([]signedIn, bool, error) {
	regs, live := h.readRegistrations(h.tenantDomain(tenantID))
	if !live || len(regs) == 0 {
		return []signedIn{}, live, nil
	}
	var devices []models.Device
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("id").Find(&devices).Error; err != nil {
		return nil, live, err
	}
	phones := map[string]*models.Device{} // by call id
	line := map[uint]string{}             // a phone's first line
	for i := range devices {
		d := &devices[i]
		users := h.deviceLineUsers(d)
		if len(users) > 0 {
			line[d.ID] = users[0]
		}
		exact, _ := phoneRegistrations(d, users, regs)
		for _, r := range exact {
			phones[r.CallID] = d
		}
	}
	users := make([]string, 0, len(regs))
	for u := range regs {
		users = append(users, u)
	}
	var apps []models.ClientRegistration
	if err := h.DB.Where("tenant_id = ? AND registration_user IN ?", tenantID, users).Find(&apps).Error; err != nil {
		return nil, live, err
	}
	byUser := map[string]*models.ClientRegistration{}
	for i := range apps {
		byUser[apps[i].RegistrationUser] = &apps[i]
	}
	var exts []models.Extension
	if err := h.DB.Where("tenant_id = ?", tenantID).Find(&exts).Error; err != nil {
		return nil, live, err
	}
	byID, byNumber := map[uint]*models.Extension{}, map[string]*models.Extension{}
	for i := range exts {
		byID[exts[i].ID], byNumber[exts[i].Extension] = &exts[i], &exts[i]
	}
	for i := range exts { // a phone can sign in with the number alias too
		if a := strings.TrimSpace(exts[i].NumberAlias); a != "" && byNumber[a] == nil {
			byNumber[a] = &exts[i]
		}
	}

	out := []signedIn{}
	for user, rs := range regs {
		for _, r := range rs {
			s := signedIn{CallID: r.CallID, User: user, Kind: kindPhone, Agent: r.Agent, IP: r.NetworkIP, Port: r.NetworkPort,
				ext: byNumber[user], app: byUser[user], reg: r}
			s.Transport, s.Expires, _ = r.status()
			switch d := phones[r.CallID]; {
			case d != nil:
				s.Kind, s.DeviceID = string(models.EndpointKindDesk), d.ID
				s.Label = cmp.Or(d.Name, strings.TrimSpace(d.Manufacturer+" "+d.Model), d.MAC)
				if s.ext == nil {
					s.ext = byNumber[line[d.ID]]
				}
			case s.app != nil:
				s.Label = cmp.Or(s.app.DeviceLabel, s.app.OSInfo)
				s.Kind = string(models.EndpointKindSoftphone)
				if s.app.EndpointType == models.EndpointTypeMobileApp {
					s.Kind = string(models.EndpointKindMobile)
				}
				if s.app.ExtensionID != nil {
					s.ext = byID[*s.app.ExtensionID]
				}
				s.CanKeepOut = true
			default:
				s.CanKeepOut = s.ext != nil
			}
			if s.ext != nil {
				s.Extension, s.Name = s.ext.Extension, s.ext.Extension
				if n := s.ext.EffectiveCallerIDName; n != "" && n != s.Extension {
					s.Name = n + " (" + s.Extension + ")"
				}
			}
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b signedIn) int {
		return cmp.Or(cmp.Compare(len(a.Extension), len(b.Extension)), cmp.Compare(a.Extension, b.Extension),
			cmp.Compare(a.User, b.User), cmp.Compare(a.IP, b.IP), cmp.Compare(a.CallID, b.CallID))
	})
	return out, live, nil
}

// ListSignedIn lists the phones and apps signed in now.
// GET /signed-in
func (h *Handler) ListSignedIn(c *fiber.Ctx) error {
	list, live, err := h.signedInNow(middleware.GetTenantID(c))
	if err != nil {
		h.logError("SIGNED_IN", "ListSignedIn: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't list what's signed in"})
	}
	return c.JSON(fiber.Map{"data": list, "live": live})
}

// SignOutPhone ends one sign-in. What has the right password signs in again
// by itself; keep_out stops that. For an app it ends its owner's portal
// sign-ins and removes its credentials, which every browser of the extension
// may share; for a phone it changes the extension's phone password. Calls in
// progress go on.
// POST /signed-in/sign-out {call_id, keep_out}
func (h *Handler) SignOutPhone(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in struct {
		CallID  string `json:"call_id"`
		KeepOut bool   `json:"keep_out"`
	}
	if err := c.BodyParser(&in); err != nil || in.CallID == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Say which sign-in to end"})
	}
	list, live, err := h.signedInNow(tenantID)
	fail := func(err error) error {
		h.logError("SIGNED_IN", "SignOutPhone: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't sign it out"})
	}
	if err != nil {
		return fail(err)
	}
	if !live {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The phone system isn't connected right now. Try again in a moment."})
	}
	// Only the tenant's own are in the list, so no other can be named.
	i := slices.IndexFunc(list, func(s signedIn) bool { return s.CallID == in.CallID })
	if i < 0 || strings.ContainsAny(in.CallID, " \t\r\n") {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "It isn't signed in any more"})
	}
	s := list[i]
	if in.KeepOut && !s.CanKeepOut {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This phone gets its settings from here, so it would sign in again. Remove it or its line under Devices instead."})
	}

	domain := h.tenantDomain(tenantID)
	message, flush := "Signed out. It signs in again by itself if it's still on.", s.CallID
	switch {
	case !in.KeepOut:
	case s.app != nil:
		message = "Signed out, here and in the portal. They have to sign in again."
		if s.app.ExtensionID != nil {
			models.RevokeExtensionSessions(h.DB, *s.app.ExtensionID, "", models.RevokedByAdmin)
		}
		if s.app.UserID != nil {
			models.RevokeUserSessions(h.DB, *s.app.UserID, "", models.RevokedByAdmin)
		}
		if err := h.DB.Delete(s.app).Error; err != nil {
			return fail(err)
		}
		h.flushDirectoryUsers(domain, []string{s.User})
		flush = s.User + "@" + domain
	default:
		if err := h.DB.Model(&models.Extension{}).Where("id = ?", s.ext.ID).
			Update("password", models.RandomPassword(16)).Error; err != nil {
			return fail(err)
		}
		h.flushDirectoryUsers(domain, []string{s.Extension})
		// The extension's phones that get their settings from here fetch the
		// new password; ones set up by hand need it typed in.
		var ours []liveRegistration
		others := 0
		for _, o := range list {
			switch {
			case o.User != s.User || o.CallID == s.CallID:
			case o.Kind == string(models.EndpointKindDesk):
				ours = append(ours, o.reg)
			default:
				others++
			}
		}
		h.signalRegistrations(ours, false)
		message = fmt.Sprintf("Signed out, and the phone password of %s changed.", s.Extension)
		if others > 0 {
			message += fmt.Sprintf(" %d other %s set up by hand will stop working until you generate a password on the extension's page and type it in.", others, plural(others, "phone", "phones"))
		}
	}
	if _, err := h.sofiaAPI("sofia profile internal flush_inbound_reg " + flush); err != nil {
		return fail(err)
	}
	return c.JSON(fiber.Map{"message": message})
}

// signOutDisallowed ends the sign-ins of a tenant's phones at addresses their
// extensions don't allow (any more). FreeSWITCH refuses them from now on, but
// would ring them until they ran out.
func (h *Handler) signOutDisallowed(tenantID uint) {
	list, _, err := h.signedInNow(tenantID)
	if err != nil {
		log.Warnf("Couldn't check where phones are signed in from: %v", err)
		return
	}
	for _, s := range list {
		if s.app != nil || s.ext == nil || strings.ContainsAny(s.CallID, " \t\r\n") ||
			models.AddressAllowed(models.WithProfile(h.DB, s.ext).AllowedAddresses, s.IP) {
			continue
		}
		if _, err := h.sofiaAPI("sofia profile internal flush_inbound_reg " + s.CallID); err != nil {
			log.Warnf("Couldn't sign out a phone of extension %s at %s: %v", s.Extension, s.IP, err)
		}
	}
}
