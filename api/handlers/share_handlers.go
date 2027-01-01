package handlers

import (
	"fmt"
	"strings"

	"callsign/handlers/freeswitch"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// passSocket passes a page's live connection on to its tenant's server, when
// several share the load. The page names the tenant; who may see what is
// checked where it ends up.
func (h *Handler) passSocket(c *fiber.Ctx) (sent bool, err error) {
	if h.Pass == nil {
		return false, nil
	}
	return h.Pass.Home(c, uint(c.QueryInt("tenant")))
}

// signInServer fills in which server signs in to a trunk, or says why it
// can't be that one.
func (h *Handler) signInServer(g *models.Gateway) string {
	if models.ThisServer() == "" {
		return ""
	}
	if g.Server == "" {
		g.Server = models.ThisServer()
	}
	var n int64
	h.DB.Model(&models.Server{}).Where("name = ? AND address <> ''", g.Server).Count(&n)
	if n == 0 {
		return fmt.Sprintf("There is no server called %q", g.Server)
	}
	return ""
}

// statusElsewhere names the server of the trunks that only one has loaded,
// those it signs in to and those of its tenants, and asks the others how
// theirs are.
func (h *Handler) statusElsewhere(c *fiber.Ctx, trunks []models.Gateway, status map[string]interface{}) {
	if h.Pass == nil {
		return
	}
	type answer struct {
		Data map[string]fiber.Map `json:"data"`
	}
	got := map[string]*answer{}
	answered := map[string]bool{}
	for _, name := range h.Pass.Ask(c, fiber.MethodGet, "/api/system/gateways/status", func(server string) any {
		got[server] = &answer{}
		return got[server]
	}) {
		answered[name] = true
	}
	for i := range trunks {
		g := &trunks[i]
		at := ""
		if g.ByTenant && g.TenantID != nil {
			at = models.Elsewhere(h.DB, *g.TenantID)
		} else if g.Register && g.Server != models.ThisServer() {
			at = g.Server
		}
		if at == "" {
			if s, ok := status[g.GatewayName].(fiber.Map); ok && (g.ByTenant || g.Register) {
				s["server"] = models.ThisServer()
			}
			continue
		}
		if s, ok := status[g.GatewayName].(fiber.Map); ok {
			if g.Enabled {
				s["status"], s["problem"] = "unknown", at+" isn't running"
			}
			s["server"] = at
		}
		if !answered[at] {
			continue
		}
		if s := got[at].Data[g.GatewayName]; s != nil {
			s["server"] = at
			status[g.GatewayName] = s
		}
	}
}

// Refresh takes over what another server changed for all of them: it is in the
// database, but this server and its switch have some of it in memory.
func (h *Handler) Refresh() {
	if err := models.LoadCountries(h.DB); err != nil {
		log.Errorf("Countries weren't read again: %v", err)
	}
	h.flushXMLCache()
	h.reloadMessaging()
	if h.EmailService != nil {
		h.EmailService.Use(SystemEmailConfig(h.DB))
	}
	h.Sentry.Reload()
	h.refreshProfiles()
	h.reloadACL() // and the trunks
	h.refreshDomainAliases()
}

// refreshProfiles makes the switch run the SIP profiles that are on, and no
// others. What changed in one that runs needs a restart, as anywhere.
func (h *Handler) refreshProfiles() {
	if h.Config == nil {
		return
	}
	sync := freeswitch.NewProfileSyncer(h.Config.SIPProfilesPath, h.DB)
	if err := sync.SyncProfilesToFiles(); err != nil {
		log.Warnf("SIP profiles weren't written again: %v", err)
		return
	}
	var all []models.SIPProfile
	if err := h.DB.Unscoped().Find(&all).Error; err != nil || !fsConnected(h) {
		return
	}
	h.sofiaAPI("reloadxml")
	on := map[string]bool{}
	for i := range all {
		if p := &all[i]; p.Enabled && !p.DeletedAt.Valid {
			on[p.ProfileName] = true
		}
	}
	for i := range all {
		name := all[i].ProfileName
		runs, err := h.profileListed(name)
		if err != nil || validSofiaName("profile", name) != nil {
			continue
		}
		switch {
		case runs && !on[name]:
			if err := freeswitch.NewProfileWriter(h.Config.SIPProfilesPath).DeleteProfile(name); err != nil {
				log.Warnf("SIP profile %s: %v", name, err)
			}
			h.stopProfile(name)
		case !runs && on[name]:
			if err := h.startProfile(name); err != nil {
				log.Warnf("SIP profile change: %v", err)
			}
		}
	}
}

// CopyShared runs a copy of the files every server has, then has the switch
// use them.
func (h *Handler) CopyShared(copy func()) {
	before := models.OwnMusicStreams(0)
	copy()
	if err := models.ApplyReplacedPrompts(); err != nil {
		log.Errorf("Replaced prompts weren't put in place: %v", err)
	}
	if after := models.OwnMusicStreams(0); fmt.Sprint(after) != fmt.Sprint(before) {
		h.musicChanged(0, before)
	}
}

// changesNothing are the parts of system requests that aren't GET but change
// nothing other servers have to know of.
var changesNothing = []string{"/test", "/link", "/preview", "/listen", "/restart", "/bell/seen"}

// TellOthers has the other servers refresh after a system admin's change.
func (h *Handler) TellOthers(changed func()) fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()
		if changed == nil || err != nil || c.Response().StatusCode() >= 400 || c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead || c.Locals("passed_to") != nil {
			return err
		}
		for _, end := range changesNothing {
			if strings.HasSuffix(c.Path(), end) {
				return nil
			}
		}
		changed()
		return nil
	}
}
