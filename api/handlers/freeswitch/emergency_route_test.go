package freeswitch

import (
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestEmergencyRouteInDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	db := h.DB
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.EmergencyRoute{}, &models.Location{}, &models.EmergencyCall{}, &models.Bridge{}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"main", "site"} {
		db.Create(&models.Gateway{GatewayName: n, Enabled: true})
	}
	loc := models.Location{TenantID: tenant.ID, Name: "${system rm}"}
	db.Create(&loc)
	db.Create(&models.EmergencyRoute{Scope: "all", GatewayIDs: []uint{1}})
	db.Create(&models.EmergencyRoute{Scope: "location:1", TenantID: &tenant.ID, LocationID: &loc.ID, GatewayIDs: []uint{2}})
	db.Create(&models.Extension{TenantID: tenant.ID, Extension: "110", Domain: "a.test", Password: "x", Enabled: true})

	route := func(number, location string) string {
		return h.buildOutboundRoute(&XMLCurlRequest{Context: "a.test", DestinationNumber: number, Location: location, TollAllow: "none"})
	}
	if x := route("911", ""); !strings.Contains(x, "gateway/main/911") || strings.Contains(x, "gateway/site") {
		t.Error("no location:", x)
	}
	x := route("911", "1")
	site, main := strings.Index(x, "gateway/site/911"), strings.Index(x, "gateway/main/911")
	if site < 0 || main < site || strings.Contains(x, "system rm") {
		t.Error("from the site, with the wide route as its spare:", x)
	}
	if x := route("110", ""); x != "" {
		t.Error("extension 110:", x)
	}
	if x := route("+14155550100", "1"); strings.Contains(x, "gateway") {
		t.Error("an ordinary call:", x)
	}
}

// Emergency services call back from numbers that may be blocked or hidden.
func TestCallBlocksLiftAfterEmergency(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.EmergencyCall{})
	h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true, DestinationType: models.DestRingGroup, DestinationTarget: "1"})
	h.DB.Create(&models.CallBlock{TenantID: tenant.ID, MatchType: models.BlockAnonymous, Direction: models.BlockInbound, Action: "reject", Enabled: true})
	blocked := func() bool { return strings.Contains(inbound(h, "15551234567"), "call_block_") }
	if !blocked() {
		t.Error("blocked at first")
	}
	call := models.EmergencyCall{TenantID: tenant.ID, CallID: "a", Number: "911", StartedAt: time.Now().Add(-10 * time.Minute)}
	h.DB.Create(&call)
	if blocked() {
		t.Error("still blocked after an emergency call")
	}
	h.DB.Model(&call).Update("started_at", time.Now().Add(-61*time.Minute))
	if !blocked() {
		t.Error("blocked again an hour later")
	}
}
