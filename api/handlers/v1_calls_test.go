package handlers

import (
	"encoding/json"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// POST /v1/calls needs calls:originate; a key calls outside numbers only
// if its limits allow it, and sees only its own calls. (No switch here, so
// a call that passes every check gets 503.)
func TestV1Calls(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.CallRequest{}, &models.APIKey{}, &models.APIIdempotency{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "101", Enabled: true})
	db.Create(&models.Extension{TenantID: 1, Extension: "102", Enabled: true})

	h := &Handler{DB: db}
	admin := tenantApp(1)
	admin.Post("/keys", h.CreateAPIKey)
	mk := func(body string) (int, string) {
		st, raw := doJSON(t, admin, "POST", "/keys", body)
		var out struct{ Token string }
		json.Unmarshal(raw, &out)
		return st, out.Token
	}
	if st, _ := mk(`{"name":"Bad","scopes":["calls:originate"],"constraints":{"originate":{"max_concurrent":500}}}`); st != 400 {
		t.Fatalf("limit over the cap: %d", st)
	}
	_, inside := mk(`{"name":"Inside","scopes":["calls:originate"]}`)
	_, outside := mk(`{"name":"Outside","scopes":["calls:originate"],"constraints":{"originate":{"allow_external":true,"max_concurrent":2}}}`)
	_, other := mk(`{"name":"Fax","scopes":["faxes:read"]}`)

	v1 := fiber.New()
	v1.Use(middleware.RequireAPIKey(db, middleware.NewRateLimiter(1000, 1000)), middleware.Idempotent(db))
	v1.Post("/calls", middleware.RequireScope("calls:originate"), h.V1PlaceCall)
	v1.Get("/calls/:id", middleware.RequireScope("calls:originate"), h.V1GetCall)

	toNumber := `{"from":{"type":"extension","target":"101"},"to":{"type":"number","target":"+15551234"}}`
	toExt := `{"from":{"type":"extension","target":"101"},"to":{"type":"extension","target":"102"}}`
	for _, c := range []struct {
		tok, body string
		status    int
		code      string
	}{
		{other, toExt, 403, "insufficient_scope"},
		{inside, toNumber, 403, "out_of_scope"},
		{inside, `{"from":{"type":"extension","target":"999"},"to":{"type":"extension","target":"102"}}`, 404, "not_found"},
		{inside, `{"from":{"type":"extension","target":"101"}}`, 400, "invalid_to"},
		{inside, `{`, 400, "invalid_body"},
		{inside, toExt, 503, "switch_unavailable"},
		{outside, toNumber, 503, "switch_unavailable"},
	} {
		if st, raw, _ := keyRequest(t, v1, "POST", "/calls", c.tok, c.body); st != c.status || problemCode(raw) != c.code {
			t.Errorf("%s: got %d %s, want %d %s", c.body, st, raw, c.status, c.code)
		}
	}

	var outsideKey models.APIKey
	db.Where("name = ?", "Outside").First(&outsideKey)
	mine := models.CallRequest{TenantID: 1, APIKeyID: outsideKey.ID, FromExtension: "101", Status: models.CallReqRinging}
	db.Create(&mine)
	if st, raw, _ := keyRequest(t, v1, "GET", "/calls/"+mine.UUID.String(), outside, ""); st != 200 {
		t.Fatalf("own call: %d %s", st, raw)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/calls/"+mine.UUID.String(), inside, ""); st != 404 {
		t.Fatalf("another key's call: %d", st)
	}
	if st, _, _ := keyRequest(t, v1, "GET", "/calls/nope", outside, ""); st != 404 {
		t.Fatalf("bad id: %d", st)
	}
}

// The portal's click-to-call rings a plain user's own extension, whatever
// from_extension says, and refuses a user with no extension.
func TestPortalClickToCall(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.CallRequest{}, &models.User{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	ext := models.Extension{TenantID: 1, Extension: "101", Enabled: true}
	db.Create(&ext)
	db.Create(&models.Extension{TenantID: 1, Extension: "102", Enabled: true})
	h := &Handler{DB: db}
	app := func(extID *uint) *fiber.App {
		a := fiber.New()
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: 7, ExtensionID: extID})
			c.Locals("role", models.RoleUser)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		a.Post("/originate", h.OriginateCall)
		return a
	}
	user := app(&ext.ID)
	if st, raw := doJSON(t, user, "POST", "/originate", `{"from_extension":"102","to_number":"5551234"}`); st != 403 {
		t.Fatalf("someone else's extension: %d %s", st, raw)
	}
	// Passes every check; no switch here.
	if st, raw := doJSON(t, user, "POST", "/originate", `{"to_number":"102"}`); st != 503 {
		t.Fatalf("own extension: %d %s", st, raw)
	}
	if st, raw := doJSON(t, user, "POST", "/originate", `{"to_number":"555 XML other"}`); st != 400 {
		t.Fatalf("bad number: %d %s", st, raw)
	}
	if st, raw := doJSON(t, app(nil), "POST", "/originate", `{"from_extension":"101","to_number":"102"}`); st != 403 {
		t.Fatalf("no extension: %d %s", st, raw)
	}
}
