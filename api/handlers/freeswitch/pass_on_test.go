package freeswitch

import (
	"regexp"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

var passRE = regexp.MustCompile(`X-CallSign-Pass=([\w.-]+)`)

// A carrier's call to the wrong server goes on to its tenant's, once.
func TestCallPassedOn(t *testing.T) {
	t.Cleanup(func() { models.ShareLoad(""); models.SetCallPeers(nil) })
	models.ShareLoad("home")
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.Gateway{}, &models.RoutingGrant{})
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	h.DB.Create(&models.Gateway{GatewayName: "signed-in", Enabled: true, Register: true, Server: "other", CallerIDInFrom: true})
	if err := models.SignCalls("key", "salt"); err != nil {
		t.Fatal(err)
	}
	both := func(open bool) {
		models.SetCallPeers(map[string]models.CallPeer{"home": {Address: "10.0.0.1:5080", Open: open}, "other": {Address: "10.0.0.2:5080", Open: open}})
	}
	call := func(server string, req XMLCurlRequest) string {
		models.ShareLoad(server)
		if h.Cache == nil {
			h.Cache = xmlcache.New()
		}
		req.Context, req.CameIn = "public", true
		return h.handleDialplan(&req)
	}
	number := "15551234567"
	carrier := XMLCurlRequest{DestinationNumber: number, Gateway: "signed-in", CallerIDNumber: "+12125550100", Live: true}

	both(false)
	h.Cache = nil
	if xml := call("other", carrier); !strings.Contains(xml, "503 Service Unavailable") || strings.Contains(xml, "callsign: tenant on") {
		t.Errorf("home can't be reached:\n%s", xml)
	}
	both(true)
	var pass string
	for _, from := range []string{"new", "cached"} { // the way is worked out for each call
		xml := call("other", carrier)
		m := passRE.FindStringSubmatch(xml)
		if m == nil || !strings.Contains(xml, "sofia/external/15551234567@10.0.0.1:5080") || !strings.Contains(xml, "process_cdr=false") {
			t.Fatalf("%s:\n%s", from, xml)
		}
		pass = m[1]
	}
	shown := carrier
	shown.Live = false
	if xml := call("other", shown); passRE.MatchString(xml) {
		t.Error("someone looking at the dial plan is shown a pass")
	}

	h.Cache = nil
	arrives := carrier
	arrives.Gateway, arrives.Pass = "", pass
	xml := call("home", arrives)
	mark, route := strings.Index(xml, `data="callsign_gateway=signed-in"`), strings.Index(xml, "6000 XML a.test")
	if mark < 0 || route < mark || !strings.Contains(xml, `application="unset" data="sip_h_X-CallSign-Pass"`) {
		t.Errorf("at home:\n%s", xml)
	}
	arrives.Pass += "x"
	if xml := call("home", arrives); !strings.Contains(xml, "404 Not Found") {
		t.Errorf("a pass that was changed:\n%s", xml)
	}

	// Never on to a third.
	models.ShareLoad("home")
	h.DB.Model(&models.Tenant{}).Where("id = ?", tenant.ID).UpdateColumn("server", "third")
	h.Cache = nil
	arrives.Pass = pass
	if xml := call("home", arrives); !strings.Contains(xml, "503 Service Unavailable") || strings.Contains(xml, "sofia/") {
		t.Errorf("passed on twice:\n%s", xml)
	}

	// Out by a trunk that the other server is signed in to.
	models.ShareLoad("home")
	g := models.Gateway{GatewayName: "signed-in", Register: true, Server: "other"}
	out := XMLCurlRequest{DestinationNumber: "19005550100", Live: true, Pass: passRE.FindStringSubmatch(g.DialString("19005550100"))[1]}
	xml = call("other", out)
	if !strings.Contains(xml, "sofia/gateway/signed-in/19005550100") || strings.Contains(xml, "privacy") || !strings.Contains(xml, `application="unset" data="sip_h_X-CallSign-Pass"`) {
		t.Errorf("out:\n%s", xml)
	}
	out.PassHidden = true
	if xml := call("other", out); !strings.Contains(xml, `application="privacy" data="full"`) || !strings.Contains(xml, models.HiddenFrom) {
		t.Errorf("hidden:\n%s", xml)
	}
	out.DestinationNumber = "19005550199"
	if xml := call("other", out); !strings.Contains(xml, "404 Not Found") {
		t.Errorf("another number than the pass is for:\n%s", xml)
	}
	out.DestinationNumber = "19005550100"
	h.DB.Model(&models.Gateway{}).Where("gateway_name = ?", "signed-in").UpdateColumn("enabled", false)
	if xml := call("other", out); !strings.Contains(xml, "503") {
		t.Errorf("the trunk is off:\n%s", xml)
	}
}
