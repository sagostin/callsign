package esl

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func dump(vars map[string]string) string { b, _ := json.Marshal(vars); return string(b) }

func recordingDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// One connection: the call's steps are stored in the background, and with
	// more, sqlite refuses other writes meanwhile.
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.Extension{},
		&models.CallRecording{}, &models.CallEvent{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "pbx.test"})
	db.Create(&models.Extension{TenantID: 1, Extension: "1001", Enabled: true})
	return db
}

// An outside caller (leg a) talks to 1001 (leg b).
func inboundCall() *fakeAPI {
	return &fakeAPI{answers: map[string]string{
		"uuid_dump a json": dump(map[string]string{"Unique-ID": "a", "Channel-Call-UUID": "a", "Call-Direction": "inbound", "Answer-State": "answered",
			"Caller-Caller-ID-Number": "+15125550100", "Caller-Caller-ID-Name": "Ann", "Caller-Destination-Number": "1001",
			"variable_bridge_uuid": "b", "variable_call_direction": "inbound", "variable_dialed_user": "1001"}),
		"uuid_dump b json": dump(map[string]string{"Unique-ID": "b", "Channel-Call-UUID": "a", "Call-Direction": "outbound", "Answer-State": "answered",
			"Caller-Caller-ID-Number": "+15125550100", "Caller-Caller-ID-Name": "Ann", "variable_bridge_uuid": "a",
			"variable_" + models.InCallExtVar: "1001@pbx.test"}),
	}}
}

func sentLike(f *fakeAPI, prefix string) (out []string) {
	for _, c := range f.sent {
		if strings.HasPrefix(c, prefix) {
			out = append(out, c)
		}
	}
	return
}

func TestRecordingOnDemand(t *testing.T) {
	db, f := recordingDB(t), inboundCall()
	rec, err := StartRecording(db, f, 1, "pbx.test", "b")
	if err != nil {
		t.Fatal(err)
	}
	if rec.CallUUID != "a" || rec.LegUUID != "b" || rec.Direction != "inbound" || rec.CallerNumber != "+15125550100" || rec.CallerName != "Ann" ||
		rec.CalleeNumber != "1001" || rec.ExtensionID == nil || rec.Trigger != models.RecordingOnDemand || !rec.InProgress {
		t.Errorf("row: %+v", rec)
	}
	// The called side is recorded, so the sides are swapped to keep the
	// caller on the left.
	if len(sentLike(f, "uuid_setvar b RECORD_STEREO_SWAP true")) != 1 || len(sentLike(f, "uuid_record b start "+rec.FilePath)) != 1 {
		t.Errorf("sent %v", f.sent)
	}
	// Asked again: the one there is.
	if again, err := StartRecording(db, f, 1, "pbx.test", "b"); err != nil || again.ID != rec.ID || len(sentLike(f, "uuid_record")) != 1 {
		t.Errorf("again: %v %v", again, err)
	}
	// The other leg has none of its own to stop, nor does another tenant.
	if n, _ := StopRecording(db, f, 1, "a"); n != 0 {
		t.Errorf("stopped %d from the other side", n)
	}
	if n, _ := StopRecording(db, f, 2, "b"); n != 0 {
		t.Errorf("another tenant stopped %d", n)
	}
	db.Model(rec).Update("start_time", time.Now().Add(-20*time.Second))
	if n, err := StopRecording(db, f, 1, "b"); n != 1 || err != nil {
		t.Fatalf("stop: %d %v", n, err)
	}
	// "stop all" would end an automatic recording too.
	if got := sentLike(f, "uuid_record b stop"); len(got) != 1 || got[0] != "uuid_record b stop "+rec.FilePath {
		t.Errorf("stop command: %v", got)
	}
	var got models.CallRecording
	db.First(&got, rec.ID)
	if got.InProgress || got.Duration != 20 {
		t.Errorf("after stopping: %+v", got)
	}
	// FreeSWITCH's own event, later, changes nothing.
	FinishRecording(db, "b", rec.FilePath, time.Now().Add(time.Hour))
	db.First(&got, rec.ID)
	if got.Duration != 20 {
		t.Errorf("finished twice: %d s", got.Duration)
	}
}

