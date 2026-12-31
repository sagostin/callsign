package handlers

import (
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

// A tenant's phrases are its own; the shared ones it only sees.
func TestPhrasesPage(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.AudioPhrase{}, &models.Recording{}, &models.SpeechProfile{}, &models.Queue{})
	db.Create(&models.AudioPhrase{TenantID: 2, Name: "Theirs", Pieces: []models.PhrasePiece{{Type: "pause", MS: 100}}})
	db.Create(&models.AudioPhrase{Name: "Shared one", Pieces: []models.PhrasePiece{{Type: "pause", MS: 100}}})
	h := &Handler{DB: db, Config: &config.Config{}}
	app := tenantApp(1)
	app.Get("/p", h.ListPhrases)
	app.Post("/p", h.CreatePhrase)
	app.Post("/p/listen", h.ListenToPhrase)
	app.Put("/p/:id", h.UpdatePhrase)
	app.Delete("/p/:id", h.DeletePhrase)

	line := `{"name":"Line","tenant_id":2,"pieces":[{"type":"text","text":"You are caller"},{"type":"value","value":"${queue_position}","format":"number"}]}`
	if st, raw := doJSON(t, app, "POST", "/p", line); st != 201 || !strings.Contains(string(raw), `"id":3`) || !strings.Contains(string(raw), `"tenant_id":1`) {
		t.Fatalf("create: %d %s", st, raw)
	}
	for name, body := range map[string]string{
		"no name": `{"pieces":[{"type":"pause","ms":100}]}`, "no pieces": `{"name":"x"}`,
		"bad piece": `{"name":"x","pieces":[{"type":"value","value":"1","format":"backwards"}]}`,
	} {
		if st, _ := doJSON(t, app, "POST", "/p", body); st != 400 {
			t.Errorf("%s: %d", name, st)
		}
	}
	st, raw := doJSON(t, app, "GET", "/p", "")
	if s := string(raw); st != 200 || strings.Contains(s, "Theirs") || !strings.Contains(s, "Line") || strings.Count(s, `"shared":true`) != 1 {
		t.Errorf("list: %d %s", st, raw)
	}
	for _, id := range []string{"1", "2", "9"} { // another tenant's, the shared one, none
		if st, _ := doJSON(t, app, "PUT", "/p/"+id, line); st != 404 {
			t.Errorf("change %s: %d", id, st)
		}
		if st, _ := doJSON(t, app, "DELETE", "/p/"+id, ""); st != 404 {
			t.Errorf("delete %s: %d", id, st)
		}
	}
	if st, _ := doJSON(t, app, "POST", "/p/listen", line); st != 502 { // no phone system here
		t.Errorf("listen: %d", st)
	}
	q := models.Queue{TenantID: 1, Name: "Sales", JoinSound: "phrase:3"}
	db.Create(&q)
	if st, raw := doJSON(t, app, "DELETE", "/p/3", ""); st != 409 || !strings.Contains(string(raw), "Sales") {
		t.Errorf("delete while played: %d %s", st, raw)
	}
	db.Delete(&q)
	if st, _ := doJSON(t, app, "DELETE", "/p/3", ""); st != 200 {
		t.Errorf("delete: %d", st)
	}
}

func TestSamplePieces(t *testing.T) {
	got := samplePieces([]models.PhrasePiece{{Type: "text", Text: "Hi ${caller_name}"}, {Type: "value", Value: "${x}", Format: "number"},
		{Type: "value", Value: "${x}", Format: "date"}, {Type: "value", Value: "42", Format: "number"}})
	if got[0].Text != "Hi caller name" || got[1].Value != "3" || got[2].Value != "${now}" || got[3].Value != "42" {
		t.Errorf("%+v", got)
	}
}
