package handlers

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func contactFixture(t *testing.T) (*gorm.DB, *fiber.App) {
	t.Helper()
	db, _ := newIVRFixture(t)
	if err := db.AutoMigrate(&models.Contact{}, &models.PersonalContact{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1})
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	app.Get("/contacts", h.ListContacts)
	app.Post("/contacts", h.CreateContact)
	app.Get("/contacts/lookup", h.GetContactByPhone)
	app.Get("/contacts/export", h.ExportContacts)
	app.Put("/contacts/phonebook", h.UpdatePhonebook)
	app.Post("/contacts/import/check", h.CheckContactImport)
	app.Post("/contacts/import", h.ImportContacts)
	app.Post("/contacts/delete", h.DeleteContacts)
	app.Put("/contacts/:id", h.UpdateContact)
	app.Delete("/contacts/:id", h.DeleteContact)
	return db, app
}

func importContacts(t *testing.T, app *fiber.App, path, text string, want int) contactPlan {
	t.Helper()
	st, resp := ivrRequest(t, app, "POST", "/contacts/"+path, map[string]string{"secret_text": text})
	if st != want {
		t.Fatalf("%s: %d %s", path, st, resp)
	}
	var out struct{ Data contactPlan }
	if err := json.Unmarshal([]byte(resp), &out); err != nil {
		t.Fatal(err)
	}
	return out.Data
}

func (p contactPlan) sum() string { return fmt.Sprint(p.Add, p.Change, p.Same, p.Skip) }

