package esl

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// fakeSwitch answers what phrases ask of FreeSWITCH.
func fakeSwitch(asked *[]string) func(string) string {
	return func(cmd string) string {
		*asked = append(*asked, cmd)
		if strings.HasPrefix(cmd, "strepoch ") {
			return "1700000000"
		}
		if rest, ok := strings.CutPrefix(cmd, "say_string en.wav en "); ok {
			return "file_string://digits/" + strings.ReplaceAll(rest, " ", "_") + ".wav"
		}
		return "-ERR"
	}
}

func TestPhraseList(t *testing.T) {
	var asked []string
	c := &Call{tenantID: 1, ask: fakeSwitch(&asked)}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{DB: db}
	values := map[string]string{"queue_position": "3", "name": "O'Brien!\nBob|x", "balance": "$1,250.50", "words": "about ten"}
	value := func(n string) string { return values[n] }
	for name, tc := range map[string]struct {
		p    models.PhrasePiece
		want string
	}{
		"number":            {models.PhrasePiece{Type: "value", Value: "${queue_position}", Format: "number"}, "digits/number_pronounced_3.wav"},
		"money":             {models.PhrasePiece{Type: "value", Value: "${balance}", Format: "currency"}, "digits/currency_pronounced_1250.50.wav"},
		"phone number":      {models.PhrasePiece{Type: "value", Value: "+1 (512) 555-0142", Format: "digits"}, "digits/number_iterated_15125550142.wav"},
		"date":              {models.PhrasePiece{Type: "value", Value: "2026-03-01", Format: "date"}, "digits/current_date_pronounced_1700000000.wav"},
		"not a number":      {models.PhrasePiece{Type: "value", Value: "${words}", Format: "number"}, "tts://flite|kal|about ten"},
		"nothing filled in": {models.PhrasePiece{Type: "value", Value: "${missing}", Format: "number"}, ""},
		"text":              {models.PhrasePiece{Type: "text", Text: "Hello ${name}, hi!"}, "tts://flite|kal|Hello O\u2019Brien. Bob x, hi."},
		"pause":             {models.PhrasePiece{Type: "pause", MS: 500}, "silence_stream://500"},
	} {
		want := tc.want
		if want != "" {
			want = "file_string://" + want
		}
		if got := m.phrase(c, 1, []models.PhrasePiece{tc.p}, value); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// In order, whatever takes longest.
	got := m.phrase(c, 1, []models.PhrasePiece{{Type: "text", Text: "You are caller"}, {Type: "value", Value: "${queue_position}", Format: "number"}, {Type: "text", Text: "in line"}}, value)
	if want := "file_string://tts://flite|kal|You are caller!digits/number_pronounced_3.wav!tts://flite|kal|in line"; got != want {
		t.Errorf("%q", got)
	}
	// A moment is asked for by the tenant's clock.
	asked = nil
	ny, _ := time.LoadLocation("America/New_York")
	c.sayFiles("2026-07-01T16:00:00Z", models.SayTime, ny)
	if !reflect.DeepEqual(asked, []string{"strepoch 2026-07-01 12:00:00", "say_string en.wav en current_time pronounced 1700000000"}) {
		t.Errorf("asked %q", asked)
	}
}
