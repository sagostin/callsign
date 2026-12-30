package handlers

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/esl"
)

func TestMailboxGreeting(t *testing.T) {
	root := esl.VoicemailRoot
	esl.VoicemailRoot = t.TempDir()
	defer func() { esl.VoicemailRoot = root }()

	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.VoicemailBox{}, &models.VoicemailMessage{},
		&models.SettingValue{}, &models.GreetingScript{}, &models.OnCallList{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})
	db.Create(&models.VoicemailBox{TenantID: 1, Extension: "101"})
	db.Create(&models.VoicemailBox{TenantID: 2, Extension: "202"})
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Put("/boxes/:ext", h.UpdateVoicemailBox)
	app.Post("/boxes", h.CreateVoicemailBox)
	app.Get("/boxes/:ext/greeting", h.StreamMailboxGreeting)
	app.Post("/boxes/:ext/greeting", h.UploadMailboxGreeting)
	app.Delete("/boxes/:ext/greeting", h.ResetMailboxGreeting)

	upload := func(ext, name, data string) (int, string) {
		t.Helper()
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		f, _ := w.CreateFormFile("file", name)
		f.Write([]byte(data))
		w.Close()
		req := httptest.NewRequest("POST", "/boxes/"+ext+"/greeting", &b)
		req.Header.Set("Content-Type", w.FormDataContentType())
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	path := func() string {
		var b models.VoicemailBox
		db.Where("tenant_id = 1 AND extension = ?", "101").First(&b)
		return b.GreetingPath
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	wav := "RIFF\x10\x00\x00\x00WAVEfmt one"

	if st, _ := doJSON(t, app, "GET", "/boxes/101/greeting", ""); st != 404 {
		t.Errorf("no greeting yet: %d", st)
	}
	// The name isn't trusted, only what the file holds.
	if st, body := upload("101", "greeting.wav", "#!/bin/sh"); st != 400 || !strings.Contains(body, "WAV or MP3") || path() != "" {
		t.Errorf("not audio: %d %s", st, body)
	}
	if st, _ := upload("202", "g.wav", wav); st != 404 {
		t.Errorf("another tenant's mailbox: %d", st)
	}
	if st, body := upload("101", "../../x.txt", wav); st != 200 {
		t.Fatalf("upload: %d %s", st, body)
	}
	first := path()
	if filepath.Dir(first) != esl.MailboxDir("t.test", "101") || !strings.HasSuffix(first, ".wav") {
		t.Errorf("saved as %q", first)
	}
	if st, raw := doJSON(t, app, "GET", "/boxes/101/greeting", ""); st != 200 || string(raw) != wav {
		t.Errorf("play: %d %q", st, raw)
	}
	// Another one replaces it.
	if st, _ := upload("101", "g", "ID3 two"); st != 200 || path() == first || exists(first) || !strings.HasSuffix(path(), ".mp3") {
		t.Errorf("replace: %d %s, old there: %v", st, path(), exists(first))
	}

	// The path can't be given, on a new mailbox or an old one.
	elsewhere := filepath.Join(t.TempDir(), "other.wav")
	os.WriteFile(elsewhere, []byte("private"), 0644)
	kept := path()
	if st, raw := doJSON(t, app, "PUT", "/boxes/101", `{"greeting_path":"`+elsewhere+`","email":"a@t.test"}`); st != 200 || path() != kept {
		t.Errorf("PUT: %d %s, path %q", st, raw, path())
	}
	doJSON(t, app, "POST", "/boxes", `{"extension":"103","greeting_path":"`+elsewhere+`"}`)
	var made models.VoicemailBox
	if db.Where("extension = ?", "103").First(&made); made.ID == 0 || made.GreetingPath != "" {
		t.Errorf("POST: %+v", made)
	}
	// One stored before that isn't a greeting isn't played.
	db.Model(&made).Update("greeting_path", elsewhere)
	if st, _ := doJSON(t, app, "GET", "/boxes/103/greeting", ""); st != 404 {
		t.Errorf("a file that isn't a greeting: %d", st)
	}

	if st, _ := doJSON(t, app, "DELETE", "/boxes/101/greeting", ""); st != 200 || path() != "" || exists(kept) {
		t.Errorf("reset: %d, path %q", st, path())
	}

	// A saved greeting plays, and stays when the mailbox stops using it.
	saved := filepath.Join(t.TempDir(), "saved.wav")
	os.WriteFile(saved, []byte(wav), 0644)
	one := uint(1)
	db.Create(&models.GreetingScript{TenantID: &one, Name: "S", ScriptText: "x", FilePath: saved})
	db.Model(&models.VoicemailBox{}).Where("extension = ?", "101").Update("greeting_path", saved)
	if st, _ := doJSON(t, app, "GET", "/boxes/101/greeting", ""); st != 200 {
		t.Errorf("saved greeting: %d", st)
	}
	if st, _ := upload("101", "g.wav", wav); st != 200 || !exists(saved) {
		t.Errorf("the saved greeting's file went: %d", st)
	}
}
