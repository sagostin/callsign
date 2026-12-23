package fax

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
)

// What each kind of email says and carries.
func TestFaxEmailContent(t *testing.T) {
	db := sendDB(t)
	if err := db.AutoMigrate(&models.EmailTemplate{}, &models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(t.TempDir(), "fax.pdf")
	os.WriteFile(doc, []byte("%PDF-1.4"), 0o600)
	tenant := &models.Tenant{ID: 1}
	box := &models.FaxBox{ID: 4, Name: "Main", DID: "+15555550100"}
	in := &models.FaxJob{ID: 9, TenantID: 1, Direction: "inbound", Status: "complete", Pages: 2, CallerNumber: "+15555550123", PDFFileName: doc}
	out := &models.FaxJob{ID: 10, TenantID: 1, Direction: "outbound", Status: "failed", Pages: 3, Attempts: 4,
		CalleeNumber: "+15555550200", LastError: "The number was busy", PDFFileName: doc}

	names := func(ev, kind string, job *models.FaxJob) (string, string, []string) {
		subject, body, files := faxEmailContent(db, tenant, box, job, &models.FaxDelivery{Event: ev, EmailKind: kind})
		var n []string
		for _, f := range files {
			n = append(n, f.Name)
		}
		return subject, body, n
	}
	if _, body, files := names("received", "full", in); strings.Join(files, ",") != "fax-9.pdf" || !strings.Contains(body, "document is attached") {
		t.Errorf("received full: %v %q", files, body)
	}
	if _, body, files := names("received", "report", in); strings.Join(files, ",") != "fax-9-report.pdf" || !strings.Contains(body, "report is attached") {
		t.Errorf("received report: %v %q", files, body)
	}
	subject, body, files := names("failed", "full", out)
	if strings.Join(files, ",") != "fax-10-report.pdf,fax-10.pdf" || subject != "Fax to +15555550200 not sent" ||
		!strings.Contains(body, "The number was busy") || !strings.Contains(body, "Attempts: 4") {
		t.Errorf("failed full: %v %q %q", files, subject, body)
	}
	if _, _, files := names("sent", "report", out); strings.Join(files, ",") != "fax-10-report.pdf" {
		t.Errorf("sent report: %v", files)
	}
	// The report is a real one-page PDF with a row per call.
	db.Create(&models.FaxAttempt{FaxJobID: 10, TenantID: 1, Kind: models.FaxLegTransmission, Attempt: 1, Outcome: "failure", ResultText: "Busy (here)"})
	pdf := string(reportPDF(db, tenant, box, out))
	if !strings.HasPrefix(pdf, "%PDF-1.4") || !strings.Contains(pdf, "Fax not sent") || !strings.Contains(pdf, `Busy \(here\)`) {
		t.Errorf("report PDF:\n%s", pdf)
	}
}
