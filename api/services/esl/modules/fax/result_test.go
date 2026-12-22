package fax

import (
	"testing"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

func ev(h map[string]string) *eventsocket.Event {
	e := &eventsocket.Event{Header: eventsocket.EventHeader{}}
	for k, v := range h {
		e.Header[k] = v
	}
	return e
}

func TestFaxResultFromEventsAndVars(t *testing.T) {
	var r faxResult
	r.addEvent(ev(map[string]string{"Event-Subclass": "spandsp::rxfaxnegociateresult", "Fax-Ecm-Used": "on", "Fax-T38-Status": "off", "Fax-Transfer-Rate": "14400"}))
	r.addEvent(ev(map[string]string{"Event-Subclass": "spandsp::rxfaxpageresult", "Fax-Document-Transferred-Pages": "1", "Fax-Bad-Rows": "0", "Fax-Encoding-Name": "T.6"}))
	r.addEvent(ev(map[string]string{"Event-Subclass": "spandsp::rxfaxpageresult", "Fax-Document-Transferred-Pages": "2", "Fax-Bad-Rows": "3"}))
	if r.outcome() != "partial" || r.TransferredPages != 2 || r.BadRows != 3 || !r.ECM || r.TransferRate != 14400 || r.Negotiations != 1 {
		t.Fatalf("after events: %+v", r)
	}
	// The completion's variables finish it; success only turns on.
	r.addVars(func(k string) string {
		return map[string]string{
			"Variable_fax_success": "1", "Variable_fax_result_code": "0", "Variable_fax_result_text": "OK",
			"Variable_fax_document_total_pages": "2", "Variable_fax_remote_station_id": "REMOTE", "Hangup-Cause": "NORMAL_CLEARING",
		}[k]
	})
	r.addVars(func(k string) string {
		if k == "Variable_fax_success" {
			return "0"
		}
		return ""
	})
	if r.outcome() != "success" || r.ResultText != "OK" || r.RemoteID != "REMOTE" || r.HangupCause != "NORMAL_CLEARING" || r.TotalPages != 2 {
		t.Fatalf("after vars: %+v", r)
	}
	if r.varsJSON() == "" || len(r.Pages) != 2 || r.pagesJSON() == "" {
		t.Fatal("JSON missing")
	}

	var none faxResult
	none.addVars(func(k string) string {
		return map[string]string{"Variable_fax_success": "0", "Variable_fax_result_text": "Disconnected after permitted retries"}[k]
	})
	if none.outcome() != "failure" {
		t.Fatal("zero pages should be a failure")
	}
}

func TestFaxSafe(t *testing.T) {
	if got := faxSafe(" Acme\r\nInc\x00 "); got != "AcmeInc" {
		t.Fatalf("%q", got)
	}
}
