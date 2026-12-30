package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func numbersDB(t *testing.T, more ...interface{}) *gorm.DB {
	t.Helper()
	return newTestDB(t, append([]interface{}{&models.Tenant{}, &models.Extension{}, &models.Destination{}, &models.NumberGroup{}, &models.SystemNumber{},
		&models.Location{}, &models.RoutingGrant{}, &models.Gateway{}, &models.MessagingProvider{}, &models.MessagingNumber{}, &models.SMSNumberAssignment{},
		&models.DefaultOutboundRoute{}, &models.NumberList{}}, more...)...)
}

// One list of numbers: the provider gives, moves and takes back its own, and
// a tenant adds those on its own trunk, or others when it's allowed to.
func TestOneNumberList(t *testing.T) {
	db := numbersDB(t)
	h := &Handler{DB: db}
	for i, name := range []string{"One", "Two"} {
		db.Create(&models.Tenant{ID: uint(i + 1), Name: name, Domain: name + ".test"})
	}
	mine, theirs, provider := models.Gateway{GatewayName: "mine", ByTenant: true}, models.Gateway{GatewayName: "theirs", ByTenant: true}, models.Gateway{GatewayName: "carrier"}
	one, two := uint(1), uint(2)
	mine.TenantID, theirs.TenantID = &one, &two
	db.Create(&mine)
	db.Create(&theirs)
	db.Create(&provider)

	sys := fiber.New()
	sys.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleSystemAdmin)
		return c.Next()
	})
	sys.Get("/numbers", h.ListSystemNumbers)
	sys.Post("/numbers", h.CreateSystemNumber)
	sys.Put("/numbers/:id", h.UpdateSystemNumber)
	sys.Delete("/numbers/:id", h.DeleteSystemNumber)
	sys.Post("/numbers/:id/assign", h.AssignNumberToTenant)
	sys.Post("/numbers/:id/unassign", h.UnassignNumber)
	sys.Put("/tenants/:id/routing", h.SetTenantRouting)
	tenant := func(id uint) *fiber.App {
		a := tenantApp(id)
		a.Get("/numbers", h.ListNumbers)
		a.Post("/numbers", h.CreateNumber)
		a.Put("/numbers/:id", h.UpdateNumber)
		a.Delete("/numbers/:id", h.DeleteNumber)
		return a
	}
	t1, t2 := tenant(1), tenant(2)
	do := func(a *fiber.App, method, path, body string, want int, has string) uint {
		t.Helper()
		st, raw := doJSON(t, a, method, path, body)
		if st != want || !strings.Contains(string(raw), has) {
			t.Fatalf("%s %s %s: %d %s, want %d %s", method, path, body, st, raw, want, has)
		}
		var r struct {
			ID   uint
			Data json.RawMessage
		}
		json.Unmarshal(raw, &r)
		if r.ID == 0 {
			json.Unmarshal(r.Data, &r)
		}
		return r.ID
	}
	holder := func(number string, want uint) models.Destination {
		t.Helper()
		var d []models.Destination
		db.Where("destination_number = ?", number).Find(&d)
		if want == 0 && len(d) == 0 {
			return models.Destination{}
		}
		if len(d) != 1 || d[0].TenantID != want {
			t.Fatalf("%s is held by %+v, want tenant %d", number, d, want)
		}
		return d[0]
	}
	row := func(id uint) (n models.SystemNumber) { db.First(&n, id); return }

	// The provider's: spare, given in the form, moved, taken back.
	const a = "+15125550101"
	do(sys, "POST", "/numbers", `{"phone_number":"front desk"}`, 400, "country code")
	do(sys, "POST", "/numbers", `{"phone_number":"`+a+`","gateway_id":`+itoa(mine.ID)+`}`, 400, "isn't one of yours")
	id := do(sys, "POST", "/numbers", `{"phone_number":"(512) 555-0101","gateway_id":`+itoa(provider.ID)+`}`, 201, `"trunk":"carrier"`)
	do(sys, "POST", "/numbers", `{"phone_number":"`+a+`"}`, 409, "already")
	path := "/numbers/" + itoa(id)
	holder(a, 0)
	do(sys, "PUT", path, `{"tenant_id":99}`, 400, "Tenant not found")
	do(sys, "PUT", path, `{"tenant_id":1,"description":"Main"}`, 200, `"status":"assigned"`)
	first := holder(a, 1)
	do(sys, "PUT", path, `{"description":"Main line"}`, 200, "") // leaves the tenant alone
	do(sys, "POST", path+"/assign", `{"tenant_id":1}`, 200, "")
	if holder(a, 1).ID != first.ID {
		t.Error("giving it to the same tenant replaced its entry")
	}
	loc := models.Location{TenantID: 1, Name: "Office", SystemNumberID: &id}
	db.Create(&loc)
	do(sys, "POST", path+"/assign", `{"tenant_id":2}`, 200, `"name":"Two"`)
	holder(a, 2)
	if db.First(&loc, loc.ID); loc.SystemNumberID != nil {
		t.Error("the first tenant's location still shows the number")
	}
	do(sys, "PUT", path, `{"tenant_id":null}`, 200, `"status":"available"`)
	holder(a, 0)
	do(sys, "POST", path+"/unassign", "", 400, "No tenant")

	// A tenant: not on the provider's trunks, nor one the provider has.
	const b = "+15125550102"
	add := func(number string, trunk uint) string {
		s := `{"destination_number":"` + number + `","destination_type":"hangup"`
		if trunk > 0 {
			s += `,"own_trunk_id":` + itoa(trunk)
		}
		return s + "}"
	}
	do(t1, "POST", "/numbers", add(b, 0), 403, "provider")
	do(t1, "POST", "/numbers", add(b, mine.ID), 400, "own trunks") // not allowed any
	db.Create(&models.RoutingGrant{TenantID: 1, Kind: models.GrantOwnTrunks, TargetID: 2})
	do(t1, "GET", "/numbers", "", 200, `"may_add":false`)
	do(t1, "GET", "/numbers", "", 200, `"name":"mine"`)
	do(t1, "POST", "/numbers", add(b, theirs.ID), 400, "own trunks")
	do(t1, "POST", "/numbers", add(a, mine.ID), 409, "provider's numbers")
	do(t1, "POST", "/numbers", `{"destination_number":"`+b+`","destination_number_regex":".*","destination_type":"hangup","own_trunk_id":`+itoa(mine.ID)+`}`, 403, "pattern")
	own := do(t1, "POST", "/numbers", add(b, mine.ID), 201, "")
	do(t1, "POST", "/numbers", add(b, mine.ID), 409, "already have")
	do(t1, "PUT", "/numbers/"+itoa(own), `{"own_trunk_id":null}`, 403, "provider")
	do(sys, "GET", "/numbers?tenant_id=1", "", 200, `"by_tenant":true`)
	do(sys, "GET", "/numbers?tenant_id=1", "", 200, `"trunk":"mine"`)
	do(sys, "POST", "/numbers", `{"phone_number":"512-555-0102"}`, 409, "already")
	do(t1, "DELETE", "/numbers/"+itoa(own), "", 204, "")
	do(sys, "GET", "/numbers?tenant_id=1", "", 200, `"data":[]`)
	var gone int64
	if db.Model(&models.SystemNumber{}).Where("phone_number = ?", b).Count(&gone); gone != 0 {
		t.Error("a number of the tenant's own became the provider's when removed")
	}

	// One the provider gave: the tenant says where it rings, and no more.
	do(sys, "POST", path+"/assign", `{"tenant_id":1}`, 200, "")
	given := "/numbers/" + itoa(holder(a, 1).ID)
	do(t1, "PUT", given, `{"destination_type":"hangup"}`, 200, "")
	do(t1, "PUT", given, `{"destination_number":"+15125550109"}`, 403, "provider")
	do(t1, "PUT", given, `{"own_trunk_id":`+itoa(mine.ID)+`}`, 403, "provider")
	do(t1, "PUT", given, `{"destination_number_regex":".*"}`, 403, "pattern")
	do(t1, "DELETE", given, "", 403, "provider")
	do(t2, "PUT", given, `{"description":"x"}`, 404, "")

	// Allowed to add and remove numbers.
	do(sys, "PUT", "/tenants/1/routing", `{"trunks":[],"global_routes":[],"add_numbers":true}`, 200, `"add_numbers":true`)
	do(sys, "PUT", "/tenants/1/routing", `{"trunks":[],"global_routes":[]}`, 200, `"add_numbers":true`)
	do(t1, "GET", "/numbers", "", 200, `"may_add":true`)
	do(t1, "POST", "/numbers", add("+15125550103", 0), 201, "")
	do(t2, "POST", "/numbers", add("+15125550103", 0), 403, "")
	do(t1, "DELETE", given, "", 204, "")
	if n := row(id); n.TenantID != nil || n.Status != models.NumberStatusAvailable {
		t.Errorf("given up, the number is %+v", n)
	}
	do(t1, "POST", "/numbers", add(a, 0), 409, "provider's numbers")
	do(sys, "PUT", "/tenants/1/routing", `{"trunks":[],"global_routes":[],"add_numbers":false}`, 200, `"add_numbers":false`)

	// Handed to the tenant's own trunk and back, it rings where it did.
	do(sys, "PUT", path, `{"own_trunk_id":`+itoa(mine.ID)+`}`, 400, "Pick the tenant")
	do(sys, "PUT", path, `{"tenant_id":1,"gateway_id":`+itoa(provider.ID)+`}`, 200, `"trunk":"carrier"`)
	was := holder(a, 1)
	do(t1, "PUT", "/numbers/"+itoa(was.ID), `{"destination_type":"hangup"}`, 200, "")
	db.Create(&models.Location{TenantID: 1, Name: "Shop", SystemNumberID: &id})
	do(sys, "PUT", path, `{"own_trunk_id":`+itoa(theirs.ID)+`}`, 400, "isn't this tenant's")
	do(sys, "PUT", path, `{"own_trunk_id":`+itoa(provider.ID)+`}`, 400, "isn't this tenant's")
	db.Create(&models.Destination{TenantID: 2, DestinationNumber: a, Enabled: true, OwnTrunkID: &theirs.ID}) // gets no calls, and mustn't start to
	do(sys, "PUT", path, `{"own_trunk_id":`+itoa(mine.ID)+`}`, 200, `"trunk":"mine"`)
	if d, n := holder(a, 1), row(id); d.ID != was.ID || d.DestinationType != "hangup" || d.OwnTrunkID == nil || *d.OwnTrunkID != mine.ID || !n.ByTenant || n.GatewayID != nil {
		t.Errorf("handed over: %+v, %+v", d, n)
	}
	do(sys, "PUT", path, `{"description":"Shop"}`, 200, `"own_trunk_id":`+itoa(mine.ID)) // leaves the trunk alone
	do(sys, "PUT", path, `{"tenant_id":2,"own_trunk_id":`+itoa(theirs.ID)+`}`, 400, "isn't allowed trunks")
	do(sys, "PUT", path, `{"own_trunk_id":null,"gateway_id":`+itoa(provider.ID)+`}`, 200, `"trunk":"carrier"`)
	if d, n := holder(a, 1), row(id); d.ID != was.ID || d.OwnTrunkID != nil || n.ByTenant {
		t.Errorf("brought back: %+v, %+v", d, n)
	}
	var shop models.Location
	if db.First(&shop, "name = ?", "Shop"); shop.SystemNumberID == nil {
		t.Error("the location lost its number")
	}
	do(t1, "DELETE", "/numbers/"+itoa(was.ID), "", 403, "provider")
	do(sys, "PUT", path, `{"own_trunk_id":`+itoa(mine.ID)+`}`, 200, "")
	do(t1, "PUT", "/numbers/"+itoa(was.ID), `{"own_trunk_id":`+itoa(theirs.ID)+`}`, 400, "own trunks")
	do(sys, "PUT", path, `{"tenant_id":2}`, 200, `"by_tenant":false`) // moved, it's off the first one's trunk
	holder(a, 2)
	do(sys, "PUT", path, `{"tenant_id":null}`, 200, `"status":"available"`)
	const e = "+15125550105"
	do(sys, "POST", "/numbers", `{"phone_number":"`+e+`","tenant_id":2,"own_trunk_id":`+itoa(theirs.ID)+`}`, 400, "isn't allowed trunks")
	made := do(sys, "POST", "/numbers", `{"phone_number":"`+e+`","tenant_id":1,"own_trunk_id":`+itoa(mine.ID)+`}`, 201, `"by_tenant":true`)
	do(sys, "DELETE", "/numbers/"+itoa(made), "", 200, "")

	// Texts go with the number, and deleting it takes it from the tenant.
	provs := models.MessagingProvider{Name: "Texts"}
	db.Create(&provs)
	do(sys, "POST", path+"/assign", `{"tenant_id":1}`, 200, "")
	text := models.MessagingNumber{PhoneNumber: a, ProviderID: provs.ID, TenantID: &one, SMSEnabled: true, Enabled: true}
	db.Create(&text)
	do(sys, "POST", path+"/assign", `{"tenant_id":2}`, 200, "")
	if db.First(&text, text.ID); text.TenantID == nil || *text.TenantID != 2 || !holder(a, 2).SMSEnabled {
		t.Errorf("texts stayed behind: %+v", text)
	}
	do(sys, "DELETE", path, "", 200, "")
	holder(a, 0)
	do(sys, "GET", "/numbers", "", 200, "+15125550103")
}
