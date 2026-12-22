package models

import "testing"

func TestCallDirectionOf(t *testing.T) {
	for _, c := range []struct {
		callDir, context, gw, bridged, caller, dest string
		want                                        CallDirection
	}{
		{"inbound", "pbx.test", "", "", "1005", "1001", CallDirectionInbound},
		{"", "public", "", "", "1005", "+15557770004", CallDirectionInbound},
		{"", "pbx.test", "carrier", "", "1005", "14155550100", CallDirectionOutbound},
		{"", "pbx.test", "", "sofia/gateway/carrier/1415", "1005", "x", CallDirectionOutbound},
		{"", "pbx.test", "", "", "1005", "+442071234567", CallDirectionOutbound}, // barred: no gateway
		{"", "pbx.test", "", "", "1005", "1002", CallDirectionLocal},
		{"", "pbx.test", "", "", "1005", "*69", CallDirectionLocal},
		{"", "", "", "", "15551118888", "15557770005", CallDirectionInbound}, // old row: no context
		{"", "pbx.test", "", "", "15551118888", "15557770005", CallDirectionOutbound},
	} {
		if got := CallDirectionOf(c.callDir, c.context, c.gw, c.bridged, c.caller, c.dest); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestRepairCallRecords(t *testing.T) {
	db := newCountryTestDB(t)
	if err := db.AutoMigrate(&CallRecord{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&CallRecord{TenantID: 1, DestinationNumber: " 442071234567", CallerIDNumber: "1005", Direction: CallDirectionInbound, Context: "pbx.test"})
	db.Create(&CallRecord{TenantID: 1, DestinationNumber: "1001", CallerIDNumber: "1005", Direction: CallDirectionInbound, Context: "pbx.test"})
	db.Create(&CallRecord{TenantID: 1, DestinationNumber: "+15557770004", CallerIDNumber: " 14155550100", Direction: CallDirectionInbound, Context: "public"})
	db.Create(&CallRecord{TenantID: 1, DestinationNumber: "15557770005", CallerIDNumber: "15551118888", Direction: CallDirectionOutbound})
	if err := RepairCallRecords(db); err != nil {
		t.Fatal(err)
	}
	var rs []CallRecord
	db.Order("id").Find(&rs)
	if rs[0].DestinationNumber != "+442071234567" || rs[0].Direction != CallDirectionOutbound {
		t.Errorf("outside call: %q %s", rs[0].DestinationNumber, rs[0].Direction)
	}
	if rs[1].Direction != CallDirectionLocal {
		t.Errorf("extension call: %s", rs[1].Direction)
	}
	if rs[2].CallerIDNumber != "+14155550100" || rs[2].Direction != CallDirectionInbound {
		t.Errorf("inbound call: %q %s", rs[2].CallerIDNumber, rs[2].Direction)
	}
	if rs[3].Direction != CallDirectionInbound {
		t.Errorf("old inbound row without context: %s", rs[3].Direction)
	}
}
