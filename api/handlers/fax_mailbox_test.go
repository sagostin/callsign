package handlers

import (
	"strconv"
	"strings"
	"testing"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// The mailbox is per box and tenant; the password is never returned, a
// blank one keeps the saved one, and turning it on needs a server, login,
// password and allowed senders.
func TestFaxMailboxSave(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "k")
	t.Setenv("ENCRYPTION_SALT", "s")
	db := newTestDB(t, &models.Tenant{}, &models.FaxBox{}, &models.FaxMailbox{})
	box := models.FaxBox{TenantID: 1, Name: "Box", DID: "5550001", Enabled: true}
	theirs := models.FaxBox{TenantID: 2, Name: "Theirs", DID: "5550002", Enabled: true}
	db.Create(&box)
	db.Create(&theirs)
	fh := &FaxHandler{Handler: &Handler{DB: db}}
	a := fiber.New()
	a.Use(func(c *fiber.Ctx) error {
		c.Locals("role", models.RoleTenantAdmin)
		c.Locals("tenant_id", uint(1))
		return c.Next()
	})
	a.Get("/boxes/:boxId/mailbox", fh.GetFaxMailbox)
	a.Put("/boxes/:boxId/mailbox", fh.SaveFaxMailbox)
	path := "/boxes/" + strconv.Itoa(int(box.ID)) + "/mailbox"

	if st, _ := doJSON(t, a, "GET", "/boxes/"+strconv.Itoa(int(theirs.ID))+"/mailbox", ""); st != 404 {
		t.Fatalf("another tenant's box: %d", st)
	}
	if st, raw := doJSON(t, a, "GET", path, ""); st != 200 || !strings.Contains(string(raw), `"port":993`) {
		t.Fatalf("blank mailbox: %d %s", st, raw)
	}
	for body, want := range map[string]string{
		`{"enabled":true,"host":"imap.example.com","username":"fax","password":"pw"}`:                    "Add who may send",
		`{"enabled":true,"host":"imap.example.com","username":"fax","allowed_senders":["@example.com"]}`: "password",
		`{"host":"imap.example.com:993"}`:                         "server's name only",
		`{"host":"imap.example.com","security":"ssl"}`:            "Security",
		`{"host":"imap.example.com","allowed_senders":["nope@"]}`: "isn't an email address",
	} {
		if st, raw := doJSON(t, a, "PUT", path, body); st != 400 || !strings.Contains(string(raw), want) {
			t.Fatalf("%s: %d %s", body, st, raw)
		}
	}
	st, raw := doJSON(t, a, "PUT", path, `{"enabled":true,"host":"imap.example.com","username":"fax","password":"s3cret","allowed_senders":["Ann@Example.com","clinic.test"]}`)
	if st != 200 || strings.Contains(string(raw), "s3cret") || !strings.Contains(string(raw), `"password_set":true`) ||
		!strings.Contains(string(raw), `"allowed_senders":["ann@example.com","@clinic.test"]`) {
		t.Fatalf("save: %d %s", st, raw)
	}
	var mb models.FaxMailbox
	db.First(&mb)
	if !strings.HasPrefix(mb.Password, "enc:") {
		t.Fatalf("password not sealed: %q", mb.Password)
	}
	sealed := mb.Password
	if st, raw := doJSON(t, a, "PUT", path, `{"enabled":true,"host":"imap.example.com","username":"fax","password":"","allowed_senders":["@clinic.test"]}`); st != 200 {
		t.Fatalf("resave: %d %s", st, raw)
	}
	db.First(&mb)
	if mb.Password != sealed || mb.Port != 993 || mb.Folder != "INBOX" {
		t.Fatalf("after resave: %+v", mb)
	}

	// Deleting the box deletes its mailbox.
	a.Delete("/boxes/:boxId", fh.DeleteFaxBox)
	if st, raw := doJSON(t, a, "DELETE", "/boxes/"+strconv.Itoa(int(box.ID)), ""); st != 200 {
		t.Fatalf("delete box: %d %s", st, raw)
	}
	var n int64
	db.Model(&models.FaxMailbox{}).Count(&n)
	if n != 0 {
		t.Fatal("the mailbox outlived its box")
	}
}
