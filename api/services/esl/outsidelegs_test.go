package esl

import (
	"testing"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

func TestOutsideLegOf(t *testing.T) {
	pick := models.OutboundPick{Number: "+442079460958", Country: models.CountryByCode("US")}
	h := eventsocket.EventHeader{"Unique-Id": "leg", "Channel-Call-Uuid": "call", "Call-Direction": "outbound", "Event-Date-Timestamp": "1700000000000000",
		"Variable_" + models.OutsideVar: pick.CarrierVars("", 3, "1001")[len(models.OutsideVar)+1:]}
	leg, ok := outsideLegOf("CHANNEL_ANSWER", &eventsocket.Event{Header: h})
	if !ok || leg.Call.LegID != "leg" || leg.Call.CallID != "call" || leg.Call.Extension != "1001" || !leg.Call.Abroad || !leg.Answered || leg.Ended || leg.At.Unix() != 1700000000 {
		t.Errorf("%v %+v", ok, leg)
	}
	h["Call-Direction"] = "inbound"
	if _, ok := outsideLegOf("CHANNEL_ANSWER", &eventsocket.Event{Header: h}); ok {
		t.Error("the caller's own leg isn't one to a carrier")
	}
}
