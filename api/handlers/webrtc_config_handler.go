package handlers

import (
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/passon"

	"github.com/gofiber/fiber/v2"
)

// GetWebRTCConfig returns the WebRTC/SIP configuration needed by the browser softphone.
// This is called by the frontend sipService.js to discover the WSS URL, SIP domain,
// and ICE servers for SIP.js UserAgent initialization.
func (h *Handler) GetWebRTCConfig(c *fiber.Ctx) error {
	// Through the website by default: the page's own address, with /sip.
	wssURL := h.Config.SIPWssURL
	if wssURL == "" {
		wssURL = "/sip"
	}
	// Extensions register under their tenant's domain; SIP_DOMAIN is only
	// the fallback for a tenant without one.
	sipDomain := h.Config.SIPDomain
	if tid := middleware.GetTenantID(c); tid != 0 {
		var t models.Tenant
		if h.DB.Select("domain").First(&t, tid).Error == nil && t.Domain != "" {
			sipDomain = t.Domain
			if h.Config.SIPWssURL == "" && passon.Received(c) {
				wssURL = "wss://" + t.Domain + "/sip" // the page is another server's
			}
		}
	}

	// Build STUN servers list
	stunServers := []string{}
	if h.Config.STUNServers != "" {
		for _, s := range strings.Split(h.Config.STUNServers, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				stunServers = append(stunServers, s)
			}
		}
	}

	// Build TURN servers list (format: url,username,credential per entry; entries separated by ;)
	type turnServer struct {
		URLs       string `json:"urls"`
		Username   string `json:"username,omitempty"`
		Credential string `json:"credential,omitempty"`
	}
	turnServers := []turnServer{}
	if h.Config.TURNServers != "" {
		for _, entry := range strings.Split(h.Config.TURNServers, ";") {
			parts := strings.SplitN(strings.TrimSpace(entry), ",", 3)
			if len(parts) >= 1 && parts[0] != "" {
				ts := turnServer{URLs: parts[0]}
				if len(parts) >= 2 {
					ts.Username = parts[1]
				}
				if len(parts) >= 3 {
					ts.Credential = parts[2]
				}
				turnServers = append(turnServers, ts)
			}
		}
	}

	return c.JSON(fiber.Map{
		"wss_url":      wssURL,
		"sip_domain":   sipDomain,
		"stun_servers": stunServers,
		"turn_servers": turnServers,
		"enabled":      sipDomain != "",
	})
}
