package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

// The tenant's dialplan is cached once; each call gets its own rule.
func TestEachCallGetsItsRule(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{})
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "ones", MatchOn: models.MatchDialled, GatewayID: gw.ID, DigitPrefix: "1", DigitMin: 4, DigitMax: 4, PrependDigits: "88", Enabled: true})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "typed", MatchOn: models.MatchDialled, GatewayID: gw.ID, DigitPrefix: "415", DigitMin: 10, DigitMax: 10, Enabled: true, Order: 1})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "nine", MatchOn: models.MatchDialled, GatewayID: gw.ID, DigitPrefix: "9", DigitMin: 2, DigitMax: 20, StripDigits: 1, Enabled: true, Order: 2})
	h.DB.Create(&models.DefaultOutboundRoute{Name: "us", GatewayID: gw.ID, DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, Enabled: true, Order: 3})

	ask := func(r XMLCurlRequest) string {
		r.Context = "a.test"
		return h.handleDialplan(&r)
	}
	for i := 0; i < 2; i++ { // built, then from the cache
		for _, c := range []struct {
			req        XMLCurlRequest
			want, none string
		}{
			{XMLCurlRequest{DestinationNumber: "1777"}, `sofia/gateway/carrier/881777`, ""},
			{XMLCurlRequest{DestinationNumber: "1001"}, `callsign_app=callcontrol`, `sofia/gateway/`}, // its own extension
			{XMLCurlRequest{DestinationNumber: "+14155550100"}, `sofia/gateway/carrier/+14155550100`, ""},
			{XMLCurlRequest{DestinationNumber: "+14155550100", Dialled: "4155550100", DialledAs: "+14155550100"}, `sofia/gateway/carrier/4155550100`, ""},
			{XMLCurlRequest{DestinationNumber: "9911"}, `application="transfer" data="911 XML a.test"`, `application="bridge" data="[limit`},
			{XMLCurlRequest{DestinationNumber: "9011442071234567", TollAllow: "local,domestic"}, `name="outbound_barred"`, `sofia/gateway/`},
			{XMLCurlRequest{DestinationNumber: "2222"}, `number_translation_1`, `sofia/gateway/`},
		} {
			xml := ask(c.req)
			if !strings.Contains(xml, c.want) {
				t.Errorf("%+v: no %s", c.req, c.want)
			}
			if c.none != "" && strings.Contains(xml, c.none) {
				t.Errorf("%+v: has %s", c.req, c.none)
			}
			if strings.Contains(xml, routeMark) {
				t.Error("the mark must not reach the switch")
			}
		}
	}

	xml := ask(XMLCurlRequest{DestinationNumber: "4155550100"})
	kept := strings.Index(xml, `data="callsign_dialled=${destination_number}"`)
	if as := strings.Index(xml, `data="callsign_dialled_as=+`); kept < 0 || as < kept || as > strings.Index(xml, `application="transfer"`) {
		t.Error("what was dialled must be kept before the number is translated")
	}

	// A changed rule counts from the next call.
	h.DB.Model(&models.DefaultOutboundRoute{}).Where("name = ?", "us").Update("prepend_digits", "00")
	h.Cache.Flush()
	if !strings.Contains(ask(XMLCurlRequest{DestinationNumber: "+14155550100"}), `sofia/gateway/carrier/00+14155550100`) {
		t.Error("rules must follow a flush")
	}
}
