package models

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"testing"
)

// Audio, voicemail, transcripts and pickup, over every mix of what the
// extension, its profile, the tenant and a locked plan set. Deleting the
// profile changes none of it.
func TestProfileSettings(t *testing.T) {
	db := identityDB(t)
	if err := db.AutoMigrate(&TenantProfile{}, &SettingValue{}, &VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(9))
	sw := func() *bool { return []*bool{nil, new(bool), func() *bool { b := true; return &b }()}[r.Intn(3)] }
	mode := func() *string {
		m := []string{TranscribeAutomatic, TranscribeOnDemand, TranscribeOff}[r.Intn(3)]
		return []*string{nil, &m}[r.Intn(2)]
	}
	switches := []string{"voicemail.email_notify", "voicemail.email_attach_audio", "voicemail.email_delete_after",
		"transcription.recording_auto", "transcription.live_auto"}
	const modeID = "transcription.voicemail_mode"
	const music = "call_handling.hold_music"

	for i := range 300 {
		plan := TenantProfile{Name: fmt.Sprint("Plan", i)}
		db.Create(&plan)
		tenant := Tenant{Name: "T", Domain: fmt.Sprint(i, ".test"), ProfileID: &plan.ID}
		db.Create(&tenant)
		p := ExtensionProfile{TenantID: tenant.ID, Name: "P", Settings: map[string]interface{}{}}
		p.Permissions.Voicemail = sw()

		want := map[string]interface{}{}
		put := func(id string, own, prof, ten, lock interface{}) {
			module, key := splitID(id)
			d, _ := LookupSetting(module, key)
			want[id] = d.Default
			for _, v := range []interface{}{ten, prof, own} {
				if v != nil {
					want[id] = v
				}
			}
			if prof != nil {
				p.Settings[id] = prof
			}
			row := func(scope SettingScope, sid uint, v interface{}, locked bool) {
				if v != nil {
					b, _ := json.Marshal(v)
					db.Create(&SettingValue{Scope: scope, ScopeID: sid, Module: module, Key: key, Value: string(b), Locked: locked})
				}
			}
			row(SettingScopeTenant, tenant.ID, ten, false)
			if lock != nil {
				want[id] = lock
				row(SettingScopeProfile, plan.ID, lock, true)
			}
		}
		val := func(b *bool) interface{} {
			if b == nil {
				return nil
			}
			return *b
		}
		str := func(s *string) interface{} {
			if s == nil {
				return nil
			}
			return *s
		}
		own := make([]*bool, len(switches))
		for k, id := range switches {
			own[k] = sw()
			var lock interface{}
			if r.Intn(5) == 0 {
				lock = r.Intn(2) == 0
			}
			put(id, val(own[k]), val(sw()), val(sw()), lock)
		}
		ownMode := mode()
		put(modeID, str(ownMode), str(mode()), str(mode()), nil)
		e := Extension{TenantID: tenant.ID, Extension: "1001", Enabled: true, TranscribeRecordings: own[3], TranscribeLive: own[4]}
		var profMusic interface{}
		if r.Intn(2) == 0 {
			e.HoldMusic = "silence_stream://-1"
		}
		if r.Intn(2) == 0 {
			profMusic = "local_stream://default"
		}
		put(music, map[bool]interface{}{true: e.HoldMusic}[e.HoldMusic != ""], profMusic, nil, nil)
		e.RingTone, p.RingTone = pickOf(r, "", "mine"), pickOf(r, "", "ours")
		e.CallGroup, p.CallGroup = pickOf(r, "", "sales"), pickOf(r, "", "floor")
		e.PickupGroup, p.PickupGroup = pickOf(r, "", "front"), pickOf(r, "", "back")
		db.Create(&p)
		e.ProfileID = &p.ID
		db.Create(&e)
		vm := r.Intn(2) == 0
		db.Model(&e).Update("voicemail_enabled", vm)
		if p.Permissions.Voicemail != nil {
			vm = *p.Permissions.Voicemail
		}
		box := VoicemailBox{TenantID: tenant.ID, Extension: "1001", EmailNotify: own[0], AttachFile: own[1], DeleteAfterEmail: own[2], TranscribeMode: ownMode}
		db.Create(&box)
		// Colleagues in one group each; one gets it from the profile.
		db.Create(&Extension{TenantID: tenant.ID, Extension: "1002", Enabled: true, CallGroup: "front"})
		db.Create(&Extension{TenantID: tenant.ID, Extension: "1003", Enabled: true, CallGroup: "back, sales"})
		db.Create(&Extension{TenantID: tenant.ID, Extension: "1004", Enabled: true, ProfileID: &p.ID})

		or := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		in, from := or(e.CallGroup, p.CallGroup), or(e.PickupGroup, p.PickupGroup)
		groups := or(from, in)
		var targets []string
		for ext, g := range map[string]string{"1002": "front", "1003": "back, sales", "1004": p.CallGroup} {
			if groups != "" && slices.Contains(SplitGroups(g), groups) {
				targets = append(targets, ext)
			}
		}
		slices.Sort(targets)

		check := func(when string) {
			t.Helper()
			var x Extension
			var b VoicemailBox
			db.First(&x, e.ID)
			db.First(&b, box.ID)
			set := VoicemailSettingsFor(db, &b)
			got := map[string]interface{}{switches[0]: set.EmailNotify, switches[1]: set.EmailAttach, switches[2]: set.DeleteAfterEmail,
				switches[3]: RecordingAutoTranscribe(db, tenant.ID, &x), switches[4]: LiveAutoTranscribe(db, tenant.ID, &x),
				modeID: VoicemailTranscribeMode(db, tenant.ID, b.ID),
				music:  settingString(extensionLayers(db, tenant.ID, &x), SettingsCallHandling, SetCHHoldMusic)}
			for id, w := range want {
				if got[id] != w {
					t.Errorf("mix %d %s: %s = %v, want %v", i, when, id, got[id], w)
				}
			}
			if on, _ := VoicemailOn(db, &x); on != vm {
				t.Errorf("mix %d %s: voicemail %v, want %v", i, when, on, vm)
			}
			f := WithProfile(db, &x)
			if f.RingTone != or(e.RingTone, p.RingTone) || f.CallGroup != in || f.PickupGroup != from {
				t.Errorf("mix %d %s: ring and groups %q %q %q", i, when, f.RingTone, f.CallGroup, f.PickupGroup)
			}
			if got := PickupTargets(db, tenant.ID, "1001"); !slices.Equal(got, targets) {
				t.Errorf("mix %d %s: picks up from %v, want %v", i, when, got, targets)
			}
		}
		check("with its profile")
		if err := KeepProfileSettings(db, &p); err != nil {
			t.Fatal(err)
		}
		db.Delete(&p)
		check("after the profile went")
		if t.Failed() {
			return
		}
	}
}

