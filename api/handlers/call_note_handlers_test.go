package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestCallNotes(t *testing.T) {
	db := newTestDB(t, &models.CallSurvey{}, &models.CallRecord{}, &models.CallRecording{}, &models.CallEvent{}, &models.CallNote{}, &models.CallResult{},
		&models.Extension{}, &models.Contact{}, &models.Tenant{}, &models.EventSubscription{}, &models.EventOutbox{})
	h := &Handler{DB: db}
	db.Create(&models.EventSubscription{TenantID: 7, ConnectorID: 1, Events: []string{"call.updated"}, Enabled: true})
	ann := models.Extension{TenantID: 7, Extension: "1001", EffectiveCallerIDName: "Ann"}
	bob := models.Extension{TenantID: 7, Extension: "1002"}
	db.Create(&ann)
	db.Create(&bob)
	who := &ann
	app := tenantApp(7)
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{Username: "boss", ExtensionID: &who.ID})
		return c.Next()
	})
	app.Get("/cdr", h.ListCDR)
	app.Get("/cdr/export", h.ExportCDR)
	app.Put("/cdr/results", h.SaveCallResults)
	app.Put("/cdr/:id/note", h.SetCallNote)
	app.Get("/report", h.GetCallResultsReport)
	app.Get("/mine", h.GetExtensionCallHistory)
	app.Put("/mine/:uuid", h.SetMyCallNote)
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, b)
		}
		return string(b)
	}
	add := func(tenant uint, ext string) *models.CallRecord {
		r := &models.CallRecord{TenantID: tenant, UUID: uuid.New(), Extension: ext, CallerIDNumber: ext, DestinationNumber: "+15125550142",
			Direction: models.CallDirectionOutbound, StartTime: time.Now().Add(-time.Minute), BillableSec: 30}
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	first, second, other := add(7, "1001"), add(7, "1001"), add(8, "1001")

	// The list: trimmed, no doubles, kept by ID.
	call("PUT", "/cdr/results", `{"results":[{"name":"Sold"},{"name":"sold"}]}`, 400)
	call("PUT", "/cdr/results", `{"results":[{"name":" "}]}`, 400)
	var list struct{ Data []models.CallResult }
	json.Unmarshal([]byte(call("PUT", "/cdr/results", `{"results":[{"name":" Sold "},{"name":"Call  back"}]}`, 200)), &list)
	if len(list.Data) != 2 || list.Data[0].Name != "Sold" || list.Data[1].Name != "Call back" {
		t.Fatalf("list %+v", list.Data)
	}

	// An admin writes one; the same again changes nothing.
	note := fmt.Sprintf("/cdr/%d/note", first.ID)
	call("PUT", note, `{"result":"Nope"}`, 400)
	call("PUT", note, `{"note":"`+strings.Repeat("x", models.MaxCallNote+1)+`"}`, 400)
	call("PUT", note, `{"result":"Sold","note":"=Two chairs","version":0}`, 200)
	call("PUT", note, `{"result":"Sold","note":"=Two chairs","version":1}`, 200)
	if b := call("PUT", note, `{"note":"mine","version":0}`, 409); !strings.Contains(b, "Two chairs") || !strings.Contains(b, `"by":"boss"`) {
		t.Errorf("the conflict should show what is there: %s", b)
	}
	call("PUT", fmt.Sprintf("/cdr/%d/note", other.ID), `{"note":"x"}`, 404)
	var out []models.EventOutbox
	db.Find(&out)
	if len(out) != 1 || out[0].Type != events.CallUpdated || !strings.Contains(out[0].Envelope, `"result":"Sold"`) ||
		!strings.Contains(out[0].Envelope, `"note":"=Two chairs"`) || !strings.Contains(out[0].Envelope, first.UUID.String()) {
		t.Errorf("events %+v", out)
	}

	// Someone's own calls only, unless they have a pass for one that's live.
	call("PUT", "/mine/"+second.UUID.String(), `{"result":"Call back"}`, 200)
	who = &bob
	call("PUT", "/mine/"+second.UUID.String(), `{"note":"x","version":1}`, 404)
	live := uuid.New()
	call("PUT", "/mine/"+live.String(), `{"note":"x","pass":"`+models.NotePass(7, "1001", live)+`"}`, 404)
	call("PUT", "/mine/"+live.String(), `{"note":"x","pass":"`+models.NotePass(7, "1002", live)+`"}`, 200)
	if n, _ := models.CallNoteOf(db, 7, live); n.Note != "x" || n.By != "1002" {
		t.Errorf("live note %+v", n)
	}
	db.Model(&models.EventOutbox{}).Find(&out)
	if len(out) != 2 {
		t.Errorf("a call going on has no record to send yet: %d events", len(out))
	}
	who = &ann
	if b := call("GET", "/mine", "", 200); !strings.Contains(b, "Two chairs") || !strings.Contains(b, `"by":"Ann (1001)"`) {
		t.Errorf("history %s", b)
	}

	// A renamed result is renamed on its calls, also when two swap; one that's
	// taken off stays on them.
	swap := fmt.Sprintf(`{"results":[{"id":%d,"name":"Call back"},{"id":%d,"name":"Sold"}]}`, list.Data[0].ID, list.Data[1].ID)
	call("PUT", "/cdr/results", swap, 200)
	if n, _ := models.CallNoteOf(db, 7, first.UUID); n.Result != "Call back" {
		t.Errorf("first is %q", n.Result)
	}
	if n, _ := models.CallNoteOf(db, 7, second.UUID); n.Result != "Sold" {
		t.Errorf("second is %q", n.Result)
	}
	call("PUT", "/cdr/results", fmt.Sprintf(`{"results":[{"id":%d,"name":"Call back"},{"name":"New"}]}`, list.Data[0].ID), 200)
	call("PUT", "/mine/"+second.UUID.String(), `{"result":"Sold","note":"later","version":1}`, 200)

	// Filters, export and report.
	for q, want := range map[string]int{"": 2, "result=Sold": 1, "result=New": 0, "search=two+chairs": 1, "search=later": 1} {
		var got struct{ Total int }
		json.Unmarshal([]byte(call("GET", "/cdr?"+q, "", 200)), &got)
		if got.Total != want {
			t.Errorf("%q: %d calls, want %d", q, got.Total, want)
		}
	}
	var calls []models.CallRecord
	h.DB.Where("tenant_id = 7").Find(&calls)
	for _, r := range calls {
		h.DB.Create(&models.CallSurvey{TenantID: 7, CallUUID: r.UUID.String(), Answers: []models.SurveyAnswer{{Question: "Help", Score: 5}, {Question: "Speed", Score: 3}}})
	}
	if b := call("GET", "/cdr/export?result=Call+back", "", 200); !strings.Contains(b, "Call back,'=Two chairs") || !strings.Contains(b, `,"Help: 5, Speed: 3"`) || strings.Contains(b, "later") {
		t.Errorf("export %s", b)
	}
	third := add(7, "1001")
	var rep struct{ Data []CallResultRow }
	json.Unmarshal([]byte(call("GET", "/report?last=2", "", 200)), &rep)
	if got := fmt.Sprint(rep.Data); got != "[{ 1 30} {Call back 1 30} {Sold 1 30} {New 0 0}]" {
		t.Errorf("report %s (third call %d)", got, third.ID)
	}
}
