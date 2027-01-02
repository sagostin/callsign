package freeswitch

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/events"

	"github.com/google/uuid"
)

// An outside call through a route: the record gets the route, its class,
// the account code and hold time, and cdr.created goes to subscribers.
func TestCDRBillingFieldsAndEvent(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.AutoMigrate(&models.EventSubscription{}, &models.EventOutbox{}, &models.CallNote{})
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)
	all := models.EventSubscription{TenantID: acme.ID, ConnectorID: 1, Events: []string{"cdr.*"}, Enabled: true}
	outside := models.EventSubscription{TenantID: acme.ID, ConnectorID: 1, Events: []string{"cdr.created"}, ExternalCallsOnly: true, Enabled: true}
	h.DB.Create(&all)
	h.DB.Create(&outside)

	// Written while the call was going on.
	if err := h.DB.Create(&models.CallNote{TenantID: acme.ID, CallUUID: uuid.MustParse("3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e91"),
		Result: "Sold", Note: "Two chairs", By: "Ann (1001)", Version: 1}).Error; err != nil {
		t.Fatal(err)
	}

	out := strings.NewReplacer(
		"<destination_number>1002</destination_number>", "<destination_number>%2B12125550199</destination_number>"+
			"<sip_gateway_name>carrier-a</sip_gateway_name><callsign_route>US%20long%20distance</callsign_route>"+
			"<callsign_route_class>premium</callsign_route_class><accountcode>2104</accountcode>"+
			"<hold_accum_seconds>12</hold_accum_seconds>",
		"3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90", "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e91",
		"<destination_number>1002</destination_number>\n      <context>", "<destination_number>+12125550199</destination_number>\n      <context>",
	).Replace(sampleCDR)
	if code := postCDR(t, h, "cdr="+url.QueryEscape(out), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	var r models.CallRecord
	h.DB.Where("uuid = ?", "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e91").First(&r)
	if r.Direction != models.CallDirectionOutbound || r.CallClass != "premium" || r.AccountCode != "2104" ||
		r.HoldSeconds != 12 || r.OutboundRoute != "US long distance" || r.GatewayName != "carrier-a" {
		t.Fatalf("record %+v", r)
	}
	var rows []models.EventOutbox
	h.DB.Find(&rows)
	if len(rows) != 1 || rows[0].Type != events.CDRCreated || rows[0].Internal {
		t.Fatalf("outbox %+v", rows)
	}
	var env struct {
		Data cdrEvent
	}
	json.Unmarshal([]byte(rows[0].Envelope), &env)
	d := env.Data
	if d.CallID != r.UUID.String() || d.Direction != "outbound" || d.CallClass != "premium" || d.Billsec != 60 ||
		d.HoldSeconds != 12 || d.AccountCode != "2104" || d.Outcome != models.CallAnswered || d.To != "+12125550199" ||
		d.Gateway != "carrier-a" || d.OutboundRoute != "US long distance" || d.AnsweredAt == nil ||
		d.Result != "Sold" || d.Note != "Two chairs" || d.NoteBy != "Ann (1001)" {
		t.Fatalf("event %+v", d)
	}

	// An internal call: only the subscription without the filter takes it.
	if code := postCDR(t, h, "cdr="+url.QueryEscape(sampleCDR), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	h.DB.Order("id").Find(&rows)
	if len(rows) != 2 || !rows[1].Internal {
		t.Fatalf("internal outbox %+v", rows)
	}
	if !events.Takes(all, events.CDRCreated, nil, true) || events.Takes(outside, events.CDRCreated, nil, true) ||
		!events.Takes(outside, events.CDRCreated, nil, false) {
		t.Fatal("external calls only filter")
	}
	h.DB.Model(&all).Update("enabled", false)
	h.DB.Where("1 = 1").Delete(&models.EventOutbox{})
	postCDR(t, h, "cdr="+url.QueryEscape(strings.ReplaceAll(sampleCDR, "8e90", "8e92")), "application/x-www-form-urlencoded")
	var n int64
	h.DB.Model(&models.EventOutbox{}).Count(&n)
	if n != 0 {
		t.Fatal("an internal call queued for an outside-calls-only subscription")
	}
}
