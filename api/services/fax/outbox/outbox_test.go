package outbox

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"
)

func TestParseRecipients(t *testing.T) {
	got, err := ParseRecipients([]string{"+1 (415) 555-0100, 4155550101;", "4155550101\n415.555.0102"})
	if want := []string{"+14155550100", "4155550101", "4155550102"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q %v", got, err)
	}
	for _, bad := range []string{"", " ,;", "12", "fax@example.test", "555-CALL", strings.Repeat("4155550100x", 3)} {
		if got, err := ParseRecipients([]string{bad}); err == nil {
			t.Errorf("%q gave %q", bad, got)
		}
	}
	var many []string
	for i := 0; i <= MaxRecipients; i++ {
		many = append(many, "41555501"+string(rune('0'+i/10))+string(rune('0'+i%10)))
	}
	if _, err := ParseRecipients(many); err == nil {
		t.Error("too many numbers were taken")
	}
	if _, err := ParseRecipients(many[1:]); err != nil {
		t.Error(err)
	}
}

func TestQueue(t *testing.T) {
	old := esl.FaxRoot
	esl.FaxRoot = t.TempDir()
	t.Cleanup(func() { esl.FaxRoot = old })
	db := esltest.DB(t, &models.FaxBox{}, &models.FaxJob{})
	box := &models.FaxBox{TenantID: 1, Name: "Office", Extension: "800", DID: "+14155550100"}
	esltest.Create(t, db, box)
	tiff := filepath.Join(t.TempDir(), "in.tif")
	if err := os.WriteFile(tiff, []byte("page"), 0644); err != nil {
		t.Fatal(err)
	}

	jobs, err := Queue(db, box, Doc{TIFF: tiff, Pages: 1}, []string{"201", "202"}, Source{Type: "portal"})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("%v %v", jobs, err)
	}
	// Each has its own copy: one is done with long before another.
	os.Remove(jobs[0].FileName)
	if b, err := os.ReadFile(jobs[1].FileName); err != nil || string(b) != "page" {
		t.Errorf("the second fax's document: %q %v", b, err)
	}
	if jobs[1].Status != models.FaxStatusQueued || jobs[1].CallerNumber != box.DID || jobs[1].CalleeNumber != "202" {
		t.Errorf("job: %+v", jobs[1])
	}

	if _, err := Queue(db, box, Doc{TIFF: tiff, PDF: tiff + ".gone"}, []string{"203"}, Source{}); err == nil {
		t.Error("queued without its document")
	}
	var n int64
	if db.Model(&models.FaxJob{}).Count(&n); n != 2 {
		t.Errorf("%d jobs, want the first two", n)
	}
}
