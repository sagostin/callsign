package esl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"callsign/models"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

func packs(t *testing.T, files ...string) {
	t.Helper()
	old := models.PromptsRoot
	models.PromptsRoot = t.TempDir()
	t.Cleanup(func() { models.PromptsRoot = old })
	for _, f := range files {
		p := filepath.Join(models.PromptsRoot, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// ran serves the switch's side of a call until the handler is done and
// returns the applications it was asked to run.
// speaks lists the languages it can say: "x" has module and entry, "x-" only
// the module.
func ran(t *testing.T, speaks string, handler func(*Call)) []string {
	t.Helper()
	f := startCall(t, func(c *Call) {
		handler(c)
		c.Execute("hangup", "", false)
	})
	var out []string
	for {
		cmd, h := f.readCommand()
		if m, ok := strings.CutPrefix(cmd, "api module_exists "); ok {
			l := strings.TrimPrefix(m, "mod_say_")
			body := fmt.Sprint(strings.Contains(" "+speaks+" ", " "+l+" ") || strings.Contains(speaks, l+"-"))
			fmt.Fprintf(f.c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(body), body)
			continue
		}
		if strings.HasPrefix(cmd, "api say_string ") {
			body := "-ERR Usage\n" // a module that can't list its files
			if strings.HasPrefix(cmd, "api say_string ru.wav ru number pronounced ") {
				body = "file_string://digits/200.wav!digits/5.wav"
			}
			fmt.Fprintf(f.c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(body), body)
			continue
		}
		if l, ok := strings.CutPrefix(cmd, "api xml_locate languages language name "); ok {
			body := "can't find anything\n"
			if strings.Contains(" "+speaks+" ", " "+l+" ") {
				body = `<language name="` + l + `"></language>`
			}
			fmt.Fprintf(f.c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(body), body)
			continue
		}
		f.reply()
		if h["execute-app-name"] == "hangup" {
			return out
		}
		out = append(out, strings.TrimSpace(h["execute-app-name"]+" "+strings.ReplaceAll(h["execute-app-arg"], models.PromptsRoot, "$")))
		f.event("Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: "+h["event-uuid"])
	}
}

func check(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPromptsInCallLanguage(t *testing.T) {
	packs(t, "fr/ca/june/ivr/8000/ivr-a.wav", "en/us/callie/ivr/8000/ivr-a.wav", "en/us/callie/ivr/8000/ivr-b.wav", "en/us/callie/digits/8000/1.wav")
	got := ran(t, "fr", func(c *Call) {
		c.useLanguage(1, "fr/ca/june", "")
		c.Execute("playback", "ivr/ivr-a.wav", true)
		c.Execute("playback", "file_string://ivr/ivr-a.wav!ivr/ivr-b.wav!digits/1.wav", true)
		c.Execute("play_and_get_digits", "1 4 1 5000 # ivr/ivr-b.wav ivr/ivr-a.wav pin \\d+ 5000", true)
		c.Execute("playback", "/x/ivr/ivr-b.wav", true)
		c.Execute("say", "en number pronounced 45", true)
	})
	check(t, got,
		"set sound_prefix=$/fr/ca/june", "set sound_prefix_enforced=true",
		"playback ivr/ivr-a.wav",
		"playback file_string://ivr/ivr-a.wav!$/en/us/callie/ivr/ivr-b.wav!$/en/us/callie/digits/1.wav",
		"play_and_get_digits 1 4 1 5000 # $/en/us/callie/ivr/ivr-b.wav ivr/ivr-a.wav pin \\d+ 5000",
		"playback /x/ivr/ivr-b.wav",
		"say fr number pronounced 45")
}

func TestNumbersWithoutSayModule(t *testing.T) {
	var files []string
	for _, n := range []string{"0", "1", "4", "5", "12"} {
		files = append(files, "da/dk/x/digits/8000/"+n+".wav")
	}
	packs(t, files...)
	got := ran(t, "", func(c *Call) {
		c.useLanguage(1, "da/dk/x", models.PackDir(1, "da/dk/x")) // already set by the dialplan
		c.Execute("say", "en number pronounced 12", true)
		c.Execute("say", "en number pronounced 45", true)
		c.Execute("say", "en number iterated 12", true)
		c.Execute("say", "en current_date_time pronounced 1", true)
	})
	check(t, got,
		"playback digits/12.wav",
		"playback file_string://digits/4.wav!digits/5.wav",
		"playback file_string://digits/1.wav!digits/2.wav", // 2 is nowhere: left as it was
		"unset sound_prefix_enforced", "say en current_date_time pronounced 1", "set sound_prefix_enforced=true")
}

func TestSayModuleWithoutLanguageEntry(t *testing.T) {
	packs(t, "es/ar/mario/digits/8000/4.wav", "es/ar/mario/digits/8000/5.wav")
	say := func(c *Call) {
		c.useLanguage(1, "es/ar/mario", models.PackDir(1, "es/ar/mario"))
		c.Execute("say", "en number pronounced 45", true)
	}
	check(t, ran(t, "es_ar es", say), "say es_ar number pronounced 45")
	check(t, ran(t, "es_ar- es", say), "say es number pronounced 45")
	check(t, ran(t, "es_ar-", say), "playback file_string://digits/4.wav!digits/5.wav")
}

// A number is never spoken with a part missing.
func TestVoiceLacksNumber(t *testing.T) {
	say := func(c *Call) {
		c.useLanguage(1, "ru/RU/elena", models.PackDir(1, "ru/RU/elena"))
		c.Execute("say", "en number pronounced 205", true)
	}
	files := []string{"ru/RU/elena/digits/8000/0.wav", "ru/RU/elena/digits/8000/2.wav", "ru/RU/elena/digits/8000/5.wav"}
	packs(t, files...)
	check(t, ran(t, "ru", say), "playback file_string://digits/2.wav!digits/0.wav!digits/5.wav")
	packs(t, append(files, "ru/RU/elena/digits/8000/200.wav")...)
	check(t, ran(t, "ru", say), "say ru number pronounced 205")
}

func TestNoLanguageChangesNothing(t *testing.T) {
	packs(t)
	got := ran(t, "", func(c *Call) {
		c.useLanguage(1, "", "")
		c.Execute("playback", "ivr/ivr-a.wav", true)
		c.Execute("say", "en number pronounced 45", true)
	})
	check(t, got, "playback ivr/ivr-a.wav", "say en number pronounced 45")
}

func TestCallLanguage(t *testing.T) {
	db := recordingDB(t)
	packs(t, "fr/ca/june/digits/1.wav", "fr/ca/june/ivr/a.wav", "es/ar/mario/digits/1.wav", "es/ar/mario/ivr/a.wav")
	db.Create(&models.SettingValue{Scope: models.SettingScopeTenant, ScopeID: 1, Module: models.SettingsCallHandling, Key: models.SetCHLanguage, Value: `"fr/ca/june"`})
	db.Model(&models.Extension{}).Where("extension = ?", "1001").Update("language", "es/ar/mario")
	for name, c := range map[string]struct {
		vars map[string]string
		want string
	}{
		"from outside":              {map[string]string{}, "fr/ca/june"},
		"their own phone":           {map[string]string{"sip_auth_username": "1001", "sip_auth_realm": "pbx.test"}, "es/ar/mario"},
		"a message for them":        {map[string]string{"voicemail_action": "deposit", "voicemail_id": "1001"}, "es/ar/mario"},
		"opening their mailbox":     {map[string]string{"voicemail_action": "check", "voicemail_id": "1001"}, "fr/ca/june"},
		"a call we placed to them":  {map[string]string{"dialed_user": "1001", "dialed_domain": "pbx.test"}, "es/ar/mario"},
		"another tenant's same ext": {map[string]string{"dialed_user": "1001", "dialed_domain": "b.test"}, "fr/ca/june"},
	} {
		ev := &eventsocket.Event{Header: eventsocket.EventHeader{"Variable_domain_name": "pbx.test"}}
		for k, v := range c.vars {
			ev.Header["Variable_"+k] = v
		}
		if id, got := callLanguage(db, ev); id != 1 || got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
