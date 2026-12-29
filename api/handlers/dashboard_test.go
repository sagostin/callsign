package handlers

import (
	"testing"
	"time"

	"callsign/models"
)

func TestDashboard(t *testing.T) {
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.ModuleState{}, &models.CallRecord{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "one.test"})
	db.Create(&[]models.Extension{{TenantID: 1, Extension: "1001"}, {TenantID: 1, Extension: "1002"}, {TenantID: 2, Extension: "1001"}})
	now := time.Now().UTC()
	call := func(tenant uint, cause string, ago time.Duration, answered bool) {
		r := models.CallRecord{TenantID: tenant, HangupCause: cause, StartTime: now.Add(-ago)}
		if answered {
			r.AnswerTime = &now
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	call(1, "NO_ROUTE_DESTINATION", time.Minute, false)
	call(1, "NORMAL_CIRCUIT_CONGESTION", 50*time.Minute, false)
	call(1, "NO_ROUTE_DESTINATION", 2*time.Hour, false) // too long ago
	call(1, "NO_ANSWER", time.Minute, false)            // nobody picked up
	call(1, "NETWORK_OUT_OF_ORDER", time.Minute, true)  // it did connect
	call(2, "NO_ROUTE_DESTINATION", time.Minute, false) // another tenant's

	app := tenantApp(1)
	h := &Handler{DB: db}
	app.Get("/dashboard", h.GetDashboard)
	st, raw := doJSON(t, app, "GET", "/dashboard", "")
	if want := `{"active_calls":[],"extensions":2,"extensions_online":0,"failed_calls_1h":2,"live":false}`; st != 200 || string(raw) != want {
		t.Errorf("%d %s, want %s", st, raw, want)
	}
}
