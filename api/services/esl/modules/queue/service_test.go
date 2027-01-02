package queue

import (
	"strings"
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

// Priority is a head start, a skill another queue on the switch, and the
// survey comes after the agent hung up, once in a while.
func TestPrioritySkillAndSurvey(t *testing.T) {
	db := esltest.DB(t, &models.QueueVisit{}, &models.QueueCallback{}, &models.QueueAgent{}, &models.CallRecording{}, &models.CallRecord{}, &models.Extension{},
		&models.QueueSkill{}, &models.QueueSkillAgent{}, &models.CallSurvey{}, &models.CallEvent{})
	q := &models.Queue{TenantID: 1, Name: "sales", Extension: "5000", Enabled: true, SkillWait: 60}
	q.QueueSurvey = models.QueueSurvey{SurveyOn: true, SurveyDays: 30, SurveyQuestions: []models.SurveyQuestion{{Name: "Help", Sound: "one.wav"}, {Name: "Speed", Sound: "two.wav"}}}
	ann := &models.Extension{TenantID: 1, Extension: "1002", Enabled: true}
	esltest.Create(t, db, q, ann)
	esltest.Create(t, db, &models.QueueAgent{TenantID: 1, QueueID: q.ID, ExtensionID: ann.ID, AgentName: "1002@a.test"},
		&models.QueueSkill{TenantID: 1, Name: "Spanish"}, &models.QueueSkillAgent{TenantID: 1, SkillID: 1, ExtensionID: ann.ID}, &models.QueueSkill{TenantID: 1, Name: "Rare"})
	svc := New()
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	call := func(vars esltest.Vars) []string {
		t.Helper()
		if vars["Caller-Destination-Number"] == "" {
			vars["Caller-Destination-Number"] = "5000"
		}
		return esltest.Call(t, vars, func(app, arg string) esltest.Vars {
			if app == "callcenter" {
				return esltest.Vars{"Variable_cc_cause": "answered", "Variable_cc_agent": "1002%40a.test", "Variable_cc_queue_joined_epoch": "100", "Variable_cc_queue_answered_epoch": "130"}
			}
			if app == "play_and_get_digits" {
				for v, k := range keys {
					if strings.Contains(arg, v) {
						return esltest.Vars{"Variable_" + v: k}
					}
				}
			}
			return nil
		}, svc.Handle)
	}
	// The agent hung up. spoke is whose phone the caller was last on.
	after := func(number, spoke string) []string {
		return call(esltest.Vars{"Caller-Destination-Number": "queuesurvey", "Caller-Caller-Id-Number": number, "Variable_callsign_survey_queue": "1",
			"Variable_cc_agent": "1002%40a.test", "Variable_cc_agent_uuid": "leg-1", "Variable_last_bridge_to": spoke})
	}
	last := func() (s models.CallSurvey) { db.Order("id DESC").Limit(1).Find(&s); return s }

	keys["survey_1_1"], keys["survey_2_1"], keys["survey_2_2"] = "5", "9", "2"
	apps := call(esltest.Vars{"Variable_" + models.PriorityVar: "urgent", "Variable_" + models.SkillVar: "1"})
	if !esltest.Has(apps, "set cc_base_score=2000000") || !esltest.Has(apps, "callcenter "+models.SwitchQueueName("sales~s1", "a.test")) {
		t.Errorf("%q", apps)
	}
	if !esltest.Has(apps, "set transfer_after_bridge=queuesurvey:XML:a.test") || esltest.Has(apps, "play_and_get_digits") {
		t.Errorf("before the agent hung up: %q", apps)
	}
	if apps = after("+14155550100", "leg-2"); esltest.Has(apps, "play_and_get_digits") || last().ID != 0 {
		t.Errorf("put through to someone else: %q", apps)
	}
	after("+14155550100", "leg-1")
	if s := last(); len(s.Answers) != 2 || s.Answers[0] != (models.SurveyAnswer{Question: "Help", Score: 5}) || s.Answers[1].Score != 2 || s.Agent != "1002" {
		t.Errorf("survey %+v", s)
	}
	// Again within the month: not asked. Normal again, and a skill nobody has.
	apps = call(esltest.Vars{"Variable_" + models.PriorityVar: "normal", "Variable_" + models.SkillVar: "2"})
	if esltest.Has(apps, "set cc_base_score") || !esltest.Has(apps, "callcenter "+models.SwitchQueueName("sales", "a.test")) {
		t.Errorf("%q", apps)
	}
	if apps = after("+14155550100", "leg-1"); esltest.Has(apps, "play_and_get_digits") || !esltest.Has(apps, "hangup") {
		t.Errorf("asked twice: %q", apps)
	}
	// Someone who doesn't answer the first question isn't asked the second.
	keys = map[string]string{}
	apps = after("+14155550111", "leg-1")
	n := 0
	for _, a := range apps {
		if strings.HasPrefix(a, "play_and_get_digits") {
			n++
		}
	}
	if n != 2 || len(last().Answers) != 0 || last().ID != 2 {
		t.Errorf("asked %d times, %+v: %q", n, last(), apps)
	}
	// A hidden number can't be told from others.
	if apps = after("anonymous", "leg-1"); esltest.Has(apps, "play_and_get_digits") {
		t.Errorf("hidden: %q", apps)
	}
}
