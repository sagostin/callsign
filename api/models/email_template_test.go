package models

import (
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestFillEmail(t *testing.T) {
	got := FillEmail("Hi {caller_name}, {unknown} {caller_name}", map[string]string{"caller_name": "Bob {mailbox}", "mailbox": "1001"})
	if got != "Hi Bob {mailbox}, {unknown} Bob {mailbox}" {
		t.Fatalf("got %q", got)
	}
}

func TestUnknownEmailVars(t *testing.T) {
	k, _ := EmailTemplateKindOf(EmailVoicemail)
	bad := UnknownEmailVars(k, "{caller_name} {calller_name} {date} {group_name} {calller_name} {Not_Lower}")
	if strings.Join(bad, ",") != "calller_name,group_name" {
		t.Fatalf("got %v", bad)
	}
	for _, kind := range EmailTemplateKinds {
		if bad := UnknownEmailVars(kind, kind.Subject+kind.Body); len(bad) > 0 {
			t.Errorf("%s default uses unknown %v", kind.Kind, bad)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	for sec, want := range map[int]string{0: "0:00", 42: "0:42", 65: "1:05", 3725: "1:02:05", -3: "0:00"} {
		if got := FormatDuration(sec); got != want {
			t.Errorf("%d: got %q want %q", sec, got, want)
		}
	}
}

func TestRenderEmail(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &EmailTemplate{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{ID: 1, Name: "Acme", Domain: "acme.test", Settings: `{"timezone":"America/Vancouver"}`})
	db.Create(&Tenant{ID: 2, Name: "Other", Domain: "o.test"})
	vars := map[string]string{"group_name": "Sales", "group_extension": "6000", "caller_name": "Eve\r\nBcc: x@evil", "caller_number": "555"}

	// Built-in wording, subject kept on one line
	s, b := RenderEmail(db, 1, EmailMissedCall, vars)
	if s != "Missed call on Sales (6000)" || !strings.Contains(b, "From: Eve\r\nBcc: x@evil (555)") {
		t.Fatalf("default: %q / %q", s, b)
	}

	// The tenant's own wording, with tenant and date placeholders
	db.Create(&EmailTemplate{TenantID: 1, Kind: EmailMissedCall, Subject: "[{tenant_name}] missed: {caller_name}", Body: "{domain} {date}"})
	s, b = RenderEmail(db, 1, EmailMissedCall, vars)
	if s != "[Acme] missed: Eve  Bcc: x@evil" {
		t.Fatalf("subject %q", s)
	}
	if !strings.HasPrefix(b, "acme.test 20") {
		t.Fatalf("body %q", b)
	}

	// Another tenant still gets the built-in wording
	if s, _ = RenderEmail(db, 2, EmailMissedCall, vars); s != "Missed call on Sales (6000)" {
		t.Fatalf("tenant 2: %q", s)
	}
}

func TestEmailTemplateInheritance(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &EmailTemplate{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{ID: 1, Name: "A", Domain: "a.test"})
	db.Create(&Tenant{ID: 2, Name: "B", Domain: "b.test"})

	if _, _, from := EmailTemplateFor(db, 1, EmailFax); from != EmailFromBuiltIn {
		t.Fatalf("no rows: from %s", from)
	}
	db.Create(&EmailTemplate{TenantID: SystemEmailTenantID, Kind: EmailFax, Subject: "Sys {from_number}", Body: "sys"})
	db.Create(&EmailTemplate{TenantID: 2, Kind: EmailFax, Subject: "B {from_number}", Body: "b"})

	for _, c := range []struct {
		tenant  uint
		subject string
		from    string
	}{{1, "Sys {from_number}", EmailFromSystem}, {2, "B {from_number}", EmailFromTenant}} {
		if s, _, from := EmailTemplateFor(db, c.tenant, EmailFax); s != c.subject || from != c.from {
			t.Errorf("tenant %d: %q from %s", c.tenant, s, from)
		}
	}
	// The system itself inherits the built-in wording
	if _, _, from := InheritedEmail(db, SystemEmailTenantID, EmailFax); from != EmailFromBuiltIn {
		t.Fatalf("system inherits from %s", from)
	}
	if s, _ := RenderEmail(db, 1, EmailFax, map[string]string{"from_number": "555"}); s != "Sys 555" {
		t.Fatalf("render: %q", s)
	}
	// A tenant's row inherits the system's even when its own row is blank
	db.Create(&EmailTemplate{TenantID: 1, Kind: EmailMissedCall, Subject: " ", Body: ""})
	if _, _, from := EmailTemplateFor(db, 1, EmailMissedCall); from != EmailFromBuiltIn {
		t.Fatalf("blank row used: %s", from)
	}
}
