package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestLineLimitInTheDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.ExtensionProfile{}, &models.EmergencyCall{})
	h.DB.Model(&tenant).Update("settings", `{"max_channels":2}`)
	gw, spare := models.Gateway{GatewayName: "carrier", Enabled: true}, models.Gateway{GatewayName: "spare", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&spare)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "intl", GatewayID: gw.ID, Gateway2ID: &spare.ID, DigitPrefix: "+", DigitMin: 8, DigitMax: 15, Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "e911", GatewayID: gw.ID, DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: "emergency", Enabled: true})
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1"})

	xml := h.buildOutboundRouteDialplans(&XMLCurlRequest{Context: "a.test"})
	i := strings.Index(xml, `name="outbound_e911"`)
	intl, e911 := xml[:i], xml[i:]
	if strings.Count(intl, "limit hash callsign_lines 1 2 !NORMAL_CIRCUIT_CONGESTION") != 2 {
		t.Errorf("each gateway's leg must take a line:\n%s", intl)
	}
	if !strings.Contains(e911, "callsign_lines 1 ${callsign_line_max} ") || !strings.Contains(e911, `<action application="set" data="callsign_line_max=-1"/>`) ||
		!strings.Contains(e911, `<anti-action application="set" data="callsign_line_max=2"/>`) {
		t.Errorf("emergency numbers must have no limit:\n%s", e911)
	}
	if strings.Index(e911, "callsign_line_max=-1") > strings.Index(e911, `application="bridge"`) {
		t.Error("the limit must be set before the bridge")
	}

	in := inbound(h, "15551234567")
	limit := strings.Index(in, `application="limit" data="hash callsign_lines 1 2 set:callsign_lines_full=true,hangup:USER_BUSY inline"`)
	if limit < 0 || limit > strings.Index(in, `application="transfer"`) && strings.Contains(in, `application="transfer"`) {
		t.Errorf("a call from outside must take a line first:\n%s", in)
	}
}
