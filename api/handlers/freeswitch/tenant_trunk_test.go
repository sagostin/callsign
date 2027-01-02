package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/trunks"
	"callsign/services/xmlcache"
)

// A tenant's own trunk brings calls to that tenant's numbers and nothing else.
func TestCallsByTenantTrunk(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	if err := h.DB.AutoMigrate(&models.Gateway{}, &models.RoutingGrant{}, &models.ACL{}, &models.ACLNode{}); err != nil {
		t.Fatal(err)
	}
	other := uint(2)
	for i, n := range []string{"+15551234567", "+15557654321"} {
		h.DB.Create(&models.Destination{TenantID: uint(i + 1), DestinationNumber: n, Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: []string{"1", "2"}[i]})
	}
	h.DB.Create(&models.RoutingGrant{TenantID: tenant.ID, Kind: models.GrantOwnTrunks, TargetID: 1})
	h.DB.Create(&models.Gateway{GatewayName: "ours", ProfileName: "external", TenantID: &tenant.ID, ByTenant: true, Enabled: true, Proxy: "8.8.1.1",
		Transport: "tcp", Context: "b.test", Extension: "1001", InboundFrom: "203.0.113.0/28"})
	h.DB.Create(&models.Gateway{GatewayName: "theirs", ProfileName: "external", TenantID: &other, ByTenant: true, Enabled: true, Proxy: "8.8.2.2"})
	h.DB.Create(&models.Gateway{GatewayName: "house", ProfileName: "external", Enabled: true, Proxy: "8.8.3.3", Context: "public",
		SIPHeaders: []models.SIPHeader{{Name: "X-Token", Value: `a&"b`}}})
	h.Trunks = trunks.New(h.DB, nil, h.Cache.Flush)
	if err := h.Trunks.Sync(); err != nil {
		t.Fatal(err)
	}

	call := func(from, gw, context, number string) string {
		return h.handleDialplan(&XMLCurlRequest{CameIn: true, SourceIP: from, Gateway: gw, Context: context, DestinationNumber: number})
	}
	const mine, theirs = "+15551234567", "+15557654321"
	for _, c := range []struct {
		from, gw, context, number string
		ok                        bool
	}{
		{"8.8.3.3", "", "public", theirs, true}, // cached for the others
		{"8.8.3.3", "house", "public", mine, true},
		{"8.8.1.1", "", "public", mine, true},
		{"8.8.1.1", "ours", "public", mine, true},
		{"203.0.113.3", "", "public", mine, true},
		{"8.8.1.1", "", "public", theirs, false},
		{"8.8.1.1", "house", "public", theirs, false},
		{"8.8.1.1", "theirs", "public", theirs, false},
		{"8.8.3.3", "ours", "public", theirs, false},
		{"8.8.1.1", "", "public", "+15550009999", false},
		{"8.8.1.1", "", "b.test", "6999", false},
		{"8.8.1.1", "", "a.test", "6000", false},
		{"8.8.9.9", "theirs", "public", mine, false}, // not allowed, still names tenant 2
	} {
		if got := !strings.Contains(call(c.from, c.gw, c.context, c.number), "not_a_number_here"); got != c.ok {
			t.Errorf("%+v: let through %v", c, got)
		}
	}
	// Once in the tenant, or signed in, or placed by the switch: as before.
	for _, r := range []XMLCurlRequest{
		{CameIn: true, SourceIP: "8.8.1.1", InTenant: "1", Context: "a.test", DestinationNumber: "6000"},
		{SourceIP: "8.8.1.1", Context: "a.test", DestinationNumber: "6000"},
	} {
		if strings.Contains(h.handleDialplan(&r), "not_a_number_here") {
			t.Errorf("%+v refused", r)
		}
	}

	xml := h.handleDirectoryGateways(&XMLCurlRequest{Profile: "external"})
	for want, n := range map[string]int{`name="ours"`: 1, `name="theirs"`: 0, `name="house"`: 1, `name="register-transport" value="tcp"`: 1, `value="b.test"`: 0,
		`<variable name="sip_h_X-Token" value="a&amp;&#34;b" direction="outbound"/>`: 1, `<variables>`: 1, `value="auto_to_user"`: 1} {
		if got := strings.Count(xml, want); got != n {
			t.Errorf("gateways: %d of %s, want %d in\n%s", got, want, n, xml)
		}
	}
	// A trunk with a username answers challenges for its host's realm.
	h.DB.Model(&models.Gateway{}).Where("gateway_name = ?", "house").Updates(map[string]any{"username": "acct", "proxy": "sip.carrier.example:5080"})
	if xml := h.handleDirectoryGateways(&XMLCurlRequest{Profile: "external"}); !strings.Contains(xml, `name="realm" value="sip.carrier.example"`) || strings.Count(xml, `name="gw-auth-acl" value="providers"`) != 1 {
		t.Errorf("no realm or list:\n%s", xml)
	}
	h.DB.Model(&models.Gateway{}).Where("gateway_name = ?", "house").Updates(map[string]any{"username": "", "proxy": "8.8.3.3"})
	// A provider's trunk that signs in is called at its username too.
	h.DB.Model(&models.Gateway{}).Where("gateway_name = ?", "house").UpdateColumn("register", true)
	if xml := h.handleDirectoryGateways(&XMLCurlRequest{Profile: "external"}); strings.Count(xml, `value="auto_to_user"`) != 2 {
		t.Errorf("the number called on a trunk that signs in:\n%s", xml)
	}
	// The access list has the trunk, whether or not the provider keeps one.
	acl := func() string { return h.buildACLConfig() }
	if x := acl(); strings.Count(x, `name="providers"`) != 1 || !strings.Contains(x, `cidr="8.8.1.1/32"`) || !strings.Contains(x, `cidr="203.0.113.0/28"`) || strings.Contains(x, "8.8.2.2") {
		t.Errorf("no list kept: %s", x)
	}
	h.DB.Create(&models.ACL{Name: "providers", Default: "deny", Enabled: true})
	if x := acl(); strings.Count(x, `name="providers"`) != 1 || !strings.Contains(x, `cidr="8.8.1.1/32"`) {
		t.Errorf("list kept: %s", x)
	}
}
