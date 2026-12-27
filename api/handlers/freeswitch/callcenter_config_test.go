package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestCallcenterConfigGivesAgentsTheirDelays(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.QueueAgent{}, &models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	q := models.Queue{TenantID: tenant.ID, Name: "Sales", Extension: "600", Enabled: true,
		WrapUpTime: 15, RejectDelayTime: 20, BusyDelayTime: 25, NoAnswerDelayTime: 30, MaxNoAnswer: 4}
	if err := h.DB.Create(&q).Error; err != nil {
		t.Fatal(err)
	}
	h.DB.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: tenant.ID, Module: models.ModuleCallCenter, Enabled: true})
	h.DB.Create(&models.QueueAgent{TenantID: tenant.ID, QueueID: q.ID, AgentName: "1001@a.test"})
	out := h.buildCallcenterConfig()
	if want := `max-no-answer="4" wrap-up-time="15" reject-delay-time="20" busy-delay-time="25" no-answer-delay-time="30"`; !strings.Contains(out, want) {
		t.Errorf("no %s in:\n%s", want, out)
	}
	if strings.Contains(out, "discard-abandoned-after") {
		t.Error("the wrap-up time is still sent as how long hung-up callers are kept")
	}
}
