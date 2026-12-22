package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestTenantSetupAPI(t *testing.T) {
	db := newTestDB(t)
	if err := models.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Post("/setup", h.SetupTenant)
	app.Get("/checklist/:tid", func(c *fiber.Ctx) error {
		tid, _ := c.ParamsInt("tid")
		c.Locals("tenant_id", uint(tid))
		return h.GetSetupChecklist(c)
	})

	body := `{"name":"Acme","domain":"acme.test","timezone":"America/Vancouver","template":"small_office",
		"extensions":{"start":"101","count":2,"voicemail":true},"numbers":["6045550100"]}`

	// Problems come back per field, and nothing is created.
	st, raw := doJSON(t, app, "POST", "/setup", `{"name":"","domain":"bad","timezone":"UTC"}`)
	var bad struct {
		Code   string              `json:"code"`
		Errors []models.SetupError `json:"errors"`
	}
	json.Unmarshal(raw, &bad)
	if st != 422 || bad.Code != "setup_invalid" || len(bad.Errors) < 2 {
		t.Fatalf("invalid spec: %d %s", st, raw)
	}

	// Dry run: the plan, nothing created.
	st, raw = doJSON(t, app, "POST", "/setup?dry_run=true", body)
	if st != 200 || !strings.Contains(string(raw), `"ring_group":"6000"`) || !strings.Contains(string(raw), `"+16045550100"`) {
		t.Fatalf("dry run: %d %s", st, raw)
	}
	var n int64
	db.Model(&models.Tenant{}).Count(&n)
	if n != 0 {
		t.Fatalf("dry run created %d tenants", n)
	}

	st, raw = doJSON(t, app, "POST", "/setup", body)
	if st != 201 {
		t.Fatalf("create: %d %s", st, raw)
	}
	var out struct {
		Data struct {
			Result models.TenantSetupResult `json:"result"`
		} `json:"data"`
	}
	json.Unmarshal(raw, &out)
	tid := out.Data.Result.Tenant.ID
	if tid == 0 || out.Data.Result.Extensions != 2 || out.Data.Result.Numbers != 1 {
		t.Fatalf("result: %s", raw)
	}
	// Sending it twice doesn't make a second tenant.
	if st, raw := doJSON(t, app, "POST", "/setup", body); st != 422 || !strings.Contains(string(raw), "already uses acme.test") {
		t.Fatalf("repeat: %d %s", st, raw)
	}

	// No FreeSWITCH, no mail server: sign-ins unknown, voicemail email to do.
	st, raw = doJSON(t, app, "GET", "/checklist/"+strconv.Itoa(int(tid)), "")
	if st != 200 || !strings.Contains(string(raw), `"id":"registered","title":"Sign in a phone or app","status":"unknown"`) ||
		!strings.Contains(string(raw), `"id":"numbers","title":"Route your phone numbers","status":"done"`) {
		t.Fatalf("checklist: %d %s", st, raw)
	}
}

func TestCountDomainRegistrations(t *testing.T) {
	raw := "Registrations:\n=====\nCall-ID: a\nUser: 101@acme.test\nContact: x\n\nCall-ID: b\nUser: 102@other.test\n\nCall-ID: c\nUser:  103@acme.test\n"
	if n := countDomainRegistrations(raw, "acme.test"); n != 2 {
		t.Fatalf("count = %d", n)
	}
}
