package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

// A server that shares the load answers only for its own tenants.
func TestTenantOnAnotherServer(t *testing.T) {
	t.Cleanup(func() { models.ShareLoad("") })
	models.ShareLoad("here")
	h, tenant := newDialplanTestHandler(t)
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	h.DB.AutoMigrate(&models.ExtensionProfile{}, &models.ClassOfService{}, &models.VoicemailBox{}, &models.Device{}, &models.ClientRegistration{})
	phone := func() string {
		h.Cache = xmlcache.New()
		return h.handleDirectoryUser(&XMLCurlRequest{Section: "directory", User: "1001", Domain: "a.test"})
	}
	if !strings.Contains(phone(), `id="1001"`) {
		t.Fatalf("its own tenant's phone: %s", phone())
	}
	if xml := inbound(h, "15551234567"); !strings.Contains(xml, "6000 XML a.test") {
		t.Fatal(xml)
	}

	models.ShareLoad("there")
	if xml := phone(); strings.Contains(xml, "1001") {
		t.Errorf("a phone signs in at the wrong server: %s", xml)
	}
	// 503 rather than 404: the carrier tries the next address.
	if xml := inbound(h, "15551234567"); !strings.Contains(xml, "503 Service Unavailable") || strings.Contains(xml, "6000 XML") {
		t.Error(xml)
	}
	if xml := h.buildSingleDialplan(&XMLCurlRequest{Context: "a.test", DestinationNumber: "6000"}); strings.Contains(xml, "bridge") {
		t.Error(xml)
	}
}
