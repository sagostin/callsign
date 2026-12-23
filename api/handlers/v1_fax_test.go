package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func keyRequest(t *testing.T, app *fiber.App, method, path, token, body string, hdr ...string) (int, []byte, map[string]string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	h := map[string]string{}
	for k := range resp.Header {
		h[k] = resp.Header.Get(k)
	}
	return resp.StatusCode, raw, h
}

func problemCode(raw []byte) string {
	var p struct{ Code string }
	json.Unmarshal(raw, &p)
	return p.Code
}

// Keys are made by tenant admins (the token is shown once), work only for
// their tenant, scopes and boxes, and stop working when revoked or
// expired. Retried POSTs with an Idempotency-Key get the first answer.
func TestV1FaxAPI(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.FaxBox{}, &models.FaxJob{}, &models.APIKey{}, &models.APIIdempotency{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	boxA := models.FaxBox{TenantID: 1, Name: "Front", DID: "5550001", Enabled: true, UUID: uuid.New()}
	boxB := models.FaxBox{TenantID: 1, Name: "Lab", DID: "5550002", Enabled: true, UUID: uuid.New()}
	boxC := models.FaxBox{TenantID: 2, Name: "Theirs", DID: "5550003", Enabled: true, UUID: uuid.New()}
	db.Create(&boxA)
	db.Create(&boxB)
	db.Create(&boxC)
	job := func(box *models.FaxBox, dir, status string) models.FaxJob {
		j := models.FaxJob{UUID: uuid.New(), TenantID: box.TenantID, FaxBoxID: &box.ID, Direction: dir, Status: status, CalleeNumber: "5559999"}
		db.Create(&j)
		return j
	}
	a1 := job(&boxA, "outbound", models.FaxStatusQueued)
	a2 := job(&boxA, "inbound", models.FaxStatusComplete)
	b1 := job(&boxB, "outbound", models.FaxStatusQueued)
	c1 := job(&boxC, "outbound", models.FaxStatusQueued)

	// Admin side.
	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Get("/keys", h.ListAPIKeys)
	admin.Post("/keys", h.CreateAPIKey)
	admin.Put("/keys/:id", h.UpdateAPIKey)
	admin.Delete("/keys/:id", h.RevokeAPIKey)
	for body, want := range map[string]string{
		`{"name":"","scopes":["faxes:read"]}`:                                                                   "name",
		`{"name":"x","scopes":["admin"]}`:                                                                       "isn't a scope",
		`{"name":"x","scopes":["faxes:read"],"allowed_ips":["nope"]}`:                                           "IP address",
		`{"name":"x","scopes":["faxes:read"],"expires_at":"2001-01-01T00:00:00Z"}`:                              "future",
		`{"name":"x","scopes":["faxes:read"],"constraints":{"fax_boxes":[` + strconv.Itoa(int(boxC.ID)) + `]}}`: "fax boxes",
	} {
		if st, raw := doJSON(t, admin, "POST", "/keys", body); st != 400 || !strings.Contains(string(raw), want) {
			t.Fatalf("%s: %d %s", body, st, raw)
		}
	}
	mk := func(body string) (models.APIKey, string) {
		st, raw := doJSON(t, admin, "POST", "/keys", body)
		if st != 201 {
			t.Fatalf("create: %d %s", st, raw)
		}
		var out struct {
			Key   models.APIKey
			Token string
		}
		json.Unmarshal(raw, &out)
		if strings.Contains(string(raw), "secret_hash") || !strings.HasPrefix(out.Token, out.Key.Prefix+"_") {
			t.Fatalf("create answer: %s", raw)
		}
		return out.Key, out.Token
	}
	full, fullTok := mk(`{"name":"Billing","scopes":["faxes:read","faxes:send"]}`)
	_, readTok := mk(`{"name":"Reader","scopes":["faxes:read"]}`)
	_, labTok := mk(`{"name":"Lab only","scopes":["faxes:read","faxes:send"],"constraints":{"fax_boxes":[` + strconv.Itoa(int(boxB.ID)) + `]}}`)
	_, ipTok := mk(`{"name":"Office","scopes":["faxes:read"],"allowed_ips":["203.0.113.0/24"]}`)
	if st, raw := doJSON(t, admin, "GET", "/keys", ""); st != 200 || strings.Contains(string(raw), fullTok) || !strings.Contains(string(raw), `"faxes:send"`) {
		t.Fatalf("list: %d %s", st, raw)
	}

	// Public side.
	fh := &FaxHandler{Handler: h}
	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)), middleware.Idempotent(db))
	v1.Get("/fax-boxes", middleware.RequireScope("faxes:read", "faxes:send"), fh.V1ListFaxBoxes)
	v1.Get("/faxes", middleware.RequireScope("faxes:read"), fh.V1ListFaxes)
	v1.Post("/faxes", middleware.RequireScope("faxes:send"), fh.V1SendFax)
	v1.Get("/faxes/:id", middleware.RequireScope("faxes:read"), fh.V1GetFax)
	v1.Post("/faxes/:id/cancel", middleware.RequireScope("faxes:send"), fh.V1CancelFax)

	for _, c := range []struct{ tok, code string }{
		{"", "unauthorized"}, {"eyJhbGciOiJIUzI1NiJ9.e30.x", "invalid_key"}, {fullTok + "x", "invalid_key"}, {ipTok, "ip_not_allowed"},
	} {
		if st, raw, _ := keyRequest(t, v1, "GET", "/faxes", c.tok, ""); st/100 != 4 || problemCode(raw) != c.code {
			t.Fatalf("%q: %d %s", c.tok, st, raw)
		}
	}

	// A full key sees its tenant's faxes only, newest first, in pages.
	st, raw, hdr := keyRequest(t, v1, "GET", "/faxes?limit=2", fullTok, "")
	var page struct {
		Data       []V1Fax
		NextCursor string `json:"next_cursor"`
	}
	json.Unmarshal(raw, &page)
	if st != 200 || len(page.Data) != 2 || page.Data[0].ID != b1.UUID.String() || page.NextCursor == "" || hdr["Ratelimit-Remaining"] == "" {
		t.Fatalf("page 1: %d %s %v", st, raw, hdr)
	}
	_, raw, _ = keyRequest(t, v1, "GET", "/faxes?limit=2&cursor="+page.NextCursor, fullTok, "")
	json.Unmarshal(raw, &page)
	if len(page.Data) != 1 || page.Data[0].ID != a1.UUID.String() || page.NextCursor != "" {
		t.Fatalf("page 2: %s", raw)
	}
	if _, raw, _ := keyRequest(t, v1, "GET", "/faxes?direction=inbound", fullTok, ""); !strings.Contains(string(raw), a2.UUID.String()) || strings.Contains(string(raw), a1.UUID.String()) {
		t.Fatalf("inbound filter: %s", raw)
	}
	if st, raw, _ := keyRequest(t, v1, "GET", "/faxes/"+c1.UUID.String(), fullTok, ""); st != 404 || problemCode(raw) != "not_found" {
		t.Fatalf("another tenant's fax: %d %s", st, raw)
	}

	// Scopes and box limits.
	if st, raw, _ := keyRequest(t, v1, "POST", "/faxes/"+a1.UUID.String()+"/cancel", readTok, ""); st != 403 || problemCode(raw) != "insufficient_scope" {
		t.Fatalf("read key cancelled: %d %s", st, raw)
	}
	if _, raw, _ := keyRequest(t, v1, "GET", "/fax-boxes", labTok, ""); !strings.Contains(string(raw), `"Lab"`) || strings.Contains(string(raw), `"Front"`) {
		t.Fatalf("lab key boxes: %s", raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/faxes/"+a1.UUID.String(), labTok, ""); st != 404 {
		t.Fatalf("lab key read the front box's fax: %d", st)
	}
	send := `{"fax_box_id":` + strconv.Itoa(int(boxA.ID)) + `,"to":"5551234567","documents":[{"filename":"a.pdf","content_base64":"JVBERi0xLjQ="}]}`
	if st, raw, _ := keyRequest(t, v1, "POST", "/faxes", labTok, send); st != 403 || problemCode(raw) != "out_of_scope" {
		t.Fatalf("lab key sent from the front box: %d %s", st, raw)
	}
	for body, code := range map[string]string{
		`{"fax_box_id":1,"to":"5551234567"}`: "no_document",
		`{"fax_box_id":1,"to":"5551234567","documents":[{"filename":"a.pdf","content_base64":"%%%"}]}`:                                   "invalid_document",
		`{"fax_box_id":` + strconv.Itoa(int(boxC.ID)) + `,"to":"5551234567","documents":[{"filename":"a.pdf","content_base64":"JVBE"}]}`: "fax_box_not_found",
		`{"fax_box_id":` + strconv.Itoa(int(boxA.ID)) + `,"to":"call me","documents":[{"filename":"a.pdf","content_base64":"JVBE"}]}`:    "invalid_recipient",
		`not json`: "invalid_request",
	} {
		if st, raw, _ := keyRequest(t, v1, "POST", "/faxes", fullTok, body); st/100 != 4 || problemCode(raw) != code {
			t.Fatalf("%s: %d %s", body, st, raw)
		}
	}

	// Idempotent cancel: the retry replays the first answer.
	path := "/faxes/" + a1.UUID.String() + "/cancel"
	st, first, _ := keyRequest(t, v1, "POST", path, fullTok, "", "Idempotency-Key", "k-1")
	if st != 200 || !strings.Contains(string(first), `"cancelled"`) {
		t.Fatalf("cancel: %d %s", st, first)
	}
	st, again, hdr := keyRequest(t, v1, "POST", path, fullTok, "", "Idempotency-Key", "k-1")
	if st != 200 || string(again) != string(first) || hdr["Idempotent-Replayed"] != "true" {
		t.Fatalf("replay: %d %s %v", st, again, hdr)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", path, fullTok, ""); st != 409 || problemCode(raw) != "already_finished" {
		t.Fatalf("cancel without the key: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/faxes/"+b1.UUID.String()+"/cancel", fullTok, "", "Idempotency-Key", "k-1"); st != 422 || problemCode(raw) != "idempotency_key_reused" {
		t.Fatalf("key reused: %d %s", st, raw)
	}

	// Revoked and expired keys stop working; the update API changes scopes.
	if st, raw := doJSON(t, admin, "PUT", "/keys/"+strconv.Itoa(int(full.ID)), `{"name":"Billing","scopes":["faxes:read"]}`); st != 200 {
		t.Fatalf("update: %d %s", st, raw)
	}
	if st, raw, _ := keyRequest(t, v1, "POST", "/faxes/"+b1.UUID.String()+"/cancel", fullTok, ""); st != 403 || problemCode(raw) != "insufficient_scope" {
		t.Fatalf("after losing faxes:send: %d %s", st, raw)
	}
	db.Model(&models.APIKey{}).Where("name = ?", "Reader").Update("expires_at", time.Now().Add(-time.Minute))
	if st, raw, _ := keyRequest(t, v1, "GET", "/faxes", readTok, ""); st != 401 || problemCode(raw) != "key_expired" {
		t.Fatalf("expired: %d %s", st, raw)
	}
	doJSON(t, admin, "DELETE", "/keys/"+strconv.Itoa(int(full.ID)), "")
	if st, raw, _ := keyRequest(t, v1, "GET", "/faxes", fullTok, ""); st != 401 || problemCode(raw) != "key_revoked" {
		t.Fatalf("revoked: %d %s", st, raw)
	}
	if st, _ := doJSON(t, admin, "PUT", "/keys/"+strconv.Itoa(int(full.ID)), `{"name":"x","scopes":["faxes:read"]}`); st != 409 {
		t.Fatalf("edited a revoked key: %d", st)
	}
	db.Model(&models.Tenant{}).Where("id = 1").Update("enabled", false)
	if st, raw, _ := keyRequest(t, v1, "GET", "/faxes", labTok, ""); st != 403 || problemCode(raw) != "tenant_disabled" {
		t.Fatalf("disabled tenant: %d %s", st, raw)
	}
}

func TestRateLimiter(t *testing.T) {
	l := middleware.NewRateLimiter(1, 2)
	ok1, _, _ := l.Take(1)
	ok2, _, _ := l.Take(1)
	ok3, _, wait := l.Take(1)
	okOther, _, _ := l.Take(2)
	if !ok1 || !ok2 || ok3 || wait <= 0 || !okOther {
		t.Fatalf("%v %v %v %v %v", ok1, ok2, ok3, wait, okOther)
	}
}
