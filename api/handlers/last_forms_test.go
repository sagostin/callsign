package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"github.com/google/uuid"
)

// What the paging and feature code forms turn off is saved turned off, and
// what a request leaves out keeps its default.
func TestNewRecordsKeepWhatIsTurnedOff(t *testing.T) {
	f := newNumberFixture(t)
	if err := f.db.AutoMigrate(&models.PageGroupDestination{}); err != nil {
		t.Fatal(err)
	}
	page := func(body string) models.PageGroup {
		t.Helper()
		status, b := f.do(t, 1, "POST", "/page-groups", body)
		if status >= 300 {
			t.Fatalf("status %d: %s", status, b)
		}
		var g models.PageGroup
		if err := f.db.Preload("Destinations").Order("id desc").First(&g).Error; err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := page(`{"name":" Off ","extension":" 800 ","enabled":false,"check_busy":false,"mute":true,"destinations":[{"destination":"1001"},{"destination":"1100-1199"}]}`)
	if g.Enabled || g.CheckBusy || !g.Mute || !g.IsModerator || !g.EndConfOnLeave || g.Name != "Off" || g.Extension != "800" || len(g.Destinations) != 2 {
		t.Fatalf("page group: %+v", g)
	}
	if g = page(`{"name":"Plain","extension":"801"}`); !g.Enabled || !g.CheckBusy {
		t.Fatalf("defaults lost: %+v", g)
	}
	for _, body := range []string{`{"extension":"802"}`, `{"name":"  ","extension":"802"}`, `{"name":"No number"}`, `{"name":"Bad","extension":"80 2"}`} {
		if status, b := f.do(t, 1, "POST", "/page-groups", body); status != http.StatusBadRequest {
			t.Fatalf("%s: status %d: %s", body, status, b)
		}
	}

	code := func(body string) models.FeatureCode {
		t.Helper()
		status, b := f.do(t, 1, "POST", "/feature-codes", body)
		if status >= 300 {
			t.Fatalf("status %d: %s", status, b)
		}
		var fc models.FeatureCode
		if err := f.db.Order("id desc").First(&fc).Error; err != nil {
			t.Fatal(err)
		}
		return fc
	}
	if fc := code(`{"code":"*701","name":"Park","action":"park","enabled":false,"park_announce":false}`); fc.Enabled || fc.ParkAnnounce {
		t.Fatalf("feature code: enabled %v, announce %v", fc.Enabled, fc.ParkAnnounce)
	}
	if fc := code(`{"code":"*702","name":"Park","action":"park"}`); !fc.Enabled || !fc.ParkAnnounce {
		t.Fatalf("feature code defaults lost: enabled %v, announce %v", fc.Enabled, fc.ParkAnnounce)
	}
}

// Saving a SIP profile changes what the request names; opening the list
// changes nothing; a setting may be there twice.
func TestSIPProfileSaveKeepsTheRest(t *testing.T) {
	f := newNumberFixture(t)
	if err := f.db.AutoMigrate(&models.SIPProfile{}, &models.SIPProfileSetting{}, &models.SIPProfileDomain{}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: f.db, Config: &config.Config{SIPProfilesPath: t.TempDir()}}
	f.app.Get("/sip-profiles", h.ListSIPProfiles)
	f.app.Put("/sip-profiles/:id", h.UpdateSIPProfile)
	withFakeFS(t)

	made := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p := models.SIPProfile{ProfileName: "office", UsageType: "internal", Alias: "Office", Enabled: true}
	p.CreatedAt = made
	other := models.SIPProfile{ProfileName: "other", Enabled: true}
	for _, x := range []*models.SIPProfile{&p, &other} {
		if err := f.db.Create(x).Error; err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{"localnet.auto", "wan.auto"} {
			if err := f.db.Create(&models.SIPProfileSetting{SIPProfileUUID: x.UUID, SettingName: "apply-candidate-acl", SettingValue: v, Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	settings := func(id uuid.UUID) int {
		var rows []models.SIPProfileSetting
		f.db.Where(&models.SIPProfileSetting{SIPProfileUUID: id}).Find(&rows)
		return len(rows)
	}

	if status, b := f.do(t, 1, "GET", "/sip-profiles", ""); status != 200 || settings(p.UUID) != 2 {
		t.Fatalf("list: %d %s, %d settings", status, b, settings(p.UUID))
	}
	put := func(body string) models.SIPProfile {
		t.Helper()
		if status, b := f.do(t, 1, "PUT", fmt.Sprintf("/sip-profiles/%d", p.ID), body); status != 200 {
			t.Fatalf("%d %s", status, b)
		}
		profileChanges.Wait()
		var got models.SIPProfile
		if err := f.db.First(&got, p.ID).Error; err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := put(`{"id":999,"description":"Phones","created_at":"2020-01-01T00:00:00Z"}`)
	if got.Description != "Phones" || got.ProfileName != "office" || got.Alias != "Office" || got.UsageType != "internal" || !got.Enabled || !got.CreatedAt.Equal(made) || settings(p.UUID) != 2 {
		t.Fatalf("the rest changed: %+v, %d settings", got, settings(p.UUID))
	}
	body, _ := json.Marshal(map[string]any{"enabled": false, "settings": []map[string]any{
		{"setting_name": "apply-candidate-acl", "setting_value": "localnet.auto", "enabled": true},
		{"setting_name": "apply-candidate-acl", "setting_value": "wan.auto", "enabled": false},
		{"setting_name": "sip-port", "setting_value": "5070", "enabled": true},
	}})
	if got = put(string(body)); got.Enabled || settings(p.UUID) != 3 {
		t.Fatalf("enabled %v, %d settings", got.Enabled, settings(p.UUID))
	}

	models.DeleteSIPProfileRows(f.db, uuid.Nil)
	models.DeleteSIPProfileRows(f.db, p.UUID)
	if settings(p.UUID) != 0 || settings(other.UUID) != 2 {
		t.Fatalf("after delete: %d and %d", settings(p.UUID), settings(other.UUID))
	}
}
