package handlers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

func TestExtensionProfiles(t *testing.T) {
	withFakeFS(t)
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.Extension{},
		&models.ExtensionProfile{}, &models.CallHandlingRule{}, &models.VoicemailBox{}, &models.HolidayList{}, &models.ClassOfService{}, &models.Location{}, &models.EmergencyRoute{})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Post("/profiles", h.CreateExtensionProfile)
	app.Put("/profiles/:id", h.UpdateExtensionProfile)
	app.Post("/profiles/:id/duplicate", h.DuplicateExtensionProfile)
	app.Put("/extensions/:ext", h.UpdateExtension)
	app.Post("/extensions/:ext/call-rules", h.CreateCallHandlingRule)
	app.Get("/settings", h.GetExtensionInheritedSettings)
	db.Create(&models.Tenant{Name: "A", Domain: "a.test", Enabled: true})

	do := func(method, path, body string, want int) string {
		t.Helper()
		st, b := doJSON(t, app, method, path, body)
		if st != want {
			t.Fatalf("%s %s %s: %d, want %d: %s", method, path, body, st, want, b)
		}
		return string(b)
	}
	get := func(id uint) (p models.ExtensionProfile) {
		t.Helper()
		if err := db.First(&p, id).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}

	for _, bad := range []string{`{}`, `{"name":"  "}`, `{"name":"x","call_handling":{"ring_timeout":2}}`, `{"name":"x","call_handling":{"locked":["lunch"]}}`, `[`} {
		do("POST", "/profiles", bad, 400)
	}
	do("POST", "/profiles", `{"name":"Desk","color":"#123456","permissions":{"portal":true,"monitor":true,"recording":true,"disabled_feature_codes":[3,4]},
		"call_handling":{"ring_timeout":25,"locked":["dnd","no_answer","no_answer"],"users_edit":false,"strategy":"sequential"}}`, 201)
	p := get(1)
	if fmt.Sprint(p.CallHandling.Locked) != "[no_answer dnd]" || p.CallHandling.UsersEdit == nil || *p.CallHandling.UsersEdit {
		t.Errorf("saved: %+v", p.CallHandling)
	}

	// Only what is sent changes.
	do("PUT", "/profiles/1", `{"permissions":{"recording":null,"disabled_feature_codes":[4]},"call_handling":{"lock_ring_time":true}}`, 200)
	p = get(1)
	if p.Name != "Desk" || p.Color != "#123456" || !p.Permissions.Monitor || p.Permissions.Recording != nil ||
		fmt.Sprint(p.Permissions.DisabledFeatureCodes) != "[4]" || *p.CallHandling.RingTimeout != 25 || len(p.CallHandling.Locked) != 2 || !p.CallHandling.LockRingTime {
		t.Errorf("after a partial change: %+v", p)
	}
	do("PUT", "/profiles/1", `{"call_handling":{"ring_timeout":null,"locked":[]}}`, 200)
	if p = get(1); p.CallHandling.RingTimeout != nil || len(p.CallHandling.Locked) != 0 || !p.CallHandling.LockRingTime {
		t.Errorf("cleared: %+v", p.CallHandling)
	}

	// The calls its extensions may make, and tags.
	db.Create(&models.ClassOfService{TenantID: 1, Key: "local", Name: "Local", TollAllow: "local"})
	db.Create(&models.ClassOfService{TenantID: 2, Key: "all", Name: "All"})
	for _, bad := range []string{`{"class_of_service_id":2}`, `{"class_of_service_id":"x"}`, `{"tags":["a b!"]}`, `{"permissions":{"outbound":true}}`, `{"permissions":{"international":false}}`} {
		do("PUT", "/profiles/1", bad, 400)
	}
	do("PUT", "/profiles/1", `{"class_of_service_id":1,"tags":["Sales","sales"]}`, 200)
	do("PUT", "/profiles/1", `{"color":"#123456"}`, 200)
	if p = get(1); p.ClassOfServiceID == nil || *p.ClassOfServiceID != 1 || fmt.Sprint(p.Tags) != "[sales]" {
		t.Errorf("calls: %+v", p)
	}
	app.Delete("/cos/:id", h.DeleteClassOfService)
	if b := do("DELETE", "/cos/1", "", 409); !strings.Contains(b, "Desk") {
		t.Errorf("deleting a class a profile uses: %s", b)
	}
	do("PUT", "/profiles/1", `{"class_of_service_id":null}`, 200)
	if p = get(1); p.ClassOfServiceID != nil || len(p.Tags) != 1 {
		t.Errorf("class removed: %+v", p)
	}
	do("PUT", "/profiles/1", `{"class_of_service_id":1}`, 200)

	// Caller ID, location and account code.
	db.Create(&models.Location{TenantID: 1, Name: "Shop"})
	db.Create(&models.Location{TenantID: 2, Name: "Theirs"})
	for _, bad := range []string{`{"location_id":2}`, `{"outbound_caller_id_number":"call me"}`, `{"emergency_caller_id_number":"+1 555"}`, `{"account_code":"a\nb"}`} {
		do("PUT", "/profiles/1", bad, 400)
	}
	do("PUT", "/profiles/1", `{"location_id":1,"outbound_caller_id_name":" Sales ","outbound_caller_id_number":"+15550100100","emergency_caller_id_number":"+15550100101","account_code":"S1"}`, 200)
	do("PUT", "/profiles/1", `{"color":"#123456"}`, 200)
	if p = get(1); p.LocationID == nil || p.OutboundCallerIDName != "Sales" || p.EmergencyCallerIDNumber != "+15550100101" || p.AccountCode != "S1" {
		t.Errorf("caller ID and place: %+v", p)
	}

	// A copy has its own copies of the rules.
	id := uint(1)
	db.Create(&models.CallHandlingRule{TenantID: 1, ProfileID: &id, Name: "On", Priority: 10, Enabled: true, Events: models.CallHandlingEvents{NoAnswer: true}, ActionType: models.RuleActionVoicemail})
	off := models.CallHandlingRule{TenantID: 1, ProfileID: &id, Name: "Off", Priority: 20, Events: models.CallHandlingEvents{DND: true}, ActionType: models.RuleActionVoicemail}
	db.Create(&off)
	db.Model(&off).Update("enabled", false)
	do("POST", "/profiles/1/duplicate", "", 201)
	do("POST", "/profiles/99/duplicate", "", 404)
	var rules []models.CallHandlingRule
	db.Where("profile_id = 2").Order("priority").Find(&rules)
	if c := get(2); c.Name != "Desk (copy)" || c.ClassOfServiceID == nil || c.LocationID == nil || c.OutboundCallerIDNumber != "+15550100100" || c.AccountCode != "S1" || len(c.Tags) != 1 || c.UUID == p.UUID || !c.CallHandling.LockRingTime || len(rules) != 2 || !rules[0].Enabled || rules[1].Enabled || rules[0].Priority != 10 {
		t.Errorf("the copy: %+v %+v", c, rules)
	}

	// An admin can't set on an extension what its profile decides, but can
	// change the rest and clear it.
	secs := 40
	ext := models.Extension{TenantID: 1, Extension: "1001", Enabled: true, ProfileID: &id, CallTimeout: &secs}
	to := "1002"
	ext.SetForward(models.RuleNoAnswer, &to)
	db.Create(&ext)
	do("PUT", "/profiles/1", `{"call_handling":{"ring_timeout":25,"locked":["no_answer"]}}`, 200)
	do("PUT", "/extensions/1", `{"call_timeout":50}`, 403)
	do("PUT", "/extensions/1", `{"forward_no_answer":"1003"}`, 403)
	do("PUT", "/extensions/1", `{"call_timeout":40,"forward_no_answer":"1002","forward_busy":"1003"}`, 200) // the locked ones as they were
	rule := `{"name":"r","events":{"no_answer":true%s},"action_type":"steps","steps":[{"do":"voicemail"}]}`
	do("POST", "/extensions/1/call-rules", fmt.Sprintf(rule, ""), 403)
	do("POST", "/extensions/1/call-rules", fmt.Sprintf(rule, `,"on_phone":true`), 201)
	db.First(&ext, 1)
	if models.RingTimeout(db, &ext) != 25 || models.EffectiveForward(db, &ext, models.RuleNoAnswer) != "" || models.EffectiveForward(db, &ext, models.RuleOnPhone) != "1003" {
		t.Error("the locks aren't followed")
	}
	var out struct{ Data []models.EffectiveSetting }
	json.Unmarshal([]byte(do("GET", "/settings?extension=1001", "", 200)), &out)
	seen := 0
	for _, s := range out.Data {
		if s.Key == models.SetCHRingTimeout || s.Key == models.SetCHForwardNoAnswer {
			seen++
			if s.LockedBy != "extension_profile" || s.Own != nil {
				t.Errorf("%s: %+v", s.Key, s)
			}
		} else if s.Key == models.SetCHForwardBusy && (s.LockedBy != "" || s.Own == nil) {
			t.Errorf("%s: %+v", s.Key, s)
		}
	}
	if seen != 2 {
		t.Errorf("%d locked settings shown", seen)
	}
	app.Delete("/locations/:id", h.DeleteLocation)
	do("DELETE", "/locations/1", "", 200)
	if p = get(1); p.LocationID != nil {
		t.Error("a profile still has a deleted location")
	}
	do("PUT", "/extensions/1", `{"call_timeout":null,"forward_no_answer":null}`, 200)
	if strings.Contains(do("PUT", "/profiles/1", `{"name":"Desk"}`, 200), "strategy") {
		t.Error("an unused field is still there")
	}
}
