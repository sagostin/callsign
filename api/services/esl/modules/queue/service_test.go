package queue

import (
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"
)

func TestCallInAQueue(t *testing.T) {
	db := esltest.DB(t, &models.QueueVisit{}, &models.QueueCallback{}, &models.QueueAgent{}, &models.CallRecording{}, &models.CallRecord{})
	esltest.Create(t, db, &models.Queue{TenantID: 1, Name: "sales", Extension: "5000", Enabled: true, AnnounceSound: "hello.wav",
		ExitAction: models.DestVoicemail, ExitDestination: "1001"})
	svc := New()
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	call := func(to string, left esltest.Vars) ([]string, models.QueueVisit) {
		t.Helper()
		db.Where("1 = 1").Delete(&models.QueueVisit{})
		apps := esltest.Call(t, esltest.Vars{"Caller-Destination-Number": to}, func(app, _ string) esltest.Vars {
			if app == "callcenter" {
				return left
			}
			return nil
		}, svc.Handle)
		var v models.QueueVisit
		db.Limit(1).Find(&v)
		return apps, v
	}

	for _, c := range []struct {
		name    string
		left    esltest.Vars
		outcome string
		agent   string
		exits   bool
	}{
		{"answered", esltest.Vars{"Variable_cc_cause": "answered", "Variable_cc_agent": "1002%40a.test",
			"Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_answered_epoch": "130"}, models.VisitAnswered, "1002", false},
		{"hung up", esltest.Vars{"Variable_cc_cause": "cancel", "Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_canceled_epoch": "130", "Variable_cc_cancel_reason": "NONE"}, models.VisitAbandoned, "", false},
		{"waited too long", esltest.Vars{"Variable_cc_cause": "cancel", "Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_canceled_epoch": "130", "Variable_cc_cancel_reason": "TIMEOUT"}, models.VisitTimeout, "", true},
		{"nobody signed in", esltest.Vars{"Variable_cc_cause": "cancel", "Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_canceled_epoch": "130", "Variable_cc_cancel_reason": "NO_AGENT_TIMEOUT"}, models.VisitNoAgents, "", true},
		{"pressed a key", esltest.Vars{"Variable_cc_cause": "cancel", "Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_canceled_epoch": "130", "Variable_cc_cancel_reason": "EXIT_WITH_KEY"}, models.VisitLeft, "", false},
	} {
		apps, v := call("5000", c.left)
		if !esltest.Has(apps, "playback hello.wav") || !esltest.Has(apps, "callcenter "+models.SwitchQueueName("sales", "a.test")) {
			t.Errorf("%s: never joined: %q", c.name, apps)
		}
		if v.Outcome != c.outcome || v.Agent != c.agent || v.CallerNumber != "+14155550100" {
			t.Errorf("%s: visit %+v", c.name, v)
		}
		if esltest.Has(apps, "transfer vmdeposit-1001 XML a.test") != c.exits {
			t.Errorf("%s: %q", c.name, apps)
		}
		if v.WaitSec != 30 {
			t.Errorf("%s: waited %d s", c.name, v.WaitSec)
		}
	}

	// No queue there, or another tenant's.
	esltest.Create(t, db, &models.Tenant{Name: "B", Domain: "b.test", Enabled: true}, &models.Queue{TenantID: 2, Name: "theirs", Extension: "5001", Enabled: true})
	for _, to := range []string{"5001", "5999"} {
		if apps, v := call(to, nil); esltest.Has(apps, "callcenter") || !esltest.Has(apps, "hangup") || v.ID != 0 {
			t.Errorf("%s: %q", to, apps)
		}
	}
}
