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
		own, edit := h.PortalCallHandling, h.PortalCallEdit
		p.Put("/settings", h.UpdateExtensionSettings)
		p.Get("/call-handling", own(h.GetCallHandling))
		p.Put("/call-handling", own(h.UpdatePortalCallHandling))
		p.Post("/call-handling/try", own(h.TryCallHandling))
		p.Get("/call-handling/choices", own(h.GetCallHandlingChoices))
		p.Get("/destinations", own(h.GetPortalDestinations))
		p.Post("/call-rules", edit(h.CreateCallHandlingRule))
		p.Post("/call-rules/reorder", edit(h.ReorderCallHandlingRules))
		p.Put("/call-rules/:ruleId", edit(h.UpdateCallHandlingRule))
		p.Delete("/call-rules/:ruleId", edit(h.DeleteCallHandlingRule))
	})
	if err := h.DB.AutoMigrate(&models.ClientRegistration{}, &models.ModuleState{}, &models.TenantProfile{}, &models.ExtensionProfile{},
		&models.CallHandlingRule{}, &models.GreetingScript{}, &models.MediaFile{}, &models.Contact{}, &models.PersonalContact{}, &models.SettingValue{}, &models.NumberList{}, &models.HolidayList{}, &models.TimeCondition{},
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
	pin := func() string {
		var e models.Extension
		h.DB.First(&e, me.ID)
		return e.VoicemailPassword
	}
	for _, c := range []struct {
		body, want string
		status     int
	}{{`{"voicemail_pin":"482913"}`, "482913", 200}, {`{"voicemail_pin":""}`, "482913", 200}, {`{"voicemail_mail_to":"a@b.test"}`, "482913", 200},
		{`{"voicemail_pin":"48a913"}`, "482913", 400}, {`{"voicemail_pin":"1"}`, "482913", 400}} {
		if st, b := do("PUT", "/settings", c.body); st != c.status || pin() != c.want {
			t.Errorf("PIN %s: %d %s", c.body, st, b)
		}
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
	// Greetings and whose availability a user's rules may name.
	g := models.GreetingScript{TenantID: &me.TenantID, ExtensionID: &me.ID, Name: "Away", FilePath: "/x/away.wav", Status: models.GreetingStatusReady}
	other := models.GreetingScript{TenantID: &me.TenantID, ExtensionID: &colleague.ID, Name: "NOT MINE", FilePath: "/x/other.wav", Status: models.GreetingStatusReady}
	h.DB.Create(&g)
	h.DB.Create(&other)
	h.DB.Create(&models.MediaFile{TenantID: 1, Name: "Closed", Filename: "c.wav", Path: "tenants/1/media/recording/c.wav"})
	h.DB.Create(&models.MediaFile{TenantID: 2, Name: "SECRET", Filename: "s.wav", Path: "tenants/2/media/recording/s.wav"})
	if _, b := do("GET", "/call-handling/choices", ""); !strings.Contains(b, "Away") || !strings.Contains(b, "Closed") || strings.Contains(b, "SECRET") || strings.Contains(b, "NOT MINE") {
		t.Errorf("greetings: %s", b)
	}
	for body, want := range map[string]int{
		`"steps":[{"do":"voicemail","greeting":"recording:1"}]`:                                           201,
		fmt.Sprintf(`"steps":[{"do":"voicemail","greeting":"greeting:%d"}]`, g.ID):                        201,
		`"steps":[{"do":"voicemail","greeting":"standard"}]`:                                              201,
		fmt.Sprintf(`"steps":[{"do":"voicemail","greeting":"greeting:%d"}]`, other.ID):                    400,
		`"steps":[{"do":"voicemail","greeting":"recording:2"}]`:                                           400,
		`"steps":[{"do":"voicemail","greeting":"/etc/passwd"}]`:                                           400,
		`"steps":[{"do":"refuse","greeting":"standard"}]`:                                                 400,
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"availability","op":"free","value":"1002"}]`:  201,
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"availability","op":"dnd","value":"own"}]`:    201,
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"availability","op":"free","value":"1003"}]`:  400, // not in the directory
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"availability","op":"free","value":"1004"}]`:  400, // another tenant's
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"availability","op":"asleep","value":"own"}]`: 400,
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"contact","op":"in","value":"own"}]`:          201,
		`"steps":[{"do":"voicemail"}],"conditions":[{"type":"contact","op":"in","value":"theirs"}]`:       400,
	} {
		if st, b := do("POST", "/call-rules", `{"name":"G","events":{"on_phone":true},"action_type":"steps",`+body+`}`); st != want {
			t.Errorf("%s: %d, want %d: %s", body, st, want, b)
		}
	}
	if uses := models.RulesPlaying(h.DB, 1, "recording:1"); len(uses) != 1 {
		t.Errorf("recording 1 is played by %v", uses)
	}
	if _, b := do("GET", "/call-handling", ""); !strings.Contains(b, "“Away”") || !strings.Contains(b, "“Closed”") {
		t.Errorf("greetings aren't named: %s", b)
	}
	h.DB.Where("name = ?", "G").Delete(&models.CallHandlingRule{})
	if st, _ := do("POST", "/call-handling/try", `{"caller":"1002"}`); st != 200 {
		t.Errorf("try: %d", st)
	}
	if st, _ := do("DELETE", fmt.Sprintf("/call-rules/%d", mine.ID), ""); st != 200 {
		t.Errorf("delete own rule: %d", st)
	}

	// What the user's profile decides.
	profile := models.ExtensionProfile{TenantID: 1, Name: "Desk", Permissions: models.ExtensionPermissions{Portal: true},
		CallHandling: models.CallHandlingOverride{Locked: []models.RuleEvent{models.RuleNoAnswer}, LockRingTime: true}}
	h.DB.Create(&profile)
	h.DB.Model(&models.Extension{}).Where("id = ?", me.ID).Updates(map[string]any{"profile_id": profile.ID, "call_timeout": nil, "do_not_disturb": false})
	try := func(method, path, body string, want int) {
		t.Helper()
		if st, b := do(method, path, body); st != want {
			t.Errorf("%s %s %s: %d, want %d: %s", method, path, body, st, want, b)
		}
	}
	atNoAnswer := `{"name":"Late","events":{"no_answer":true},"action_type":"steps","steps":[{"do":"voicemail"}]}`
	try("PUT", "/call-handling", `{"forward_no_answer":"1002"}`, 403)
	try("PUT", "/call-handling", `{"no_answer_action":"hangup"}`, 403)
	try("PUT", "/call-handling", `{"call_timeout":40}`, 403)
	try("POST", "/call-rules", atNoAnswer, 403)
	try("PUT", "/call-handling", `{"forward_busy":"1003"}`, 200)
	try("POST", "/call-rules", rule, 201)
	h.DB.Where("name = ?", "Mine").First(&mine)
	if _, b := do("GET", "/call-handling", ""); !strings.Contains(b, "Desk") {
		t.Errorf("the list doesn't say what is locked: %s", b)
	}

	no := false
	profile.CallHandling = models.CallHandlingOverride{UsersEdit: &no}
	h.DB.Save(&profile)
	try("PUT", "/call-handling", `{"forward_busy":"1002"}`, 403)
	try("PUT", "/call-handling", `{"forward_all_enabled":true,"forward_all_destination":"1002"}`, 403)
	try("PUT", "/call-handling", `{"follow_me_enabled":true,"follow_me_destinations":[{"number":"1002"}]}`, 403)
	try("PUT", "/call-handling", `{"call_timeout":40}`, 403)
	try("POST", "/call-rules", rule, 403)
	try("POST", "/call-rules/reorder", `{"rule_ids":[1]}`, 403)
	try("PUT", fmt.Sprintf("/call-rules/%d", mine.ID), `{"enabled":false}`, 403)
	try("DELETE", fmt.Sprintf("/call-rules/%d", mine.ID), "", 403)
	try("PUT", "/call-handling", `{"do_not_disturb":true}`, 200) // always the user's
	try("GET", "/call-handling", "", 200)
	h.DB.First(&me, me.ID)
	if !me.DoNotDisturb || me.ForwardAllEnabled || me.FollowMeEnabled || models.EffectiveForward(h.DB, &me, models.RuleOnPhone) != "1003" {
		t.Errorf("after the refusals: %+v", me)
	}
}