func TestRecordingOnDemandRefused(t *testing.T) {
	db := recordingDB(t)
	refused := func(name string, f *fakeAPI, want error) {
		t.Helper()
		if _, err := StartRecording(db, f, 1, "pbx.test", "b"); err == nil || (want != nil && !errors.Is(err, want)) {
			t.Errorf("%s: %v", name, err)
		}
		var n int64
		if db.Unscoped().Model(&models.CallRecording{}).Count(&n); n != 0 {
			t.Errorf("%s: left %d rows", name, n)
		}
	}
	f := inboundCall()
	f.answers["uuid_dump a json"] = strings.Replace(f.answers["uuid_dump a json"], `"variable_bridge_uuid"`, `"variable_record_path":"/x.wav","variable_bridge_uuid"`, 1)
	refused("recorded automatically", f, ErrAlreadyRecorded)
	if len(sentLike(f, "uuid_record")) != 0 {
		t.Error("touched the automatic recording")
	}
	f = inboundCall()
	f.answers["uuid_dump b json"] = strings.Replace(f.answers["uuid_dump b json"], `"answered"`, `"ringing"`, 1)
	refused("ringing", f, ErrNotRecordable)
	refused("no such leg", &fakeAPI{answers: map[string]string{"uuid_dump": "-ERR No such channel!"}}, ErrNotRecordable)
	f = inboundCall()
	f.answers["uuid_record"] = "-ERR Cannot record session!"
	refused("FreeSWITCH refuses", f, nil)
	off := false
	models.SetTenantModule(db, 1, models.ModuleRecording, &off)
	refused("module off", inboundCall(), ErrRecordingOff)
}

// Who's on the left, and which call record it goes with.
func TestRecordingSides(t *testing.T) {
	db := recordingDB(t)
	f := inboundCall()
	a, b := GetLegInfo(f, "a"), GetLegInfo(f, "b")
	if rec, called := recordingOf(db, 1, "a", a, b); called || rec.CallerNumber != "+15125550100" || rec.CalleeNumber != "1001" || rec.ExtensionID == nil {
		t.Errorf("caller's leg: called %v, %+v", called, rec)
	}
	// Once connected the outside caller's leg has dialed_user too.
	if a.Extension() != "" || b.Extension() != "1001" {
		t.Errorf("extensions: %q %q", a.Extension(), b.Extension())
	}
	agent := LegInfo{"Channel-Call-UUID": "g", "Call-Direction": "outbound", "Caller-Caller-ID-Number": "+15125550100",
		"variable_cc_side": "agent", "variable_cc_member_session_uuid": "m", "variable_dialed_user": "1001"}
	if rec, called := recordingOf(db, 1, "g", agent, nil); !called || rec.CallUUID != "m" || rec.CalleeNumber != "1001" {
		t.Errorf("queue agent: called %v, %+v", called, rec)
	}
	out := LegInfo{"Channel-Call-UUID": "o", "Call-Direction": "inbound", "Caller-Caller-ID-Number": "web_1001_x", "Caller-Destination-Number": "5125550123",
		"variable_linked_extension": "1001", "variable_callsign_route": "Main"}
	if rec, called := recordingOf(db, 1, "o", out, nil); called || rec.CallerNumber != "1001" || rec.CalleeNumber != "5125550123" || rec.Direction != "outbound" {
		t.Errorf("calling out: called %v, %+v", called, rec)
	}
}

func TestRecordingAnnouncement(t *testing.T) {
	db, f := recordingDB(t), inboundCall()
	AnnounceRecording(db, f, 1, "b", true)
	expect(t, sentLike(f, "uuid_broadcast"), []string{"uuid_broadcast b " + RecordingStartedPrompt + " aleg", "uuid_broadcast a " + RecordingStartedPrompt + " aleg"})
	if err := models.SetSettingValue(db, models.SettingScopeTenant, 1, models.ModuleRecording, models.SetRCAnnounce, models.SettingSet{Value: []byte("false")}); err != nil {
		t.Fatal(err)
	}
	f = inboundCall()
	AnnounceRecording(db, f, 1, "b", false)
	expect(t, sentLike(f, "uuid_broadcast"), []string{"uuid_broadcast b " + RecordingStoppedPrompt + " aleg"})
}

// With the storage full nothing starts, and there's no row for it.
func TestRecordingStorageFull(t *testing.T) {
	db, f := recordingDB(t), inboundCall()
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"recording_storage_gb":1}`)
	old := models.CallRecording{TenantID: 1, FileSize: 1 << 30, CallUUID: "old"}
	db.Create(&old)
	if _, err := StartRecording(db, f, 1, "pbx.test", "b"); !errors.Is(err, ErrRecordingFull) {
		t.Fatalf("got %v", err)
	}
	var n int64
	if db.Model(&models.CallRecording{}).Count(&n); n != 1 || len(sentLike(f, "uuid_record")) != 0 {
		t.Fatalf("%d rows, sent %v", n, f.sent)
	}
	db.Delete(&old)
	if _, err := StartRecording(db, f, 1, "pbx.test", "b"); err != nil {
		t.Fatalf("after making room: %v", err)
	}
}
