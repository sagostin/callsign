package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPhrases(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&AudioPhrase{}, &Recording{}, &SpeechProfile{}, &Queue{}); err != nil {
		t.Fatal(err)
	}
	mine := AudioPhrase{TenantID: 1, Name: "Place in line", Pieces: []PhrasePiece{{Type: PhraseSound, Sound: "/usr/share/freeswitch/sounds/tenants/1/media/recording/hello.wav"}}}
	shared := AudioPhrase{Name: "Shared", Pieces: []PhrasePiece{{Type: PhrasePause, MS: 500}}}
	db.Create(&mine)
	db.Create(&shared)

	for _, c := range []struct {
		tenant uint
		ref    string
		ok     bool
	}{
		{1, PhraseRef(mine.ID), true}, {2, PhraseRef(mine.ID), false}, {2, PhraseRef(shared.ID), true},
		{1, "phrase:99", false}, {1, "phrase:x", false}, {1, "phrase:", false},
	} {
		if err := ValidateIVRAudio(db, c.tenant, c.ref); (err == nil) != c.ok {
			t.Errorf("tenant %d, %s: %v", c.tenant, c.ref, err)
		}
		if f := ResolveIVRAudio(db, c.tenant, c.ref); f != "" {
			t.Errorf("a phrase was resolved to a file: %q", f)
		}
	}

	for name, c := range map[string]struct {
		p  PhrasePiece
		ok bool
	}{
		"stock sound":        {PhrasePiece{Type: PhraseSound, Sound: "ivr/ivr-welcome.wav"}, true},
		"another's sound":    {PhrasePiece{Type: PhraseSound, Sound: "/usr/share/freeswitch/sounds/tenants/2/media/recording/a.wav"}, false},
		"phrase in a phrase": {PhrasePiece{Type: PhraseSound, Sound: PhraseRef(shared.ID)}, false},
		"separator in name":  {PhrasePiece{Type: PhraseSound, Sound: "custom:a!b.wav"}, false},
		"no sound":           {PhrasePiece{Type: PhraseSound}, false},
		"text":               {PhrasePiece{Type: PhraseText, Text: "Hello ${caller_name}"}, true},
		"empty text":         {PhrasePiece{Type: PhraseText, Text: "  "}, false},
		"unknown voice":      {PhrasePiece{Type: PhraseText, Text: "Hello", Voice: "profile:9|x"}, false},
		"value":              {PhrasePiece{Type: PhraseValue, Value: "${caller_input}", Format: SayDigits}, true},
		"value, no format":   {PhrasePiece{Type: PhraseValue, Value: "3"}, false},
		"pause too long":     {PhrasePiece{Type: PhrasePause, MS: 60000}, false},
		"unknown":            {PhrasePiece{Type: "execute"}, false},
	} {
		if err := CheckPhrasePieces(db, 1, []PhrasePiece{c.p}); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Fields of another kind don't stay behind.
	left := []PhrasePiece{{Type: PhrasePause, MS: 300, Text: "x", Sound: "y"}}
	if err := CheckPhrasePieces(db, 1, left); err != nil || left[0] != (PhrasePiece{Type: PhrasePause, MS: 300}) {
		t.Errorf("%+v %v", left[0], err)
	}

	// A recording a phrase plays, and a phrase something plays, are in use.
	db.Create(&Queue{TenantID: 1, Name: "Sales", JoinSound: PhraseRef(mine.ID)})
	if u := SoundUses(db, mine.Pieces[0].Sound); len(u) != 1 || !strings.Contains(u[0], "Place in line") {
		t.Errorf("recording's uses: %v", u)
	}
	if u := SoundUses(db, PhraseRef(mine.ID)); len(u) != 1 || !strings.Contains(u[0], "Sales") {
		t.Errorf("phrase's uses: %v", u)
	}
}

func TestParseSayTime(t *testing.T) {
	loc, _ := time.LoadLocation("America/Chicago")
	for v, want := range map[string]string{
		"2026-03-01": "2026-03-01 00:00", "2026-03-01 15:30": "2026-03-01 15:30", "2026-03-01T15:30": "2026-03-01 15:30",
		"2026-03-01T15:30:00Z": "2026-03-01 09:30", "1700000000": "2023-11-14 16:13", "tomorrow": "", "1234": "", "25:00": "",
	} {
		got := ""
		if x, ok := ParseSayTime(v, loc); ok {
			got = x.Format("2006-01-02 15:04")
		}
		if got != want {
			t.Errorf("%s: %q, want %q", v, got, want)
		}
	}
}
