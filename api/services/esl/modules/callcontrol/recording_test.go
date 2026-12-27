package callcontrol

import (
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestShouldRecord(t *testing.T) {
	in := &models.Extension{RecordInbound: boolp(true)}
	out := &models.Extension{RecordOutbound: boolp(true)}
	plain := &models.Extension{}
	both := &models.Extension{RecordInbound: boolp(true), RecordOutbound: boolp(true)}

	cases := []struct {
		name          string
		moduleOn      bool
		callee        *models.Extension
		caller        *models.Extension
		recordSession bool
		want          bool
	}{
		{"nothing asks", true, plain, plain, false, false},
		{"no extensions", true, nil, nil, false, false},
		{"callee records inbound", true, in, nil, false, true},
		{"callee records outbound only", true, out, nil, false, false},
		{"caller records outbound", true, nil, out, false, true},
		{"caller records inbound only", true, plain, in, false, false},
		{"inbound number records", true, nil, nil, true, true},
		{"inbound number to plain extension", true, plain, nil, true, true},
		{"everything", true, both, both, true, true},
		{"module off: callee", false, in, nil, false, false},
		{"module off: caller", false, nil, out, false, false},
		{"module off: number", false, nil, nil, true, false},
		{"module off: everything", false, both, both, true, false},
	}
	for _, c := range cases {
		if got := shouldRecord(c.moduleOn, c.callee, c.caller, c.recordSession); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func recordingDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=private"),
		&gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{},
		&models.Extension{}, &models.CallRecording{}, &models.SettingValue{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPlanRecording(t *testing.T) {
	db := recordingDB(t)
	profile := models.TenantProfile{Name: "Gold"}
	db.Create(&profile)
	if err := models.SetSettingValue(db, models.SettingScopeProfile, profile.ID, models.ModuleRecording, models.SetRCRetention,
		models.SettingSet{Value: []byte("30")}); err != nil {
		t.Fatal(err)
	}
	tenant := models.Tenant{Name: "Acme", Domain: "acme.test", ProfileID: &profile.ID}
	db.Create(&tenant)
	callee := models.Extension{TenantID: tenant.ID, Extension: "1002", RecordInbound: boolp(true)}
	callee.ID = 42

	now := time.Date(2026, 3, 7, 10, 0, 0, 0, time.UTC)
	req := recordingRequest{
		TenantID: tenant.ID, Domain: "acme.test", CallUUID: "uuid-1",
		Direction: "local", CallerNumber: "1001", CallerName: "Alice", CalleeNumber: "1002",
		Callee: &callee, Now: now,
	}

	rec, err := planRecording(db, req)
	if err != nil || rec == nil {
		t.Fatalf("expected a recording, got %v, %v", rec, err)
	}
	if want := "/var/lib/freeswitch/recordings/acme.test/2026/03/07/uuid-1.wav"; rec.FilePath != want {
		t.Errorf("path = %q, want %q", rec.FilePath, want)
	}
	if rec.FileName != "uuid-1.wav" || rec.FileFormat != "wav" || rec.StorageType != "local" {
		t.Errorf("file fields = %q %q %q", rec.FileName, rec.FileFormat, rec.StorageType)
	}
	if rec.RetentionDays != 30 || !rec.ExpiresAt.Equal(now.AddDate(0, 0, 30)) {
		t.Errorf("retention = %d, expires %v", rec.RetentionDays, rec.ExpiresAt)
	}
	if rec.ExtensionID == nil || *rec.ExtensionID != 42 {
		t.Errorf("extension id = %v, want 42", rec.ExtensionID)
	}
	if rec.Direction != "local" || rec.CallerNumber != "1001" || rec.CalleeNumber != "1002" || !rec.StartTime.Equal(now) {
		t.Errorf("call fields = %+v", rec)
	}

	// Bridged again (transfer, forward): no second recording.
	again, err := planRecording(db, req)
	if err != nil || again != nil {
		t.Fatalf("second plan should not record, got %v, %v", again, err)
	}
	var n int64
	db.Model(&models.CallRecording{}).Count(&n)
	if n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}

	// Nothing asks for it: no row.
	plain := models.Extension{TenantID: tenant.ID, Extension: "1003"}
	if rec, _ := planRecording(db, recordingRequest{TenantID: tenant.ID, Domain: "acme.test", CallUUID: "uuid-2", Callee: &plain}); rec != nil {
		t.Fatal("plain call should not be recorded")
	}

	// Caller's RecordOutbound, tenant without a profile: default retention,
	// the caller's extension on the row.
	bare := models.Tenant{Name: "Bare", Domain: "bare.test"}
	db.Create(&bare)
	caller := models.Extension{TenantID: bare.ID, Extension: "2001", RecordOutbound: boolp(true)}
	caller.ID = 7
	rec, err = planRecording(db, recordingRequest{TenantID: bare.ID, Domain: "bare.test", CallUUID: "uuid-3",
		Direction: "outbound", Caller: &caller, Now: now})
	if err != nil || rec == nil {
		t.Fatalf("expected a recording, got %v, %v", rec, err)
	}
	if rec.RetentionDays != models.DefaultRecordingRetentionDays {
		t.Errorf("retention = %d, want default", rec.RetentionDays)
	}
	if rec.ExtensionID == nil || *rec.ExtensionID != 7 {
		t.Errorf("extension id = %v, want 7", rec.ExtensionID)
	}

	// Module off: never records, even an inbound number with recording on.
	if err := models.SetTenantModule(db, tenant.ID, models.ModuleRecording, boolp(false)); err != nil {
		t.Fatal(err)
	}
	if rec, _ := planRecording(db, recordingRequest{TenantID: tenant.ID, Domain: "acme.test", CallUUID: "uuid-4",
		Callee: &callee, RecordSession: true}); rec != nil {
		t.Fatal("module off should never record")
	}
}

// With no extension of its own to ask, a ring group or queue call follows the
// tenant's default; an outside call doesn't.
func TestPlanRecordingTenantDefault(t *testing.T) {
	db := recordingDB(t)
	tenant := models.Tenant{Name: "Acme", Domain: "acme.test"}
	db.Create(&tenant)
	plan := func(uuid string, r recordingRequest) bool {
		t.Helper()
		r.TenantID, r.Domain, r.CallUUID = tenant.ID, "acme.test", uuid
		rec, err := planRecording(db, r)
		if err != nil {
			t.Fatal(err)
		}
		return rec != nil
	}
	set := func(v string) {
		t.Helper()
		if err := models.SetSettingValue(db, models.SettingScopeTenant, tenant.ID, models.ModuleRecording, models.SetRCAutomatic,
			models.SettingSet{Value: []byte(`"` + v + `"`)}); err != nil {
			t.Fatal(err)
		}
	}
	ext := &models.Extension{TenantID: tenant.ID, Extension: "1001"}
	optOut := &models.Extension{TenantID: tenant.ID, Extension: "1002", RecordInbound: boolp(false), RecordOutbound: boolp(false)}
	if plan("g0", recordingRequest{Group: true}) || plan("e0", recordingRequest{Callee: ext}) {
		t.Fatal("recorded with nothing set")
	}
	set(models.RecordInbound)
	if !plan("g1", recordingRequest{Group: true}) || !plan("e1", recordingRequest{Callee: ext}) {
		t.Fatal("calls received aren't recorded")
	}
	if plan("o1", recordingRequest{Direction: "outbound"}) || plan("c1", recordingRequest{Caller: ext}) || plan("x1", recordingRequest{Callee: optOut}) {
		t.Fatal("recorded a call made, or one to an extension that turned it off")
	}
	set(models.RecordOutbound)
	if plan("g2", recordingRequest{Group: true}) || !plan("c2", recordingRequest{Caller: ext}) {
		t.Fatal("calls made: wrong ones recorded")
	}
}

func TestDumpAnswered(t *testing.T) {
	for dump, want := range map[string]bool{
		"Event-Name: CHANNEL_DATA\nAnswer-State: answered\nvariable_x: y\n": true,
		"Event-Name: CHANNEL_DATA\nAnswer-State: ringing\n":                 false,
		"variable_note: Answer-State: answered\n":                           false,
		"-ERR No such channel!\n":                                           false,
	} {
		if got := dumpAnswered(dump); got != want {
			t.Errorf("%q: %v", dump, got)
		}
	}
}

func boolp(b bool) *bool { return &b }

func TestPlanRecordingStorageFull(t *testing.T) {
	db := recordingDB(t)
	// The step for the call's history is stored in the background; each
	// connection to this database would be a new, empty one.
	conn, _ := db.DB()
	conn.SetMaxOpenConns(1)
	db.AutoMigrate(&models.CallEvent{})
	plan := models.TenantProfile{Name: "Small", RecordingStorage: 1}
	db.Create(&plan)
	tenant := models.Tenant{Name: "Acme", Domain: "acme.test", ProfileID: &plan.ID}
	db.Create(&tenant)
	req := recordingRequest{TenantID: tenant.ID, Domain: "acme.test", CallUUID: "new", RecordSession: true}
	db.Create(&models.CallRecording{TenantID: tenant.ID, CallUUID: "old", FileSize: 1 << 30})
	if rec, err := planRecording(db, req); rec != nil || err != nil {
		t.Fatalf("full, but got %v, %v", rec, err)
	}
	db.Model(&plan).Update("recording_storage", 2)
	if rec, err := planRecording(db, req); rec == nil || err != nil {
		t.Fatalf("has room, but got %v, %v", rec, err)
	}
}
