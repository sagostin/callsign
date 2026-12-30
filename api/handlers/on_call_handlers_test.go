package handlers

import (
	"strings"
	"testing"

	"callsign/models"
)

func TestOnCallList(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.VoicemailBox{}, &models.Extension{},
		&models.Destination{}, &models.Gateway{}, &models.RoutingGrant{}, &models.DefaultOutboundRoute{}, &models.CallBlock{}, &models.OnCallList{}, &models.OnCallAlert{})
	db.Create(&models.Tenant{ID: 61, Name: "A", Domain: "a61.test", Enabled: true})
	db.Create(&models.VoicemailBox{TenantID: 61, Extension: "9000"})
	db.Create(&models.VoicemailBox{TenantID: 62, Extension: "9100"})
	db.Create(&models.Extension{TenantID: 61, Extension: "1001", Enabled: true})
	db.Create(&models.Destination{TenantID: 61, DestinationNumber: "+15125550142", Enabled: true, SMSEnabled: true})
	db.Create(&models.Destination{TenantID: 62, DestinationNumber: "+15125550143", Enabled: true, SMSEnabled: true})
	db.Create(&models.Gateway{GatewayName: "main", Enabled: true})
	db.Create(&models.DefaultOutboundRoute{Name: "LD", DigitPrefix: "+1", Enabled: true, GatewayID: 1})
	h := &Handler{DB: db}
	app := tenantApp(61)
	app.Get("/boxes/:ext/on-call", h.GetOnCallList)
	app.Put("/boxes/:ext/on-call", h.UpdateOnCallList)
	app.Post("/alerts/:id/stop", h.StopOnCallAlert)

	if st, raw := doJSON(t, app, "GET", "/boxes/9000/on-call", ""); st != 200 || !strings.Contains(string(raw), `"rounds":2`) {
		t.Fatalf("defaults: %d %s", st, raw)
	}
	body := func(contacts, extra string) string {
		return `{"enabled":true,"rounds":2,"wait_minutes":5,"contacts":[` + contacts + `]` + extra + `}`
	}
	ann := `{"name":"Ann","number":"(512) 555-0001","by":"both"}`
	from := `,"call_from":"+15125550142","text_from":"+15125550142"`
	for name, c := range map[string]struct{ body, want string }{
		"nobody":              {body("", ""), "Add someone"},
		"not a number":        {body(`{"name":"X","number":"12","by":"call"}`, ""), "neither one of your extensions"},
		"text to extension":   {body(`{"name":"X","number":"1001","by":"text"}`, ""), "can't be texted"},
		"international":       {body(`{"name":"X","number":"+442079460000","by":"call"}`, from), "can't be called"},
		"no caller ID":        {body(ann, ""), "calls come from"},
		"another's number":    {body(ann, `,"call_from":"+15125550143","text_from":"+15125550142"`), "calls come from"},
		"another's text":      {body(ann, `,"call_from":"+15125550142","text_from":"+15125550143"`), "texting numbers"},
		"rotation needs date": {body(ann, from+`,"rotate":"weekly"`), "first person starts"},
		"bad email":           {body(ann, from+`,"missed_email":"nope"`), "email address"},
	} {
		if st, raw := doJSON(t, app, "PUT", "/boxes/9000/on-call", c.body); st != 400 || !strings.Contains(string(raw), c.want) {
			t.Errorf("%s: %d %s", name, st, raw)
		}
	}
	for i := 0; i < 2; i++ { // saved, then saved over
		st, raw := doJSON(t, app, "PUT", "/boxes/9000/on-call", body(ann+`,{"name":"Bob","number":"1001","by":"call"}`, from))
		if st != 200 || !strings.Contains(string(raw), "+15125550001") || !strings.Contains(string(raw), `"first_now":"Ann"`) {
			t.Fatalf("%d %s", st, raw)
		}
	}
	var n int64
	db.Model(&models.OnCallList{}).Count(&n)
	if n != 1 {
		t.Errorf("%d lists", n)
	}
	if st, _ := doJSON(t, app, "GET", "/boxes/9100/on-call", ""); st != 404 {
		t.Error("another tenant's mailbox", st)
	}
	db.Create(&models.OnCallAlert{TenantID: 62, BoxID: 2, MessageID: 5, Status: models.OnCallWaiting})
	if st, _ := doJSON(t, app, "POST", "/alerts/1/stop", ""); st != 409 {
		t.Error("another tenant's alert", st)
	}
}

// A shared mailbox has no extension, and a number can still go to it.
func TestNumberToSharedMailbox(t *testing.T) {
	db := numbersDB(t, &models.VoicemailBox{})
	db.Create(&models.RoutingGrant{TenantID: 61, Kind: models.GrantNumbers, TargetID: 1})
	db.Create(&models.Extension{TenantID: 61, Extension: "1001", Enabled: true})
	db.Create(&models.VoicemailBox{TenantID: 61, Extension: "9000"})
	db.Create(&models.VoicemailBox{TenantID: 62, Extension: "9100"})
	h := &Handler{DB: db}
	app := tenantApp(61)
	app.Post("/numbers", h.CreateNumber)
	for i, c := range []struct {
		box  string
		want int
	}{{"9000", 201}, {"1001", 201}, {"9100", 400}} {
		body := `{"destination_number":"555000200` + string(rune('0'+i)) + `","destination_type":"voicemail","destination_target":"` + c.box + `"}`
		if st, raw := doJSON(t, app, "POST", "/numbers", body); st != c.want {
			t.Errorf("%s: %d %s", c.box, st, raw)
		}
	}
}
