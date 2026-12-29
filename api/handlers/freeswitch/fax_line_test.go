package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

// A fax line's call to an outside number goes to the fax module after the
// call-class check and before the route's own bridge; the directory marks
// the line's calls.
func TestFaxLineRouting(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.ExtensionProfile{})
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	h.DB.Create(&gw)
	h.DB.Create(&models.DefaultOutboundRoute{Name: "premium", GatewayID: gw.ID, DigitPrefix: "+1900", DigitMin: 11, DigitMax: 11, TollAllow: "premium", Enabled: true})

	xml := h.buildOutboundRoute(&XMLCurlRequest{Context: "a.test", DestinationNumber: "+19005550100"})
	fax := strings.Index(xml, `field="${callsign_fax_line}"`)
	if fax < 0 || !strings.Contains(xml, `data="fax_mode=bridge_out"`) || !strings.Contains(xml, `data="callsign_app=fax"`) ||
		!strings.Contains(xml, `data="domain_name=a.test"`) {
		t.Fatalf("fax line step missing:\n%s", xml)
	}
	if fax < strings.Index(xml, `data="OUTGOING_CALL_BARRED"`) || fax > strings.Index(xml, `application="bridge"`) {
		t.Fatalf("fax line step must come after the call-class check and before the bridge:\n%s", xml)
	}
	if !strings.Contains(xml[fax:], `break="on-true"`) {
		t.Fatal("fax line step must stop the route for fax lines only")
	}

	var b strings.Builder
	ext := models.Extension{Extension: "1009"}
	writeFaxLine(&b, &ext)
	if b.String() != "" {
		t.Fatal("not a fax line")
	}
	ext.FaxLine = true
	writeFaxLine(&b, &ext)
	if !strings.Contains(b.String(), `name="callsign_fax_line" value="1009"`) {
		t.Fatal(b.String())
	}
}
