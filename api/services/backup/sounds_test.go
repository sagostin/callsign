package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"callsign/models"

	"gorm.io/gorm"
)

func soundsDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db := destinationsDB(t, name)
	run(t, db, `DROP TABLE broadcast_campaigns`)
	if err := db.AutoMigrate(&models.Recording{}, &models.BroadcastCampaign{}, &models.WakeupCall{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func recording(id, tenant uint, name string) *models.Recording {
	return &models.Recording{ID: id, TenantID: tenant, Name: name, FilePath: "/var/lib/callsign/audio/" + name + ".wav"}
}

// soundsOf is what each of a tenant's sound fields holds.
func soundsOf(t *testing.T, db *gorm.DB, tenant uint) map[string]string {
	t.Helper()
	out := map[string]string{}
	find := func(rows interface{}) {
		if err := db.Where("tenant_id = ?", tenant).Order("id").Find(rows).Error; err != nil {
			t.Fatal(err)
		}
	}
	var menus []models.IVRMenu
	find(&menus)
	for _, m := range menus {
		out["greet long"], out["greet short"], out["invalid"] = m.GreetLong, m.GreetShort, m.InvalidSound
		out["exit"], out["transfer"] = m.ExitSound, m.TransferSound
		for _, n := range m.FlowData.Nodes {
			for _, key := range []string{"audioFile", "retryAudioFile", "invalidSound", "timeoutSound"} {
				if v, ok := n.Config[key]; ok {
					out["node "+n.ID+" "+key] = v.(string)
				}
			}
		}
	}
	var opts []models.IVRMenuOption
	find(&opts)
	for _, o := range opts {
		out["key "+o.Digits] = o.ActionParam
	}
	var campaigns []models.BroadcastCampaign
	find(&campaigns)
	for _, c := range campaigns {
		out["broadcast "+c.Name] = c.Play
	}
	var wakeups []models.WakeupCall
	find(&wakeups)
	for _, w := range wakeups {
		out["wake-up "+w.Extension] = w.Prompt
	}
	return out
}

// After an import every prompt plays the recording it did before, and one
// whose recording is gone plays none.
func TestImportSounds(t *testing.T) {
	ScryptWorkFactor = 10
	t.Cleanup(func() { ScryptWorkFactor = 18 })
	src := soundsDB(t, "src")
	run(t, src,
		`INSERT INTO tenants (id, uuid, name, domain) VALUES (1, '`+uTenant+`', 'Harbour Dental', 'harbour.example'), (2, 'b', 'Theirs', 'theirs.example')`)
	node := func(id, typ string, config map[string]interface{}) models.IVRFlowNode {
		return models.IVRFlowNode{ID: id, Type: typ, Config: config}
	}
	// The other server gives the recordings the ids 98, 99 and 100, so an
	// old reference to 98 or 99 would play another one.
	deleted := recording(99, 1, "deleted")
	create(t, src, recording(5, 1, "welcome"), recording(98, 1, "closed"), recording(150, 1, "thanks"), recording(97, 2, "theirs"), deleted,
		&models.IVRMenu{ID: 9, TenantID: 1, Name: "recording:98", Extension: "9000", GreetLong: "recording:5", GreetShort: "recording:98",
			InvalidSound: "ivr/ivr-welcome.wav", ExitSound: "recording:99", TransferSound: "recording:150",
			FlowData: models.IVRFlowData{Nodes: []models.IVRFlowNode{
				node("menu", models.IVRNodeGather, map[string]interface{}{"promptType": "audio", "audioFile": "recording:98", "retryAudioFile": "recording:5",
					"invalidSound": "recording:150", "timeoutSound": "recording:99", "ttsText": "recording:98", "timeoutMs": 1234567890123}),
				node("speech", models.IVRNodeSpeech, map[string]interface{}{"promptType": "audio", "audioFile": "recording:5"}),
				node("play", models.IVRNodePlayAudio, map[string]interface{}{"audioFile": "recording:98", "loop": false}),
				node("gone", models.IVRNodePlayAudio, map[string]interface{}{"audioFile": "recording:97"}),
				node("custom", models.IVRNodePlayAudio, map[string]interface{}{"audioFile": "custom:recording:98"}),
				node("say", models.IVRNodePlayTTS, map[string]interface{}{"text": "recording:98"}),
			}}},
		&models.IVRMenuOption{ID: 1, TenantID: 1, IVRMenuID: 9, Digits: "1", Action: models.IVRActionPlayback, ActionParam: "recording:98"},
		&models.IVRMenuOption{ID: 2, TenantID: 1, IVRMenuID: 9, Digits: "2", Action: "transfer", ActionParam: "recording:98"},
		&models.BroadcastCampaign{ID: 1, TenantID: 1, Name: "Closing", Play: "recording:98"},
		&models.BroadcastCampaign{ID: 2, TenantID: 1, Name: "Spoken", Say: "recording:98"},
		&models.WakeupCall{ID: 1, TenantID: 1, Extension: "1001", Time: "07:00", Prompt: "recording:5"},
		&models.WakeupCall{ID: 2, TenantID: 1, Extension: "1002", Time: "07:00", Prompt: "recording:99"},
	)
	if err := src.Delete(deleted).Error; err != nil {
		t.Fatal(err)
	}
	// Postgres reads JSON columns as text; SQLite keeps what it was given.
	run(t, src, `UPDATE ivr_menus SET flow_data = CAST(flow_data AS text)`)

	from := &Service{DB: src, Dir: filepath.Join(t.TempDir(), "backups")}
	e, err := from.RunExport(1, 1, true, false, pass) // wake-up calls are history
	if err != nil || e.Status != "done" {
		t.Fatalf("export: %+v %v", e, err)
	}
	file, err := os.ReadFile(from.ExportPath(e))
	if err != nil {
		t.Fatal(err)
	}

	dst := soundsDB(t, "dst")
	run(t, dst, `INSERT INTO tenants (id, uuid, name, domain) VALUES (1, 'a', 'Existing', 'existing.example')`)
	create(t, dst, recording(5, 1, "not ours"), recording(97, 1, "not ours either"))
	to := &Service{DB: dst, Dir: filepath.Join(t.TempDir(), "backups")}
	d, err := to.openImport(upload(t, to, file), pass)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	p := d.preview()
	tenant, err := to.applyImport(dst, d, p)
	if err != nil || len(p.Conflicts) > 0 {
		t.Fatalf("import: %v %v", err, p.Conflicts)
	}

	before, after := soundsOf(t, src, 1), soundsOf(t, dst, tenant)
	if len(before) != 19 || len(after) != len(before) {
		t.Fatalf("%d sound fields, now %d", len(before), len(after))
	}
	missing := 0
	for place, was := range before {
		now := after[place]
		want, got := models.ResolveIVRAudio(src, 1, was), models.ResolveIVRAudio(dst, tenant, now)
		switch {
		case place == "key 2", !strings.HasPrefix(was, models.AudioRefRecording): // a transfer's number, or another sound
			if now != was {
				t.Errorf("%s: %q was changed to %q", place, was, now)
			}
		case want != got:
			t.Errorf("%s: played %q, now %q (stored %q, now %q)", place, want, got, was, now)
		case want == "":
			// Cleared, so that a recording added later can't take its place.
			if missing++; now != "" {
				t.Errorf("%s: %q has no recording, and is still %q", place, was, now)
			}
		}
	}
	if missing != 4 {
		t.Errorf("%d references to missing recordings, want 4", missing)
	}

	// Text that reads like a reference isn't one.
	var menu models.IVRMenu
	dst.Where("tenant_id = ?", tenant).First(&menu)
	if menu.Name != "recording:98" {
		t.Errorf("the menu's name: %q", menu.Name)
	}
	for _, n := range menu.FlowData.Nodes {
		if n.ID == "menu" && n.Config["ttsText"] != "recording:98" || n.ID == "say" && n.Config["text"] != "recording:98" {
			t.Errorf("spoken text of %s was changed: %v", n.ID, n.Config)
		}
	}
	var flow, say string
	dst.Table("ivr_menus").Where("tenant_id = ?", tenant).Pluck("flow_data", &flow)
	if !strings.Contains(flow, `"timeoutMs":1234567890123`) {
		t.Errorf("a number in the flow changed: %s", flow)
	}
	dst.Table("broadcast_campaigns").Where("tenant_id = ? AND name = ?", tenant, "Spoken").Pluck("say", &say)
	if say != "recording:98" {
		t.Errorf("a broadcast's text: %q", say)
	}

	// The admin is told what lost its sound.
	warned := strings.Join(p.Warnings, "\n")
	for _, w := range []string{"1 sound in ivr_menus.exit_sound", "2 sounds in ivr_menus.flow_data", "1 sound in wakeup_calls.prompt"} {
		if !strings.Contains(warned, w) {
			t.Errorf("no warning %q in: %s", w, warned)
		}
	}
}

// The columns have to be the ones in the database.
func TestSoundColumnsExist(t *testing.T) {
	db := soundsDB(t, "cols")
	for table, cols := range soundColumns {
		for _, c := range cols {
			if !db.Migrator().HasColumn(table, c) {
				t.Errorf("%s has no %s", table, c)
			}
		}
	}
}

// Phrases come along, with the recordings and voices they use, and what
// plays them still does.
func TestImportPhrases(t *testing.T) {
	ScryptWorkFactor = 10
	t.Cleanup(func() { ScryptWorkFactor = 18 })
	open := func(name string) *gorm.DB {
		db := soundsDB(t, name)
		if err := db.AutoMigrate(&models.AudioPhrase{}, &models.SpeechProfile{}, &models.SettingValue{}); err != nil {
			t.Fatal(err)
		}
		return db
	}
	src, dst := open("src"), open("dst")
	run(t, src, `INSERT INTO tenants (id, uuid, name, domain) VALUES (1, '`+uTenant+`', 'Harbour Dental', 'harbour.example')`)
	one := uint(1)
	const own = "/usr/share/freeswitch/sounds/tenants/1/media/recording/hello.wav"
	create(t, src, recording(5, 1, "welcome"),
		&models.SpeechProfile{ID: 3, Name: "Everyone's", Format: "openai", Enabled: true, Speaks: true},
		&models.SpeechProfile{ID: 4, TenantID: &one, Name: "Ours", Format: "openai", Enabled: true, Speaks: true},
		&models.AudioPhrase{ID: 7, TenantID: 1, Name: "Place in line", Pieces: []models.PhrasePiece{
			{Type: models.PhraseSound, Sound: "recording:5"}, {Type: models.PhraseSound, Sound: own},
			{Type: models.PhraseText, Text: "phrase:7", Voice: "profile:4|nova"}, {Type: models.PhraseText, Text: "Hi", Voice: "profile:3|nova"},
			{Type: models.PhraseValue, Value: "${queue_position}", Format: models.SayNumber}}},
		&models.AudioPhrase{ID: 8, Name: "Shared", Pieces: []models.PhrasePiece{{Type: models.PhrasePause, MS: 100}}},
		&models.Queue{ID: 1, TenantID: 1, Name: "Sales", Extension: "700", JoinSound: "phrase:7"},
		&models.Queue{ID: 2, TenantID: 1, Name: "Support", Extension: "701", JoinSound: "phrase:8"},
		&models.IVRMenu{ID: 9, TenantID: 1, Name: "Main", Extension: "9000", FlowData: models.IVRFlowData{Nodes: []models.IVRFlowNode{
			{ID: "m", Type: models.IVRNodeGather, Config: map[string]interface{}{"promptType": "audio", "audioFile": "phrase:7", "ttsVoice": "profile:4|nova"}}}}},
	)
	nova := []byte(`"profile:4|nova"`)
	if err := models.SetSettingValue(src, models.SettingScopeTenant, 1, models.SettingsCallHandling, models.SetCHSpokenVoice, models.SettingSet{Value: nova}); err != nil {
		t.Fatal(err)
	}
	run(t, src, `UPDATE ivr_menus SET flow_data = CAST(flow_data AS text)`)
	from := &Service{DB: src, Dir: filepath.Join(t.TempDir(), "backups")}
	e, err := from.RunExport(1, 1, true, false, pass)
	if err != nil || e.Status != "done" {
		t.Fatalf("export: %+v %v", e, err)
	}
	file, err := os.ReadFile(from.ExportPath(e))
	if err != nil {
		t.Fatal(err)
	}

	run(t, dst, `INSERT INTO tenants (id, uuid, name, domain) VALUES (1, 'a', 'Existing', 'existing.example')`)
	two := uint(1)
	create(t, dst, recording(50, 1, "not ours"), &models.AudioPhrase{ID: 7, TenantID: 1, Name: "Not ours"},
		&models.SpeechProfile{ID: 40, TenantID: &two, Name: "Not ours", Format: "openai"})
	to := &Service{DB: dst, Dir: filepath.Join(t.TempDir(), "backups")}
	d, err := to.openImport(upload(t, to, file), pass)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	p := d.preview()
	tenant, err := to.applyImport(dst, d, p)
	if err != nil || len(p.Conflicts) > 0 {
		t.Fatalf("import: %v %v", err, p.Conflicts)
	}

	var ph models.AudioPhrase
	var rec models.Recording
	var prof models.SpeechProfile
	if err := dst.Where("tenant_id = ?", tenant).First(&ph).Error; err != nil {
		t.Fatal(err)
	}
	dst.Where("tenant_id = ?", tenant).First(&rec)
	dst.Where("tenant_id = ?", tenant).First(&prof)
	voice := fmt.Sprintf("profile:%d|nova", prof.ID)
	want := []models.PhrasePiece{{Type: "sound", Sound: fmt.Sprintf("recording:%d", rec.ID)},
		{Type: "sound", Sound: strings.Replace(own, "tenants/1/", fmt.Sprintf("tenants/%d/", tenant), 1)},
		{Type: "text", Text: "phrase:7", Voice: voice}, {Type: "text", Text: "Hi"}, {Type: "value", Value: "${queue_position}", Format: "number"}}
	if !reflect.DeepEqual(ph.Pieces, want) {
		t.Errorf("pieces:\n%+v\nwant\n%+v", ph.Pieces, want)
	}
	ref := models.PhraseRef(ph.ID)
	var queues []models.Queue
	dst.Where("tenant_id = ?", tenant).Order("name").Find(&queues)
	if len(queues) != 2 || queues[0].JoinSound != ref || queues[1].JoinSound != "" {
		t.Errorf("queues: %+v", queues)
	}
	var menu models.IVRMenu
	dst.Where("tenant_id = ?", tenant).First(&menu)
	if c := menu.FlowData.Nodes[0].Config; c["audioFile"] != ref || c["ttsVoice"] != voice {
		t.Errorf("menu: %v, want %s and %s", c, ref, voice)
	}
	if v := models.SpokenVoice(dst, tenant); v != voice {
		t.Errorf("the tenant's voice: %q, want %q", v, voice)
	}
}
