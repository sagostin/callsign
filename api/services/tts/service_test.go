package tts

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBuiltinPrompt(t *testing.T) {
	var none *Service
	p := none.Say(1, "", "I'll call | you\nback ${caller_id_name}$${x}\x00")
	if app, arg := p.App(); app != "speak" || arg != "flite|kal|I'll call you back {caller_id_name}{x}" && arg != "flite|kal|I'll call you back {caller_id_name}${x}" {
		t.Errorf("app: %s %q", app, arg)
	}
	if strings.Contains(p.Text, "${") {
		t.Errorf("FreeSWITCH would fill in %q", p.Text)
	}
	if f := none.Say(1, "", "I'll call").File(); f != "'tts://flite|kal|Ill call'" {
		t.Errorf("file: %q", f)
	}
	if f := none.Say(1, "", " \n").File(); f != "silence_stream://250" {
		t.Errorf("nothing to say: %q", f)
	}
}

func TestSay(t *testing.T) {
	var asked, status atomic.Int32
	var slow atomic.Bool
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if slow.Load() {
			time.Sleep(300 * time.Millisecond)
		}
		if st := int(status.Load()); st != 200 {
			w.WriteHeader(st)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 16000))
	}))
	defer srv.Close()

	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.SpeechProfile{}, &models.SpeechUsage{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	profile := models.SpeechProfile{Name: "V", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&profile)
	two := uint(2)
	other := models.SpeechProfile{TenantID: &two, Name: "Theirs", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&other)

	s, err := NewService(&config.Config{TTSCachePath: t.TempDir()}, db)
	if err != nil {
		t.Fatal(err)
	}
	s.Rest = 0

	// Without a setting, nothing is sent anywhere.
	if p := s.Say(1, "", "Welcome"); p.Path != "" || p.Voice != "kal" || asked.Load() != 0 {
		t.Fatalf("unset: %+v, asked %d", p, asked.Load())
	}
	set := func(v string) {
		t.Helper()
		if err := models.SetSettingValue(db, models.SettingScopeTenant, 1, models.SettingsCallHandling, models.SetCHSpokenVoice, models.SettingSet{Value: []byte(`"` + v + `"`)}); err != nil {
			t.Fatal(err)
		}
	}
	set("flite|slt")
	if p := s.Say(1, "", "Welcome"); p.Voice != "slt" {
		t.Errorf("built-in: %+v", p)
	}

	// The tenant's voice is asked once for a text.
	set("profile:1|brand")
	p := s.Say(1, "", "Welcome")
	if st, err := os.Stat(p.Path); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("%+v: %v", p, err)
	}
	if app, arg := p.App(); app != "playback" || arg != p.Path || p.File() != p.Path {
		t.Errorf("app: %s %s", app, arg)
	}
	if again := s.Say(1, "", " Welcome\n"); again.Path != p.Path || asked.Load() != 1 {
		t.Errorf("again: %+v, asked %d", again, asked.Load())
	}
	if else_ := s.Say(1, "profile:1|deep", "Welcome"); else_.Path == "" || else_.Path == p.Path {
		t.Errorf("another voice: %+v", else_)
	}
	// Another tenant's provider can't be used.
	if p := s.Say(1, "profile:2|brand", "Hello"); p.Path != "" {
		t.Errorf("another tenant's: %+v", p)
	}

	// Each digit is made once, whatever the numbers; outside English the
	// voice is given the figure.
	n := asked.Load()
	list := s.Digits(1, "profile:1|brand", "", "70071")
	files := strings.Split(strings.TrimPrefix(list, "file_string://"), "!")
	if len(files) != 5 || files[1] != files[2] || files[0] != files[3] || files[0] == files[1] || asked.Load()-n != 3 {
		t.Errorf("digits: %q, asked %d", list, asked.Load()-n)
	}
	if s.Digits(1, "profile:1|brand", "en/us/callie", "10") == "" || asked.Load()-n != 3 {
		t.Error("digits made before were asked for again")
	}
	if fr := s.Digits(1, "profile:1|brand", "fr/ca/june", "7"); fr == "" || fr == "file_string://"+files[0] {
		t.Errorf("French: %q", fr)
	}
	if got := s.Digits(1, "flite|slt", "", "12"); got != "tts://flite|slt|One. Two." {
		t.Errorf("built-in digits: %q", got)
	}
	// What the chosen voice can't say is left to the recorded numbers.
	if s.Digits(1, "profile:2|brand", "", "1") != "" || s.Digits(1, "profile:1|brand", "", "1a") != "" || (*Service)(nil).Digits(1, "flite|slt", "", "1") != "" {
		t.Error("digits it can't say")
	}

	// A slow provider: the built-in voice now, the chosen one next time.
	slow.Store(true)
	s.Wait = 30 * time.Millisecond
	if p := s.Say(1, "", "Slow"); p.Path != "" || p.Voice != "kal" {
		t.Errorf("slow: %+v", p)
	}
	time.Sleep(time.Second)
	n = asked.Load()
	if p := s.Say(1, "", "Slow"); p.Path == "" || asked.Load() != n {
		t.Errorf("after: %+v, asked %d more", p, asked.Load()-n)
	}

	// A failing one isn't asked for each caller.
	slow.Store(false)
	s.Wait, s.Rest = 5*time.Second, time.Hour
	status.Store(500)
	n = asked.Load()
	for _, text := range []string{"A", "B", "C"} {
		if p := s.Say(1, "", text); p.Path != "" {
			t.Errorf("failing: %+v", p)
		}
	}
	if got := asked.Load() - n; got != 1 {
		t.Errorf("a failing provider was asked %d times", got)
	}
	if p := s.Say(1, "", "Welcome"); p.Path == "" {
		t.Error("audio already there should still play")
	}

	// What nobody hears goes.
	s.sweep(time.Now().Add(keepUnused - time.Hour))
	if _, err := os.Stat(p.Path); err != nil {
		t.Error("removed too early")
	}
	s.sweep(time.Now().Add(keepUnused + time.Hour))
	if _, err := os.Stat(p.Path); err == nil {
		t.Error("still there")
	}
}
