package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"
)

func TestTenantLeg(t *testing.T) {
	legs, _ := parsePanelLegs(`{"rows":[` + strings.Join([]string{
		leg("trunk", "a", "sofia/external/+1555@x", "inbound", "ACTIVE", "", "public"),
		leg("mine", "a", "sofia/internal/1003@x", "outbound", "ACTIVE", "1003@one.test", "one.test"),
		leg("theirs", "a", "sofia/internal/1003@y", "outbound", "ACTIVE", "1003@two.test", "two.test"),
		leg("else", "b", "sofia/external/+1666@x", "inbound", "ACTIVE", "", "public"),
	}, ",") + `]}`)
	for id, want := range map[string]bool{"trunk": true, "mine": true, "theirs": false, "else": false, "none": false} {
		if got := tenantLeg(legs, id, "one.test"); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

func TestDialled(t *testing.T) {
	for in, want := range map[string]string{" +1 (555) 010-1234 ": "+15550101234", "1002": "1002", "*5801": "*5801", "020 7946 0000": "02079460000", "1002 XML two.test": "1002 XML two.test"} {
		if got := dialled(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPanelParties(t *testing.T) {
	exts := []models.Extension{{ID: 1, Extension: "1003", EffectiveCallerIDName: "Cara"}}
	legs, _ := parsePanelLegs(`{"rows":[` + strings.Join([]string{
		leg("in", "in", "sofia/external/+1555@x", "inbound", "ACTIVE", "", "public"),
		leg("loop", "in", "loopback/1003-a", "outbound", "ACTIVE", "1003@one.test", "one.test"),
		leg("ext", "in", "sofia/internal/d_aa@x", "outbound", "RINGING", "d_aa@one.test", "one.test"),
		leg("out", "in", "sofia/external/+1666@x", "outbound", "HELD", "", "public"),
	}, ",") + `]}`)
	_, calls := operatorPanel(exts, map[string][]uint{"d_aa": {1}}, nil, legs, "one.test", time.Unix(1065, 0), true)
	got, _ := json.Marshal(calls[0].Parties)
	want := `[{"uuid":"in","name":"N in","number":"num-in","up":true},{"uuid":"ext","name":"Cara","number":"1003","extension":"1003","up":false},{"uuid":"out","number":"now","up":true}]`
	if string(got) != want {
		t.Errorf("%s", got)
	}
}

func TestPanelListener(t *testing.T) {
	exts := []models.Extension{{ID: 1, Extension: "1002"}, {ID: 2, Extension: "1003"}}
	mine := leg("c", "a", "sofia/internal/1002@x", "outbound", "ACTIVE", "1002@one.test", "one.test")
	listen := strings.TrimSuffix(leg("l", "l", "sofia/internal/1003@x", "outbound", "ACTIVE", "1003@one.test", "one.test"), "}") +
		`,"application":"eavesdrop","application_data":"c"}`
	legs, _ := parsePanelLegs(`{"rows":[` + mine + "," + listen + `]}`)
	_, calls := operatorPanel(exts, nil, nil, legs, "one.test", time.Unix(1065, 0), true)
	got := ""
	for _, c := range calls {
		got += c.UUID + ":" + c.ListeningTo + " "
	}
	if got != "c: l:1002 " {
		t.Error(got)
	}
}

// parkSwitch answers for a caller talking to 1001.
type parkSwitch struct {
	sent []string
	fail bool
}

func (f *parkSwitch) API(cmd string) (string, error) {
	f.sent = append(f.sent, cmd)
	switch {
	case strings.HasPrefix(cmd, "uuid_dump them"):
		return `{"Unique-ID":"them","Answer-State":"answered","Caller-Caller-ID-Number":"+15550101","variable_bridge_uuid":"mine"}`, nil
	case strings.HasPrefix(cmd, "uuid_dump mine"):
		return `{"Unique-ID":"mine","Answer-State":"answered","variable_user_name":"1001","variable_sip_from_user":"1001"}`, nil
	case strings.HasPrefix(cmd, "uuid_dump ringing"):
		return `{"Unique-ID":"ringing","Answer-State":"ringing"}`, nil
	case strings.HasPrefix(cmd, "uuid_dump waiting"):
		return `{"Unique-ID":"waiting","Answer-State":"answered"}`, nil
	case f.fail && strings.HasPrefix(cmd, "uuid_transfer"):
		return "-ERR no", nil
	}
	return "+OK", nil
}

func TestParkLeg(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.Extension{}, &models.ParkSlot{}, &models.CallEvent{}, &models.MediaFile{})
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	f := &parkSwitch{fail: true}
	if _, err := esl.ParkLeg(db, f, 1, "one.test", "them", "admin"); err == nil {
		t.Fatal("no error")
	}
	var taken int64
	if db.Model(&models.ParkSlot{}).Where("is_occupied = ?", true).Count(&taken); taken != 0 {
		t.Errorf("%d slots stay taken after a refusal", taken)
	}
	f = &parkSwitch{}
	slot, err := esl.ParkLeg(db, f, 1, "one.test", "them", "admin")
	if err != nil {
		t.Fatal(err)
	}
	sent := strings.Join(f.sent, "\n")
	if slot.SlotNumber != 1 || !strings.Contains(sent, "uuid_transfer them 'valet_park:one.test 1' inline\nuuid_kill mine") {
		t.Errorf("slot %d\n%s", slot.SlotNumber, sent)
	}
	var row models.ParkSlot
	if db.First(&row); row.ParkedBy != "1001" || row.CallerIDNumber != "+15550101" || row.CallUUID != "them" {
		t.Errorf("%+v", row)
	}
	if _, err := esl.ParkLeg(db, f, 1, "one.test", "them", ""); err != esl.ErrAlreadyParked {
		t.Errorf("again: %v", err)
	}
	if _, err := esl.ParkLeg(db, f, 1, "one.test", "ringing", ""); err != esl.ErrNotParkable {
		t.Errorf("ringing: %v", err)
	}
}

func TestMonitorExtensions(t *testing.T) {
	db := newTestDB(t, &models.Extension{}, &models.ExtensionProfile{})
	yes := models.ExtensionProfile{TenantID: 1, Name: "Leads"}
	yes.Permissions.Monitor = true
	no := models.ExtensionProfile{TenantID: 1, Name: "Staff"}
	db.Create(&yes)
	db.Create(&no)
	for _, e := range []models.Extension{
		{Extension: "1", MonitorCalls: true}, {Extension: "2"}, {Extension: "3", ProfileID: &yes.ID},
		{Extension: "4", ProfileID: &no.ID, MonitorCalls: true},
	} {
		e.TenantID, e.Enabled = 1, true
		db.Create(&e)
	}
	exts, err := models.MonitorExtensions(db, 1)
	got := ""
	for _, e := range exts {
		got += e.Extension + " "
	}
	if err != nil || got != "1 3 " {
		t.Errorf("%q, %v", got, err)
	}
}

func TestMoveQueueCaller(t *testing.T) {
	db := newTestDB(t, &models.QueueVisit{})
	db.Create(&models.QueueVisit{TenantID: 1, CallUUID: "waiting", JoinedAt: time.Now().Add(-30 * time.Second)})
	outcome := func() models.QueueVisit {
		var v models.QueueVisit
		db.First(&v)
		return v
	}
	f := &parkSwitch{fail: true}
	if err := esl.MoveLeg(db, f, 1, "waiting", "1001", "one.test", nil); err == nil || outcome().Outcome != "" {
		t.Errorf("refused: %v, %+v", err, outcome())
	}
	f = &parkSwitch{}
	if err := esl.MoveLeg(db, f, 1, "waiting", "1001", "one.test", nil); err != nil {
		t.Fatal(err)
	}
	if last := f.sent[len(f.sent)-1]; last != "uuid_transfer waiting 1001 XML one.test" {
		t.Error(last)
	}
	// What the queue module and the call record then say doesn't change it.
	models.CloseQueueVisit(db, 1, "waiting", models.QueueVisitEnd{Joined: 100, Ended: 130, Reason: "BREAK_OUT"})
	if v := outcome(); v.Outcome != models.VisitMoved || v.WaitSec < 29 || v.WaitSec > 32 {
		t.Errorf("%+v", v)
	}
}
