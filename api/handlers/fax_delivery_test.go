package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

func TestFaxDeliveryHandlers(t *testing.T) {
	db := newTestDB(t, &models.FaxEndpoint{}, &models.FaxDelivery{}, &models.FaxBox{}, &models.FaxJob{},
		&models.FaxAttempt{}, &models.Extension{}, &models.User{})
	fh := &FaxHandler{Handler: &Handler{DB: db, Config: &config.Config{}}}
	app := func(tenant uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 1})
			c.Locals("user_id", uint(1))
			c.Locals("role", models.RoleTenantAdmin)
			c.Locals("tenant_id", tenant)
			return c.Next()
		})
		a.Get("/endpoints", fh.ListFaxEndpoints)
		a.Post("/endpoints", fh.CreateFaxEndpoint)
		a.Put("/endpoints/:epId", fh.UpdateFaxEndpoint)
		a.Delete("/endpoints/:epId", fh.DeleteFaxEndpoint)
		a.Post("/endpoints/:epId/rotate", fh.RotateFaxEndpointSecret)
		a.Put("/boxes/:boxId/notify-sender", fh.SetFaxNotifySender)
		a.Post("/jobs/:jobId/deliver", fh.RedeliverFax)
		a.Get("/documents/:token", fh.FaxDocument)
		return a
	}
	admin, other := app(1), app(2)
	box := models.FaxBox{TenantID: 1, Name: "Main", DID: "+15555550100", Enabled: true}
	db.Create(&box)
	db.Create(&models.Extension{TenantID: 1, Extension: "1001"})

	for _, bad := range []string{
		`{"endpoint_type":"email","endpoint":"not-an-address"}`,
		`{"endpoint_type":"email","endpoint":"a@x.test","email_kind":"full_failure"}`,
		`{"endpoint_type":"webhook","endpoint":"ftp://x.test/"}`,
		`{"endpoint_type":"webhook","endpoint":"http://127.0.0.1/hook"}`,
		`{"endpoint_type":"extension","endpoint":"9999"}`,
		`{"endpoint_type":"extension","endpoint":"1001","events":"sent"}`,
		`{"endpoint_type":"email","endpoint":"a@x.test","priority":1000}`,
		`{"endpoint_type":"pigeon","endpoint":"x"}`,
	} {
		if st, raw := doJSON(t, admin, "POST", "/endpoints", bad); st != 400 {
			t.Errorf("%s: %d %s", bad, st, raw)
		}
	}
	if st, _ := doJSON(t, other, "POST", "/endpoints", `{"box_id":`+itoa(box.ID)+`,"endpoint_type":"email","endpoint":"a@x.test"}`); st != 400 {
		t.Errorf("another tenant used the box: %d", st)
	}

	// A webhook's secret is shown once, then only as a hint.
	st, raw := doJSON(t, admin, "POST", "/endpoints", `{"box_id":`+itoa(box.ID)+`,"endpoint_type":"webhook","endpoint":"https://example.com/fax","priority":2}`)
	if st != 201 {
		t.Fatalf("create webhook: %d %s", st, raw)
	}
	var created struct {
		Endpoint struct {
			ID         uint   `json:"id"`
			SecretHint string `json:"secret_hint"`
		} `json:"endpoint"`
		Secret string `json:"secret"`
	}
	json.Unmarshal(raw, &created)
	if !strings.HasPrefix(created.Secret, "whsec_") || !strings.HasSuffix(created.Secret, created.Endpoint.SecretHint[len("whsec_…"):]) {
		t.Fatalf("secret %q hint %q", created.Secret, created.Endpoint.SecretHint)
	}
	if st, _ := doJSON(t, admin, "POST", "/endpoints", `{"endpoint_type":"email","endpoint":"ops@x.test; log@x.test","events":"all","email_kind":"report"}`); st != 201 {
		t.Fatalf("create tenant email: %d", st)
	}
	_, raw = doJSON(t, admin, "GET", "/endpoints?box_id="+itoa(box.ID), "")
	if strings.Contains(string(raw), created.Secret) {
		t.Fatal("the list shows the secret")
	}
	var list struct {
		Box          []models.FaxEndpoint `json:"box"`
		Tenant       []models.FaxEndpoint `json:"tenant"`
		NotifySender string               `json:"notify_sender"`
	}
	json.Unmarshal(raw, &list)
	if len(list.Box) != 1 || len(list.Tenant) != 1 || list.Tenant[0].Endpoint != "ops@x.test, log@x.test" || list.NotifySender != "failure" {
		t.Fatalf("list %s", raw)
	}

	// Rotating replaces the secret; another tenant can't touch it.
	ep := itoa(created.Endpoint.ID)
	if st, _ := doJSON(t, other, "POST", "/endpoints/"+ep+"/rotate", ""); st != 404 {
		t.Errorf("another tenant rotated: %d", st)
	}
	_, raw = doJSON(t, admin, "POST", "/endpoints/"+ep+"/rotate", "")
	var rot struct {
		Secret string `json:"secret"`
	}
	json.Unmarshal(raw, &rot)
	var stored models.FaxEndpoint
	db.First(&stored, created.Endpoint.ID)
	if rot.Secret == created.Secret || stored.Secret != rot.Secret {
		t.Fatal("rotate didn't replace the secret")
	}
	// Editing keeps the secret and the scope, and can turn it off.
	if st, raw := doJSON(t, admin, "PUT", "/endpoints/"+ep, `{"endpoint_type":"webhook","endpoint":"https://example.com/fax2","priority":0,"enabled":false,"inline":true}`); st != 200 {
		t.Fatalf("update: %d %s", st, raw)
	}
	db.First(&stored, created.Endpoint.ID)
	if stored.Secret != rot.Secret || stored.Enabled || !stored.Inline || stored.Priority != 0 || stored.FaxBoxID == nil || stored.Type != "box" {
		t.Fatalf("after update %+v", stored)
	}

	if st, _ := doJSON(t, admin, "PUT", "/boxes/"+itoa(box.ID)+"/notify-sender", `{"notify_sender":"sometimes"}`); st != 400 {
		t.Error("accepted a bad notify_sender")
	}
	if st, _ := doJSON(t, admin, "PUT", "/boxes/"+itoa(box.ID)+"/notify-sender", `{"notify_sender":"always"}`); st != 200 {
		t.Error("notify_sender not saved")
	}

	// Redelivery plans the job's event again; an unfinished one has none.
	job := models.FaxJob{TenantID: 1, FaxBoxID: &box.ID, Direction: "inbound", Status: models.FaxStatusComplete}
	db.Create(&job)
	busy := models.FaxJob{TenantID: 1, FaxBoxID: &box.ID, Direction: "inbound", Status: "receiving"}
	db.Create(&busy)
	if st, _ := doJSON(t, admin, "POST", "/jobs/"+itoa(busy.ID)+"/deliver", ""); st != 400 {
		t.Error("redelivered an unfinished fax")
	}
	// The box's only endpoint is off, so the tenant's email gets it.
	if st, raw := doJSON(t, admin, "POST", "/jobs/"+itoa(job.ID)+"/deliver", ""); st != 200 {
		t.Fatalf("redeliver: %d %s", st, raw)
	}
	var n int64
	db.Model(&models.FaxDelivery{}).Where("fax_job_id = ?", job.ID).Count(&n)
	if n != 2 { // the tenant's report email, to its two addresses
		t.Fatalf("planned %d deliveries", n)
	}

	// A document link works until it expires.
	doc := filepath.Join(t.TempDir(), "fax.pdf")
	os.WriteFile(doc, []byte("%PDF-1.4"), 0o600)
	db.Model(&job).Update("pdf_file_name", doc)
	exp := time.Now().Add(time.Hour)
	tok := strings.Repeat("cd", 24)
	db.Create(&models.FaxDelivery{TenantID: 1, FaxJobID: job.ID, Event: "received", Channel: "webhook", Status: "done", DocToken: tok, DocExpires: &exp})
	if st, raw := doJSON(t, admin, "GET", "/documents/"+tok, ""); st != 200 || string(raw) != "%PDF-1.4" {
		t.Fatalf("document: %d %q", st, raw)
	}
	db.Model(&models.FaxDelivery{}).Where("doc_token = ?", tok).Update("doc_expires", time.Now().Add(-time.Minute))
	if st, _ := doJSON(t, admin, "GET", "/documents/"+tok, ""); st != 404 {
		t.Error("an expired link still works")
	}
	if st, _ := doJSON(t, admin, "GET", "/documents/xyz", ""); st != 404 {
		t.Error("a malformed token was accepted")
	}

	if st, _ := doJSON(t, other, "DELETE", "/endpoints/"+ep, ""); st != 404 {
		t.Error("another tenant deleted an endpoint")
	}
	if st, _ := doJSON(t, admin, "DELETE", "/endpoints/"+ep, ""); st != 200 {
		t.Error("delete failed")
	}
}
