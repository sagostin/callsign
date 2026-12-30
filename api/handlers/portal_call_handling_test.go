package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// A user edits their own call handling and nobody else's, and nothing else
// of their extension.
func TestPortalCallHandling(t *testing.T) {
	withFakeFS(t)
	app, h := signInAppWith(t, func(h *Handler, api fiber.Router) {
		api.Post("/auth/extension/login", h.ExtensionLogin)
	}, func(h *Handler, p fiber.Router) {
		own := h.PortalCallHandling
		p.Get("/call-handling", own(h.GetCallHandling))
		p.Put("/call-handling", own(h.UpdatePortalCallHandling))
		p.Post("/call-handling/try", own(h.TryCallHandling))
		p.Get("/call-handling/choices", own(h.GetCallHandlingChoices))
		p.Get("/destinations", own(h.GetPortalDestinations))
		p.Post("/call-rules", own(h.CreateCallHandlingRule))
		p.Post("/call-rules/reorder", own(h.ReorderCallHandlingRules))
		p.Put("/call-rules/:ruleId", own(h.UpdateCallHandlingRule))
		p.Delete("/call-rules/:ruleId", own(h.DeleteCallHandlingRule))
	})
	if err := h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{}, &models.ExtensionProfile{},
		&models.CallHandlingRule{}, &models.SettingValue{}, &models.NumberList{}, &models.HolidayList{}, &models.TimeCondition{},
		&models.ClassOfService{}, &models.VoicemailBox{}, &models.Destination{}, &models.RingGroup{}, &models.Queue{}, &models.IVRMenu{},
		&models.CallFlow{}, &models.Conference{}, &models.Bridge{}, &models.Device{}, &models.DeviceLine{}, &models.FaxBox{}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []models.Extension{{TenantID: 1, Extension: "1001"}, {TenantID: 1, Extension: "1002"}, {TenantID: 1, Extension: "1003"}, {TenantID: 2, Extension: "1004"}} {
		e := e
		e.Enabled, e.DirectoryVisible = true, true
		e.SetWebPassword("portal pass")
		if err := h.DB.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
	}
	h.DB.Model(&models.Extension{}).Where("extension = ?", "1003").Update("directory_visible", false)
	var me, colleague models.Extension
	h.DB.Where("extension = ?", "1001").First(&me)
	h.DB.Where("extension = ?", "1002").First(&colleague)
	theirs := models.CallHandlingRule{TenantID: 1, ExtensionID: &colleague.ID, Name: "Theirs", Enabled: true, Priority: 70, ActionType: "voicemail", Events: models.CallHandlingEvents{AnyCall: true}}
	h.DB.Create(&theirs)
	h.DB.Create(&models.TimeCondition{TenantID: 1, Name: "Office hours", Enabled: true})
	h.DB.Create(&models.TimeCondition{TenantID: 2, Name: "SECRET", Enabled: true})

	code, out := call(t, app, "POST", "/api/auth/extension/login", "", `{"extension":"1001@acme.test","password":"portal pass"}`)
	if code != 200 {
		t.Fatalf("sign in: %d %v", code, out)
	}
	token, _ := out["token"].(string)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		st, b := call(t, app, method, "/api"+path, token, body)
		return st, fmt.Sprint(b)
	}

	if st, b := do("PUT", "/call-handling", `{"do_not_disturb":true,"call_timeout":17,"forward_busy":"1002","password":"x","toll_allow":"premium","extension":"9999","portal_disabled":true,"profile_id":5}`); st != 200 || strings.Contains(b, "toll_allow") {
		t.Fatalf("save: %d %s", st, b)
	}
	before := me
	h.DB.First(&me, me.ID)
	if !me.DoNotDisturb || me.CallTimeout == nil || *me.CallTimeout != 17 || models.EffectiveForward(h.DB, &me, models.RuleOnPhone) != "1002" {
		t.Errorf("not saved: %+v", me)
	}
	if me.Password != before.Password || me.TollAllow != before.TollAllow || me.Extension != "1001" || me.PortalDisabled || me.ProfileID != nil {
		t.Error("a user changed what only an admin may")
	}
	if st, _ := do("PUT", "/call-handling", `{"toll_allow":"premium"}`); st != 400 {
		t.Errorf("nothing of theirs to save: %d", st)
	}

	rule := `{"name":"Mine","events":{"any_call":true},"action_type":"steps","steps":[{"do":"send","to":"1002"}]}`
	if st, b := do("POST", "/call-rules", rule); st != 201 {
		t.Fatalf("own rule: %d %s", st, b)
	}
	var mine models.CallHandlingRule
	h.DB.Where("name = ?", "Mine").First(&mine)
	if mine.ExtensionID == nil || *mine.ExtensionID != me.ID {
		t.Fatalf("the rule is on extension %v", mine.ExtensionID)
	}
	if st, _ := do("PUT", fmt.Sprintf("/call-rules/%d", mine.ID), `{"enabled":false}`); st != 200 {
		t.Errorf("switch own rule off: %d", st)
	}
	if st, _ := do("PUT", fmt.Sprintf("/call-rules/%d", theirs.ID), `{"enabled":false}`); st != 404 {
		t.Errorf("a colleague's rule: %d", st)
	}
	do("DELETE", fmt.Sprintf("/call-rules/%d", theirs.ID), "")
	do("POST", "/call-rules/reorder", fmt.Sprintf(`{"rule_ids":[%d]}`, theirs.ID))
	var still models.CallHandlingRule
	if h.DB.First(&still, theirs.ID).Error != nil || !still.Enabled || still.Priority != 70 {
		t.Error("a colleague's rule was changed")
	}

	if _, b := do("GET", "/call-handling", ""); !strings.Contains(b, "Mine") || strings.Contains(b, "Theirs") {
		t.Errorf("the list: %s", b)
	}
	if _, b := do("GET", "/call-handling/choices", ""); !strings.Contains(b, "Office hours") || strings.Contains(b, "SECRET") {
		t.Errorf("choices: %s", b)
	}
	if _, b := do("GET", "/destinations", ""); !strings.Contains(b, "1002") || strings.Contains(b, "1003") || strings.Contains(b, "1004") {
		t.Errorf("destinations: %s", b)
	}
	if st, _ := do("POST", "/call-handling/try", `{"caller":"1002"}`); st != 200 {
		t.Errorf("try: %d", st)
	}
	if st, _ := do("DELETE", fmt.Sprintf("/call-rules/%d", mine.ID), ""); st != 200 {
		t.Errorf("delete own rule: %d", st)
	}
}
