package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/models"
)

func TestEmailTemplatesSaveValidateReset(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.EmailTemplate{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})
	db.Create(&models.EmailTemplate{TenantID: 2, Kind: models.EmailFax, Subject: "theirs", Body: "theirs"})

	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/t", h.ListEmailTemplates)
	app.Put("/t/:kind", h.UpdateEmailTemplate)
	app.Delete("/t/:kind", h.ResetEmailTemplate)

	list := func() map[string]emailTemplateView {
		_, raw := doJSON(t, app, "GET", "/t", "")
		var out struct{ Data []emailTemplateView }
		json.Unmarshal(raw, &out)
		m := map[string]emailTemplateView{}
		for _, v := range out.Data {
			m[v.Kind] = v
		}
		return m
	}
	if l := list(); len(l) != len(models.EmailTemplateKinds) || l[models.EmailFax].Customised || l[models.EmailFax].Subject == "theirs" {
		t.Fatalf("initial list wrong: %+v", l[models.EmailFax])
	}

	for _, c := range []struct{ body, want string }{
		{`{"subject":"","body":"x"}`, "Subject is required"},
		{`{"subject":"a\nb","body":"x"}`, "one line"},
		{`{"subject":"ok","body":"  "}`, "Body is required"},
		{`{"subject":"{caller_nme}","body":"{group_name}"}`, "{caller_nme}, {group_name}"},
	} {
		st, raw := doJSON(t, app, "PUT", "/t/voicemail", c.body)
		if st != 400 || !strings.Contains(string(raw), c.want) {
			t.Errorf("%s: %d %s", c.body, st, raw)
		}
	}
	if st, _ := doJSON(t, app, "PUT", "/t/nope", `{"subject":"a","body":"b"}`); st != 404 {
		t.Errorf("unknown kind: %d", st)
	}

	// Save twice (upsert), then it's customised
	for _, subj := range []string{"First {caller_name}", "Voicemail from {caller_name}"} {
		if st, raw := doJSON(t, app, "PUT", "/t/voicemail", `{"subject":"`+subj+`","body":"Hi\r\n{mailbox}"}`); st != 200 {
			t.Fatalf("save: %d %s", st, raw)
		}
	}
	var n int64
	db.Model(&models.EmailTemplate{}).Where("tenant_id = 1").Count(&n)
	v := list()[models.EmailVoicemail]
	if n != 1 || !v.Customised || v.Subject != "Voicemail from {caller_name}" || v.Body != "Hi\n{mailbox}" {
		t.Fatalf("after save: rows %d, %+v", n, v)
	}

	// Saving the built-in wording drops the override
	k, _ := models.EmailTemplateKindOf(models.EmailVoicemail)
	in, _ := json.Marshal(emailTemplateInput{Subject: k.Subject, Body: k.Body})
	doJSON(t, app, "PUT", "/t/voicemail", string(in))
	if list()[models.EmailVoicemail].Customised {
		t.Fatal("default wording still stored as an override")
	}

	// Reset removes it; the other tenant's template stays
	doJSON(t, app, "PUT", "/t/fax", `{"subject":"Fax {from_number}","body":"b"}`)
	doJSON(t, app, "DELETE", "/t/fax", "")
	db.Model(&models.EmailTemplate{}).Count(&n)
	if n != 1 || list()[models.EmailFax].Customised {
		t.Fatalf("reset: %d rows left", n)
	}
}

func TestSystemEmailTemplatesInherited(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.EmailTemplate{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Get("/t", h.ListEmailTemplates)
	app.Put("/t/:kind", h.UpdateEmailTemplate)
	app.Delete("/t/:kind", h.ResetEmailTemplate)
	app.Get("/s", h.SystemEmailScope, h.ListEmailTemplates)
	app.Put("/s/:kind", h.SystemEmailScope, h.UpdateEmailTemplate)
	app.Delete("/s/:kind", h.SystemEmailScope, h.ResetEmailTemplate)

	get := func(path, kind string) emailTemplateView {
		_, raw := doJSON(t, app, "GET", path, "")
		var out struct{ Data []emailTemplateView }
		json.Unmarshal(raw, &out)
		for _, v := range out.Data {
			if v.Kind == kind {
				return v
			}
		}
		t.Fatalf("%s: no %s", path, kind)
		return emailTemplateView{}
	}

	// The system saves its wording; the tenant inherits it
	if st, raw := doJSON(t, app, "PUT", "/s/missed_call", `{"subject":"Sys missed {group_name}","body":"sys body"}`); st != 200 {
		t.Fatalf("system save: %d %s", st, raw)
	}
	var row models.EmailTemplate
	if db.Where("tenant_id = 0 AND kind = ?", models.EmailMissedCall).First(&row).Error != nil {
		t.Fatal("system row not stored with tenant_id 0")
	}
	sys := get("/s", models.EmailMissedCall)
	if !sys.Customised || sys.InheritedFrom != models.EmailFromBuiltIn {
		t.Fatalf("system view: %+v", sys)
	}
	v := get("/t", models.EmailMissedCall)
	if v.Customised || v.InheritedFrom != models.EmailFromSystem || v.Subject != "Sys missed {group_name}" {
		t.Fatalf("tenant view: %+v", v)
	}

	// Saving the system's wording unchanged as the tenant stores nothing
	doJSON(t, app, "PUT", "/t/missed_call", `{"subject":"Sys missed {group_name}","body":"sys body"}`)
	var n int64
	db.Model(&models.EmailTemplate{}).Where("tenant_id = 1").Count(&n)
	if n != 0 {
		t.Fatal("inherited wording stored as a tenant override")
	}

	// The tenant overrides, then resets back to the system's
	doJSON(t, app, "PUT", "/t/missed_call", `{"subject":"Ours","body":"ours"}`)
	if v = get("/t", models.EmailMissedCall); !v.Customised || v.Subject != "Ours" || v.InheritedSubject != "Sys missed {group_name}" {
		t.Fatalf("override: %+v", v)
	}
	doJSON(t, app, "DELETE", "/t/missed_call", "")
	if v = get("/t", models.EmailMissedCall); v.Customised || v.Subject != "Sys missed {group_name}" {
		t.Fatalf("after reset: %+v", v)
	}

	// The system resets: everyone is back on the built-in wording
	doJSON(t, app, "DELETE", "/s/missed_call", "")
	if v = get("/t", models.EmailMissedCall); v.InheritedFrom != models.EmailFromBuiltIn || v.Subject != v.EmailTemplateKind.Subject {
		t.Fatalf("after system reset: %+v", v)
	}
}
