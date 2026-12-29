package freeswitch

import (
	"strings"
	"testing"
	"time"

	"callsign/models"
)

func TestAccountCodeInDialplan(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	db := h.DB
	if err := db.AutoMigrate(&models.DefaultOutboundRoute{}, &models.Gateway{}, &models.Tenant{}, &models.RoutingGrant{}, &models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{}); err != nil {
		t.Fatal(err)
	}
	gw := models.Gateway{GatewayName: "carrier", Enabled: true}
	db.Create(&gw)
	db.Create(&models.DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15, GatewayID: gw.ID, NeedsCode: true, Tags: []string{"sat"}, Enabled: true})
	const number = "+12125550100"
	code := models.AccountCode{TenantID: tenant.ID, Name: "Matter", Tags: []string{"sat"}, Enabled: true}

	check := func(name string, req XMLCurlRequest, has string, hasnt ...string) {
		t.Helper()
		req.Context, req.DestinationNumber, req.ChannelUUID = "a.test", number, "call-1"
		xml := h.buildOutboundRoute(&req)
		if !strings.Contains(xml, has) {
			t.Errorf("%s: no %q in\n%s", name, has, xml)
		}
		for _, s := range hasnt {
			if strings.Contains(xml, s) {
				t.Errorf("%s: %q in\n%s", name, s, xml)
			}
		}
	}
	const asks, barred = "callsign_app=accountcode", "OUTGOING_CALL_BARRED"
	check("no codes to enter", XMLCurlRequest{}, barred, asks, "bridge")
	db.Create(&code)
	pass := models.CodePass("call-1", number, &code)
	check("asks", XMLCurlRequest{ChannelName: "sofia/internal/1001"}, asks, `application="bridge"`)
	check("which codes", XMLCurlRequest{}, "callsign_code_tags=sat")
	check("refused if CallSign can't be reached", XMLCurlRequest{}, barred)
	check("a made-up pass", XMLCurlRequest{CodePass: "1.abc"}, asks, `application="bridge"`)
	check("a pass for another call", XMLCurlRequest{CodePass: models.CodePass("call-2", number, &code)}, asks, `application="bridge"`)
	check("with a code", XMLCurlRequest{CodePass: pass}, `application="bridge"`, asks)
	check("rings until the far end answers", XMLCurlRequest{CodePass: pass}, "ignore_early_media=true")
	db.Model(&models.DefaultOutboundRoute{}).Where("name = ?", "world").Updates(map[string]interface{}{"any_code": true, "code_min": 4})
	db.Delete(&code)
	check("takes any code", XMLCurlRequest{}, "callsign_code_any=4-20", `application="bridge"`)
	check("one was entered", XMLCurlRequest{CodePass: models.CodePass("call-1", number, &models.AccountCode{Entered: true})}, `application="bridge"`, asks)
	check("and rings until the far end answers", XMLCurlRequest{CodePass: models.CodePass("call-1", number, &models.AccountCode{Entered: true})}, "ignore_early_media=true")
	check("someone calling in", XMLCurlRequest{Inbound: true}, barred, asks)
	check("a group's outside member", XMLCurlRequest{ChannelName: "loopback/x-b"}, barred, asks)
	check("an attended transfer's second call", XMLCurlRequest{ChannelName: "loopback/x-b", ByPerson: "true"}, asks)
}

// The caller is answered to be asked; the call counts from the far end.
func TestAccountCodeCallRecord(t *testing.T) {
	h, _ := newDialplanTestHandler(t)
	start := time.Unix(1700000000, 0)
	x := &XMLCDRData{}
	v := &x.Variables
	v.StartEpoch, v.AnswerEpoch, v.EndEpoch, v.Billsec, v.AnswerMsec, v.CodeAsked = "1700000000", "1700000000", "1700000060", "60", "100", "true"
	if r := h.xmlToCallRecord(x); r.AnswerTime != nil || r.BillableSec != 0 || r.PDDMs != 0 {
		t.Errorf("nobody answered: answer %v, %d s billed, delay %d", r.AnswerTime, r.BillableSec, r.PDDMs)
	}
	v.BridgeEpoch = "1700000025"
	if r := h.xmlToCallRecord(x); r.AnswerTime == nil || !r.AnswerTime.Equal(start.Add(25*time.Second)) || r.BillableSec != 35 {
		t.Errorf("answered after 25 s: answer %v, %d s billed", r.AnswerTime, r.BillableSec)
	}
	v.CodeAsked = ""
	if r := h.xmlToCallRecord(x); r.BillableSec != 60 || r.PDDMs != 100 {
		t.Errorf("another call: %d s billed", r.BillableSec)
	}
}