func TestContactsAreCheckedAndSearched(t *testing.T) {
	db, app := contactFixture(t)
	theirs := models.Contact{TenantID: 2, FirstName: "Theirs", Phone: "604 555 0101"}
	db.Create(&theirs)
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"first_name":"Ana","last_name":"Lopez","company":"Acme","phone":"(604) 555-0101","tenant_id":2,"id":99}`, 201},
		{`{"company":"Bolt 100%","mobile_phone":"+1 604 555 0102 x12"}`, 201},
		{`{"phone":"6045550103"}`, 400},
		{`{"first_name":"No way to reach"}`, 400},
		{`{"first_name":"Bad","phone":"call me"}`, 400},
		{`{"first_name":"Bad","phone":"()"}`, 400},
		{`{"first_name":"Bad","email":"nope"}`, 400},
	} {
		if st, resp := ivrRequest(t, app, "POST", "/contacts", json.RawMessage(c.body)); st != c.want {
			t.Errorf("%s: %d %s", c.body, st, resp)
		}
	}
	var ana models.Contact
	db.Where("first_name = 'Ana'").First(&ana)
	if ana.TenantID != 1 || ana.ID == 99 {
		t.Errorf("made in tenant %d with id %d", ana.TenantID, ana.ID)
	}
	for search, want := range map[string]int64{"": 2, "ana%20acme": 1, "ana%20bolt": 0, "5550101": 1, "604-555": 2, "%2B1%20604%20555%200102": 1, "100%25": 1, "_": 0, "theirs": 0} {
		_, resp := ivrRequest(t, app, "GET", "/contacts?search="+search, nil)
		var out struct{ Total int64 }
		json.Unmarshal([]byte(resp), &out)
		if out.Total != want {
			t.Errorf("search %q found %d, want %d", search, out.Total, want)
		}
	}
	for phone, want := range map[string]int{"6045550101": 200, "%2B16045550101": 200, "16045550102": 200, "6045550199": 404, "anonymous": 404} {
		if st, resp := ivrRequest(t, app, "GET", "/contacts/lookup?phone="+phone, nil); st != want || strings.Contains(resp, "Theirs") {
			t.Errorf("lookup %s: %d %s", phone, st, resp)
		}
	}
	if st, _ := ivrRequest(t, app, "PUT", fmt.Sprintf("/contacts/%d", theirs.ID), map[string]string{"first_name": "X"}); st != 404 {
		t.Errorf("another tenant's contact was changed: %d", st)
	}
	if st, _ := ivrRequest(t, app, "DELETE", fmt.Sprintf("/contacts/%d", theirs.ID), nil); st != 404 {
		t.Errorf("another tenant's contact was deleted: %d", st)
	}
	// The count has to be what the admin saw.
	if st, _ := ivrRequest(t, app, "POST", "/contacts/delete", map[string]any{"count": 1}); st != 409 {
		t.Errorf("a changed list was deleted: %d", st)
	}
	if st, _ := ivrRequest(t, app, "POST", "/contacts/delete", map[string]any{"count": 1, "search": "acme"}); st != 200 {
		t.Error("the search wasn't deleted")
	}
	var left int64
	if db.Model(&models.Contact{}).Count(&left); left != 2 { // Bolt, and the other tenant's
		t.Errorf("%d are left", left)
	}
}

func TestContactImport(t *testing.T) {
	db, app := contactFixture(t)
	db.Create(&models.Contact{TenantID: 1, FirstName: "Ana", LastName: "Lopez", Phone: "+1 604-555-0101", Notes: "VIP"})
	db.Create(&models.Contact{TenantID: 2, FirstName: "Theirs", Phone: "6045550102"})

	file := "First Name;Last Name;Organization Name;Phone 1 - Value;Mobile Phone;E-mail Address;Birthday;Phone\n" +
		"Ana;Lopez;Acme;6045550101;;ana@example.com;;\n" + // changes: company, email
		"Bo;Chen;;(604) 555-0102;604.555.0103;;;\n" + // the other tenant's number isn't ours
		"Cy;Reed;;604 555 0102;;;;\n" + // shares a number
		"Bo;Chen;;16045550102;;;;\n" + // the same again
		";;;6045550104;;;;\n" + // nobody
		"Di;;;see notes;;di@example.com;;\n" +
		"Ed;;;see notes;;;;\n"
	p := importContacts(t, app, "import/check", file, 200)
	if p.sum() != "3 1 0 3" {
		t.Fatalf("plan is %s: %+v", p.sum(), p)
	}
	if n := strings.Join(p.Notes, ""); !strings.Contains(n, "Birthday, Phone") {
		t.Errorf("unused columns: %s", n)
	}
	var n int64
	if db.Model(&models.Contact{}).Count(&n); n != 2 {
		t.Fatalf("the check saved something: %d", n)
	}
	importContacts(t, app, "import", file, 200)
	var ana models.Contact
	db.Where("first_name = 'Ana'").First(&ana)
	if ana.Company != "Acme" || ana.Email != "ana@example.com" || ana.Notes != "VIP" {
		t.Errorf("Ana is now %+v", ana)
	}
	if p := importContacts(t, app, "import", file, 200); p.sum() != "0 1 3 3" && p.sum() != "0 0 4 3" {
		t.Errorf("sent again: %s", p.sum())
	}
	if db.Model(&models.Contact{}).Where("tenant_id = 1").Count(&n); n != 4 {
		t.Errorf("there are %d contacts", n)
	}

	// An export goes back in without changing anything.
	db.Create(&models.Contact{TenantID: 1, DisplayName: "=cmd()", Phone: "+44 20 7946 0000", Email: "x@example.com"})
	_, csv := ivrRequest(t, app, "GET", "/contacts/export", nil)
	if strings.Contains(csv, ",=cmd") || !strings.Contains(csv, "'=cmd()") || strings.Contains(csv, "Theirs") || !strings.Contains(csv, ",+1 604-555-0101") && !strings.Contains(csv, ",6045550101") {
		t.Errorf("export:\n%s", csv)
	}
	if p := importContacts(t, app, "import/check", csv, 200); p.sum() != "0 0 5 0" {
		t.Errorf("the export goes back in as %s\n%s", p.sum(), csv)
	}

	// A number with a new name renames the contact, and says so.
	p = importContacts(t, app, "import/check", "Name,Phone\nAna Diaz,604 555 0101\n", 200)
	if p.sum() != "0 1 0 0" || !strings.Contains(strings.Join(p.Rows[0].Notes, ""), "Ana Lopez") {
		t.Errorf("renaming: %+v", p.Rows[0])
	}
	for _, bad := range []string{"", "Name,Phone\n", "Phone\n604\n", "Name\nAna\n"} {
		if p := importContacts(t, app, "import", bad, 409); len(p.Problems) != 1 {
			t.Errorf("%q: %+v", bad, p)
		}
	}
}

// The phonebook is a tenant's own, opens only with its secret, and only once
// it's turned on.
func TestPhonebookFiles(t *testing.T) {
	f := newDevSecFixture(t)
	if err := f.db.AutoMigrate(&models.Contact{}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &models.Contact{TenantID: f.a.tenant.ID, FirstName: `A "&" <B>`, LastName: "Lopez", Phone: "+1 (604) 555-0101 x9", MobilePhone: "604.555.0102"})
	mustCreate(t, f.db, &models.Contact{TenantID: f.a.tenant.ID, Company: "Mail only", Email: "m@example.com"})
	mustCreate(t, f.db, &models.Contact{TenantID: f.b.tenant.ID, FirstName: "Theirs", Phone: "6045550199"})
	dir := func(x *devSecTenant, secret string) string {
		return "/provision/" + x.tenant.UUID.String() + "/" + secret + "/"
	}
	files := []string{"phonebook-yealink.xml", "phonebook.xml", "000000000000-directory.xml"}
	for _, name := range files {
		if code, _ := f.fetch(t, dir(&f.a, f.a.secret)+name); code != 404 {
			t.Errorf("%s is there before it's turned on: %d", name, code)
		}
	}
	if _, body := f.fetch(t, dir(&f.a, f.a.secret)+f.a.device.MAC+".cfg"); strings.Contains(body, "phonebook-yealink") {
		t.Error("the phone is told of contacts before they're turned on")
	}
	f.db.Model(&models.Tenant{}).Where("id > 0").Update("phonebook_on_phones", true)
	for _, name := range files {
		code, body := f.fetch(t, dir(&f.a, f.a.secret)+name)
		if code != 200 || !strings.Contains(body, "+16045550101") || !strings.Contains(body, "6045550102") || strings.Contains(body, "Theirs") || strings.Contains(body, "Mail only") {
			t.Errorf("%s: %d\n%s", name, code, body)
		}
		d := xml.NewDecoder(strings.NewReader(body))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Errorf("%s isn't XML: %v\n%s", name, err, body)
				break
			}
		}
		if code, body := f.fetch(t, dir(&f.a, f.b.secret)+name); code != 404 || body != "Not found" {
			t.Errorf("%s with another tenant's secret: %d", name, code)
		}
	}
	// A phone's own directory isn't its settings.
	if code, body := f.fetch(t, dir(&f.a, f.a.secret)+f.a.device.MAC+"-directory.xml"); code != 404 || strings.Contains(body, "sip-pass") {
		t.Errorf("a phone's own directory: %d %.80s", code, body)
	}
	_, body := f.fetch(t, dir(&f.a, f.a.secret)+f.a.device.MAC+".cfg")
	if !strings.Contains(body, "/"+f.a.secret+"/phonebook-yealink.xml") || strings.Contains(body, "file=directory.xml") {
		t.Error("the phone isn't told where the contacts are")
	}
}
