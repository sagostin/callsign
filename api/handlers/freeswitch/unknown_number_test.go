package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/xmlcache"
)

// Calls in to numbers no tenant has run the provider's plans for them, and
// nobody else's.
func TestUnknownNumberPlans(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.Cache = xmlcache.New()
	if err := h.DB.AutoMigrate(&models.Tenant{}, &models.Dialplan{}, &models.DialplanDetail{}); err != nil {
		t.Fatal(err)
	}
	add := func(name, context string, tenantID *uint, order int, enabled bool) {
		p := models.Dialplan{DialplanName: name, DialplanContext: context, TenantID: tenantID, DialplanOrder: order, Enabled: true, Details: []models.DialplanDetail{
			{DetailType: "condition", ConditionField: "destination_number", ConditionExpression: "^.*$", DetailOrder: 10, Enabled: true},
			{DetailType: "action", ActionApplication: "hangup", DetailOrder: 20, Enabled: true}}}
		if err := h.DB.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		if !enabled {
			h.DB.Model(&p).Update("enabled", false)
		}
	}
	ask := func() string {
		h.Cache.Flush()
		return h.handleDialplan(&XMLCurlRequest{Context: "public", DestinationNumber: "+15559990000"})
	}
	add("theirs", "public", &tenant.ID, 1, true)
	add("in_calls", "${domain_name}", nil, 2, true)
	add("first", "global", nil, 3, true)
	add("off", "public", nil, 4, false)
	if xml := ask(); xml != "" {
		t.Errorf("something else ran: %s", xml)
	}
	add("second", "public", nil, 20, true)
	add("lost", "public", nil, 10, true)
	xml := ask()
	a, b := strings.Index(xml, `name="lost"`), strings.Index(xml, `name="second"`)
	if a < 0 || b < a || strings.Count(xml, "<extension ") != 2 {
		t.Errorf("want lost, then second: %s", xml)
	}
}
