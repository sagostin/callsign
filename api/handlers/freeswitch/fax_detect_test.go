package freeswitch

import (
	"strconv"
	"strings"
	"testing"

	"callsign/models"
)

// A number with fax detection answers, listens for fax tones, then goes
// on to its destination; a fax is sent to the tenant's own fax box.
func TestFaxDetectDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	h.DB.AutoMigrate(&models.FaxBox{})
	box := models.FaxBox{TenantID: tenant.ID, Name: "Office fax", DID: "1", Enabled: true}
	h.DB.Create(&box)
	theirs := models.FaxBox{TenantID: tenant.ID + 1, Name: "Theirs", DID: "2", Enabled: true}
	h.DB.Create(&theirs)

	num := func(number string, typ, target string, detect *uint) {
		h.DB.Create(&models.Destination{TenantID: tenant.ID, DestinationNumber: number, DestinationType: typ,
			DestinationTarget: target, FaxDetectBoxID: detect, Enabled: true, Context: "public"})
	}
	num("+15550001", models.DestExtension, "1001", &box.ID)
	num("+15550002", models.DestExtension, "1001", nil)
	num("+15550003", models.DestExtension, "1001", &theirs.ID)
	num("+15550004", models.DestFaxBox, strconv.Itoa(int(box.ID)), &box.ID)

	xml := inbound(h, "+15550001")
	start := strings.Index(xml, `application="spandsp_start_fax_detect"`)
	want := `data="transfer &#39;faxbox-` + strconv.Itoa(int(box.ID)) + ` XML a.test&#39; 6"`
	if start < 0 || !strings.Contains(xml, want) {
		t.Fatalf("no fax detection (want %s):\n%s", want, xml)
	}
	answer := strings.Index(xml, `application="answer"`)
	sleep := strings.Index(xml, `application="sleep" data="5000"`)
	stop := strings.Index(xml, `application="spandsp_stop_fax_detect"`)
	route := strings.LastIndex(xml, `1001`)
	if !(answer >= 0 && answer < start && start < sleep && sleep < stop && stop < route) {
		t.Fatalf("answer, detect, wait, stop, then the destination:\n%s", xml)
	}
	for _, n := range []string{"+15550002", "+15550003", "+15550004"} {
		if x := inbound(h, n); strings.Contains(x, "spandsp_start_fax_detect") {
			t.Fatalf("%s should have no fax detection:\n%s", n, x)
		}
	}
}