func splitID(id string) (ModuleKey, string) {
	for _, d := range settingRegistry {
		if d.ID() == id {
			return d.Module, d.Key
		}
	}
	panic(id)
}

func pickOf(r *rand.Rand, of ...string) string { return of[r.Intn(len(of))] }

// Where a value is said to come from, and another tenant's profile giving
// nothing.
func TestProfileSettingSource(t *testing.T) {
	db := identityDB(t)
	if err := db.AutoMigrate(&TenantProfile{}, &SettingValue{}, &VoicemailBox{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "A", Domain: "a.test"})
	db.Create(&Tenant{Name: "B", Domain: "b.test"})
	p := ExtensionProfile{TenantID: 1, Name: "Shop", Settings: map[string]interface{}{"voicemail.email_notify": false, "voicemail.max_messages": 3}}
	db.Create(&p)
	d, _ := LookupSetting(ModuleVoicemail, SetVMEmailNotify)
	ext := Extension{TenantID: 1, Extension: "1", ProfileID: &p.ID}
	s := extensionLayers(db, 1, &ext).Resolve(d, SettingScopeExtension)
	if s.Value != false || s.Own != nil || s.Source != SourceExtensionProfile || s.SourceName != "Shop" || s.InheritedSource != SourceExtensionProfile {
		t.Errorf("from the profile: %+v", s)
	}
	s = extensionLayers(db, 1, &ext).WithExtension(map[string]interface{}{d.ID(): true}).Resolve(d, SettingScopeExtension)
	if s.Value != true || s.Own != true || s.Source != "extension" || s.Inherited != false {
		t.Errorf("its own: %+v", s)
	}
	if v := settingInt(extensionLayers(db, 1, &ext), ModuleVoicemail, SetVMMaxMessages); v == 3 {
		t.Error("a setting profiles can't have counted")
	}
	theirs := Extension{TenantID: 2, Extension: "1", ProfileID: &p.ID}
	if s = extensionLayers(db, 2, &theirs).Resolve(d, SettingScopeExtension); s.Value != true {
		t.Errorf("another tenant's profile counted: %+v", s)
	}
}
