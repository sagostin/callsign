package tts

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
	"callsign/utils/egress"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSpokenLimit(t *testing.T) {
	var asked atomic.Int32
	var broken atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if broken.Load() {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Write(make([]byte, 16000))
	}))
	defer srv.Close()
	egress.SetAllowedCIDRs([]string{"127.0.0.0/8"})
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{}, &models.SpeechProfile{}, &models.SpeechUsage{})
	plan := models.TenantProfile{Name: "Small"}
	db.Create(&plan)
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true, ProfileID: &plan.ID, Settings: "{}"})
	one := uint(1)
	db.Create(&models.SpeechProfile{ID: 1, Name: "Ours", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5})
	own := models.SpeechProfile{ID: 2, TenantID: &one, Name: "Theirs", Format: models.SpeechFormatElevenLabs, BaseURL: srv.URL, Enabled: true, Speaks: true, TimeoutSec: 5}
	db.Create(&own)
	s, err := NewService(&config.Config{TTSCachePath: t.TempDir()}, db)
	if err != nil {
		t.Fatal(err)
	}
	s.Rest = 0
	set := func(scope models.SettingScope, id uint, n string) {
		t.Helper()
		if err := models.SetSettingValue(db, scope, id, models.SettingsCallHandling, models.SetCHSpokenPerMonth, models.SettingSet{Value: []byte(n)}); err != nil {
			t.Fatal(err)
		}
	}
	used := func(want int64) {
		t.Helper()
		if n, err := models.SpokenCharacters(db, 1, time.Now()); n != want || err != nil {
			t.Errorf("used %d %v, want %d", n, err, want)
		}
	}
	spoken := func(text string, want bool) {
		t.Helper()
		if p := s.Say(1, "profile:1|brand", text); (p.Path != "") != want || !want && p.Voice != "kal" {
			t.Errorf("%q: %+v, want the provider's: %v", text, p, want)
		}
	}

	spoken("Héllo", true) // counted without a limit too, as characters
	used(5)
	set(models.SettingScopeSystem, 0, "12")
	spoken("Goodbye", true)
	used(12)
	n := asked.Load()
	spoken("More", false)
	spoken("Goodbye", true) // already made
	if used(12); asked.Load() != n {
		t.Error("a provider was asked past the limit")
	}
	if _, err := Speak(context.Background(), db, 1, &own, "Theirs is theirs", "", 1); err != nil {
		t.Errorf("its own provider: %v", err)
	}
	used(12)
	set(models.SettingScopeProfile, plan.ID, "16") // the plan's comes before the system's
	spoken("More", true)
	used(16)
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"spoken_characters":20}`)
	broken.Store(true)
	spoken("Oops", false)
	used(16) // what wasn't spoken doesn't count
	broken.Store(false)

	// Together they can't pass it.
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"spoken_characters":46}`)
	var wg sync.WaitGroup
	var ok, refused atomic.Int32
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := models.TakeSpoken(db, 1, 10, time.Now()); err == nil {
				ok.Add(1)
			} else if errors.Is(err, models.ErrSpokenLimit) {
				refused.Add(1)
			}
		}()
	}
	wg.Wait()
	if used(46); ok.Load() != 3 || refused.Load() != 7 {
		t.Errorf("%d let through, %d refused", ok.Load(), refused.Load())
	}
	if _, err := models.TakeSpoken(db, 1, 10, time.Now().AddDate(0, 1, 1)); err != nil {
		t.Errorf("next month: %v", err)
	}
	db.Model(&models.Tenant{}).Where("id = 1").Update("settings", `{"spoken_characters":-1}`)
	spoken("No limit at all", true)
}
