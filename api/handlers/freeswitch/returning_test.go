package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestReturningCallersComeAfterBlocksAndRules(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	n := models.Destination{TenantID: tenant.ID, DestinationNumber: "+15551234567", Enabled: true,
		DestinationType: models.DestRingGroup, DestinationTarget: "1",
		CallerRules: []models.CallerRule{{Name: "VIP", Callers: []string{"+15125550188"}, DestinationType: models.DestExtension, DestinationTarget: "1001"}}}
	h.DB.Create(&n)
	h.DB.Create(&models.CallBlock{TenantID: tenant.ID, Number: "+15550000000", MatchType: "exact", Action: "busy", Enabled: true})
	if xml := inbound(h, "15551234567"); strings.Contains(xml, models.ReturningVar) {
		t.Fatalf("off, but there:\n%s", xml)
	}
	h.DB.Model(&n).Update("return_hours", 24)
	xml := inbound(h, "15551234567")
	if strings.Count(xml, models.ReturningVar+"=1") != 1 {
		t.Fatalf("want it once:\n%s", xml)
	}
	at := strings.Index(xml, models.ReturningVar)
	if at < strings.Index(xml, "call_block_") || at < strings.Index(xml, "caller_rule_1") || at > strings.LastIndex(xml, "6000 XML a.test") {
		t.Fatalf("out of order:\n%s", xml)
	}
}
