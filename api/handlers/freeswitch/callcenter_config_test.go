package freeswitch

import (
	"fmt"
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

// Each skill a queue's agents have is one more queue: those with it first, the
// others after the queue's wait, or never.
func TestCallcenterConfigSkills(t *testing.T) {
	h, tenant := newDialplanTestHandler(t)
	if err := h.DB.AutoMigrate(&models.QueueAgent{}, &models.SettingValue{}, &models.QueueSkill{}, &models.QueueSkillAgent{}); err != nil {
		t.Fatal(err)
	}
	ann, bob := models.Extension{TenantID: tenant.ID, Extension: "1101", Enabled: true}, models.Extension{TenantID: tenant.ID, Extension: "1102", Enabled: true}
	q := models.Queue{TenantID: tenant.ID, Name: "Sales", Extension: "600", Enabled: true, SkillWait: 45}
	for _, v := range []interface{}{&ann, &bob, &q} {
		if err := h.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	h.DB.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: tenant.ID, Module: models.ModuleCallCenter, Enabled: true})
	for _, e := range []models.Extension{ann, bob} {
		h.DB.Create(&models.QueueAgent{TenantID: tenant.ID, QueueID: q.ID, ExtensionID: e.ID, AgentName: e.Extension + "@a.test", TierLevel: 1, TierPosition: 1})
	}
	if err := models.SaveQueueSkills(h.DB, tenant.ID, []models.QueueSkill{{Name: "Spanish", ExtensionIDs: []uint{bob.ID}}, {Name: "Nobody's"}}); err != nil {
		t.Fatal(err)
	}
	skills, _ := models.QueueSkills(h.DB, tenant.ID)
	name := ""
	for _, s := range skills {
		if s.Name == "Spanish" {
			name = fmt.Sprintf("Sales~s%d@a.test", s.ID)
		}
	}
	section := func(out string) string {
		_, rest, ok := strings.Cut(out, `<queue name="`+name+`">`)
		if !ok {
			t.Fatalf("no %s in:\n%s", name, out)
		}
		rest, _, _ = strings.Cut(rest, "</queue>")
		return rest
	}
	out := h.buildCallcenterConfig()
	if strings.Count(out, "<queue name=") != 2 {
		t.Errorf("a skill nobody has got a queue:\n%s", out)
	}
	for _, want := range []string{`"tier-rules-apply" value="true"`, `"tier-rule-wait-second" value="45"`, `"tier-rule-no-agent-no-wait" value="true"`} {
		if !strings.Contains(section(out), want) {
			t.Errorf("no %s in:\n%s", want, section(out))
		}
	}
	for agent, level := range map[string]string{"1101": "1", "1102": "0"} {
		if want := `<tier agent="` + agent + `@a.test" queue="` + name + `" level="` + level + `"`; !strings.Contains(out, want) {
			t.Errorf("no %s in:\n%s", want, out)
		}
	}
	h.DB.Model(&q).Update("skill_wait", 0)
	if out = h.buildCallcenterConfig(); strings.Contains(out, `<tier agent="1101@a.test" queue="`+name) {
		t.Errorf("someone without the skill is in its queue:\n%s", out)
	}
}
