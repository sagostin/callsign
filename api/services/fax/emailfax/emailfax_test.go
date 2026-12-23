package emailfax

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/fax/render"
)

const pdfBytes = "%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n"

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

func TestParseMessage(t *testing.T) {
	pdf := base64.StdEncoding.EncodeToString([]byte(pdfBytes))
	raw := crlf(`From: "Ann Lee" <Ann@Example.com>
To: fax+15551234567@office.test, front@office.test
Subject: =?UTF-8?Q?555-123-4567_Caf=C3=A9_menu?=
Authentication-Results: mx.office.test; spf=pass smtp.mailfrom=example.com; dmarc=pass
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="outer"

--outer
Content-Type: multipart/alternative; boundary="inner"

--inner
Content-Type: text/plain; charset=utf-8
Content-Transfer-Encoding: quoted-printable

Please see the menu=2E
Thanks

--inner
Content-Type: text/html; charset=utf-8

<p>Please see the menu.</p>
--inner--

--outer
Content-Type: application/pdf; name="menu.pdf"
Content-Disposition: attachment; filename="menu.pdf"
Content-Transfer-Encoding: base64

` + pdf[:20] + "\n" + pdf[20:] + `
--outer--
`)
	m, err := ParseMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.From != "ann@example.com" || m.FromName != "Ann Lee" {
		t.Fatalf("from %q %q", m.From, m.FromName)
	}
	if m.Subject != "555-123-4567 Café menu" {
		t.Fatalf("subject %q", m.Subject)
	}
	if m.Text != "Please see the menu.\nThanks" {
		t.Fatalf("text %q", m.Text)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Name != "menu.pdf" || string(m.Attachments[0].Data) != pdfBytes {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	if len(m.To) != 2 || len(m.AuthResults) != 1 {
		t.Fatalf("to %v auth %v", m.To, m.AuthResults)
	}

	// An HTML-only email still gives its text; an inline image with a name
	// counts as an attachment.
	html := crlf(`From: bob@example.com
Subject: 5551234567
Content-Type: multipart/related; boundary="b"

--b
Content-Type: text/html

<div>Hello&nbsp;there</div><div>Line two</div>
--b
Content-Type: image/png; name="scan.png"
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--b--
`)
	m, err = ParseMessage(html)
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != "Hello there\nLine two" || len(m.Attachments) != 1 || m.Attachments[0].Name != "scan.png" {
		t.Fatalf("html email: %q %+v", m.Text, m.Attachments)
	}
}

func TestSenders(t *testing.T) {
	got, err := NormalizeSenders([]string{"Ann@Example.com, example.org", "@clinic.test\nann@example.com"})
	if err != nil || strings.Join(got, " ") != "ann@example.com @example.org @clinic.test" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"not an address@", "@nodot", "ann@", "<x@y.z>"} {
		if _, err := NormalizeSenders([]string{bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	list := []string{"ann@example.com", "@clinic.test"}
	for addr, want := range map[string]bool{
		"ann@example.com": true, "ANN@example.com": true, "bob@example.com": false,
		"dr@clinic.test": true, "dr@evilclinic.test": false, "dr@sub.clinic.test": false, "": false,
	} {
		if SenderAllowed(addr, list) != want {
			t.Fatalf("%q allowed = %v", addr, !want)
		}
	}
	if !Spoofed([]string{"mx; spf=pass; dmarc=fail"}) || !Spoofed([]string{"mx; spf=fail; dkim=none"}) ||
		Spoofed([]string{"mx; spf=fail; dkim=pass"}) || Spoofed(nil) {
		t.Fatal("Spoofed")
	}
}

func TestRecipients(t *testing.T) {
	cases := []struct {
		subject string
		to      []string
		want    string
		rest    string
		bad     bool
	}{
		{subject: "555-123-4567", want: "5551234567"},
		{subject: "Fax to: (555) 123-4567, +1 555.765.4321x", bad: true},
		{subject: "Fax to: (555) 123-4567, +15557654321 Lab results", want: "5551234567 +15557654321", rest: "Lab results"},
		{subject: "555-123-4567 2024 taxes", want: "5551234567", rest: "2024 taxes"},
		{subject: "Invoice 2024", bad: true},
		{subject: "555 123 4567", bad: true}, // spaces inside a number: ambiguous
		{subject: "5551234567, 555 765 4321", bad: true},
		{subject: "5551234567 +1 555 765 4321", bad: true},
		{subject: "Contract", to: []string{"fax+15551230000@office.test"}, want: "15551230000", rest: "Contract"},
	}
	for _, c := range cases {
		to, rest, err := Recipients(&Message{Subject: c.subject, To: c.to})
		if c.bad {
			if err == nil {
				t.Fatalf("%q: got %v", c.subject, to)
			}
			continue
		}
		if err != nil || strings.Join(to, " ") != c.want || rest != c.rest {
			t.Fatalf("%q: %v %q %v", c.subject, to, rest, err)
		}
	}
}

func TestPasswordSeal(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "")
	if SealPassword("pw") != "pw" {
		t.Fatal("without a key the password stays as is")
	}
	t.Setenv("ENCRYPTION_KEY", "k3y-for-tests")
	t.Setenv("ENCRYPTION_SALT", "salt-for-tests")
	s := SealPassword("pw")
	if !strings.HasPrefix(s, sealedPrefix) || strings.Contains(s, "pw") {
		t.Fatalf("sealed %q", s)
	}
	if p, err := OpenPassword(s); err != nil || p != "pw" {
		t.Fatalf("open %q %v", p, err)
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if _, err := OpenPassword(s); err == nil {
		t.Fatal("opened without the key")
	}
}

// Process turns away what it can't fax before rendering anything.
func TestProcessChecks(t *testing.T) {
	mb := &models.FaxMailbox{AllowedSenders: []string{"@example.com"}}
	box := &models.FaxBox{DID: "5550001"}
	rnd := &render.Renderer{} // no Ghostscript
	pdf := []render.Input{{Name: "a.pdf", Data: []byte(pdfBytes)}}
	cases := []struct {
		msg   Message
		reply bool
		retry bool
		note  string
	}{
		{msg: Message{From: "x@other.test", Subject: "5551234567", Attachments: pdf}, note: "not an allowed sender"},
		{msg: Message{From: "a@example.com", Subject: "5551234567", Attachments: pdf, AuthResults: []string{"dmarc=fail"}}, note: "forged"},
		{msg: Message{From: "a@example.com", Subject: "Hello", Attachments: pdf}, reply: true, note: "subject"},
		{msg: Message{From: "a@example.com", Subject: "5551234567"}, reply: true, note: "no attachment"},
		{msg: Message{From: "a@example.com", Subject: "5551234567", Attachments: pdf}, retry: true, note: "can't render"},
	}
	for _, c := range cases {
		out := Process(context.Background(), nil, rnd, mb, box, &c.msg)
		if (out.Reply != "") != c.reply || out.Retry != c.retry || !strings.Contains(out.Note, c.note) || len(out.Jobs) != 0 {
			t.Fatalf("%+v: %+v", c.msg, out)
		}
	}
}
