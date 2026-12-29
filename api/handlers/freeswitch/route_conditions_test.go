package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestRouteConditionsInDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	db := h.DB
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.RingGroup{}, &models.TimeCondition{}, &models.Destination{}); err != nil {
		t.Fatal(err)
	}
	gw := models.Gateway{GatewayName: "carrier", Enabled: true, TenantID: &tenant.ID}
	db.Create(&gw)
	db.Create(&models.RingGroup{TenantID: tenant.ID, Name: "Desk", Extension: "6000", Enabled: true})
	db.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+14155550111", Enabled: true})
	for i, r := range []models.DefaultOutboundRoute{
		{Name: "desk", DigitPrefix: "+14155550100", DigitMin: 11, DigitMax: 11, Action: models.RouteInside, DestType: models.DestRingGroup, DestTarget: "6000"},
		{Name: "tagged", DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, GatewayID: gw.ID, Tags: []string{"sales"}, OthersRefused: true,
			CallerIDNumber: "+14155550111", CallerIDName: "Main"},
	} {
		r.TenantID, r.Order, r.Enabled = &tenant.ID, i, true
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	const cid, name = "effective_caller_id_number=+14155550111", "effective_caller_id_name=Main"
	for _, c := range []struct {
		name       string
		req        XMLCurlRequest
		has, hasnt []string
	}{
		{"inside", XMLCurlRequest{DestinationNumber: "+14155550100", ChannelName: "sofia/internal/1001"},
			[]string{`application="transfer" data="6000 XML a.test"`, "callsign_sent_inside=1"}, []string{"bridge"}},
		{"a group's outside member", XMLCurlRequest{DestinationNumber: "+14155550100", ChannelName: "loopback/x-b", Tags: "sales"},
			[]string{"bridge"}, []string{"6000 XML"}},
		{"tagged", XMLCurlRequest{DestinationNumber: "+12125550100", Tags: "x,sales"}, []string{"bridge", cid, name}, nil},
		{"not tagged", XMLCurlRequest{DestinationNumber: "+12125550100", Tags: "x"}, []string{"OUTGOING_CALL_BARRED"}, []string{"bridge"}},
		{"hidden", XMLCurlRequest{DestinationNumber: "+12125550100", Tags: "sales", CIDHidden: true}, []string{cid}, []string{name}},
		{"caller chose", XMLCurlRequest{DestinationNumber: "+12125550100", Tags: "sales", CIDChosen: true}, []string{"bridge"}, []string{cid}},
		{"someone calling in", XMLCurlRequest{DestinationNumber: "+12125550100", Tags: "sales", Inbound: true}, []string{"bridge"}, []string{cid}},
	} {
		c.req.Context = "a.test"
		xml := h.buildOutboundRoute(&c.req)
		for _, s := range c.has {
			if !strings.Contains(xml, s) {
				t.Errorf("%s: no %q in\n%s", c.name, s, xml)
			}
		}
		for _, s := range c.hasnt {
			if strings.Contains(xml, s) {
				t.Errorf("%s: %q in\n%s", c.name, s, xml)
			}
		}
	}
}
