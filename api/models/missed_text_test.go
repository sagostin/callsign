package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestFillText(t *testing.T) {
	for _, c := range []struct{ body, person, want string }{
		{"Hi {person}, this is {name}.", "Ann", "Hi Ann, this is Acme."},
		{"Hi {person}, this is {name}.", "", "Hi, this is Acme."},
		{"{person}, we're {name}", "{name}", "{name}, we're Acme"},
		{"{person}, we're closed", "", "we're closed"},
		{"Thanks, {person}! Bye {person}", "", "Thanks! Bye"},
		{"Thanks, {person}!", "Ann", "Thanks, Ann!"},
		{"Plain", "", "Plain"},
	} {
		if got := FillText(c.body, "Acme", c.person); got != c.want {
			t.Errorf("FillText(%q, %q) = %q, want %q", c.body, c.person, got, c.want)
		}
	}
}

func TestNobodyAnswered(t *testing.T) {
	start := time.Now()
	for name, c := range map[string]struct {
		r      CallRecord
		lasted time.Duration
		hungUp bool
		want   bool
	}{
		"rang out":                 {CallRecord{}, 30 * time.Second, false, true},
		"declined or busy at once": {CallRecord{}, time.Second, false, true},
		"gave up":                  {CallRecord{}, 12 * time.Second, true, true},
		"gave up at once":          {CallRecord{}, time.Second, true, false},
		"voicemail or menu":        {CallRecord{AnswerTime: &start}, 40 * time.Second, true, true},
		"answered":                 {CallRecord{BridgeTime: &start}, time.Minute, true, false},
		"answered by an agent":     {CallRecord{AnsweredBy: "1001"}, time.Minute, true, false},
		"outbound":                 {CallRecord{Direction: CallDirectionOutbound}, time.Minute, false, false},
	} {
		end := start.Add(c.lasted)
		c.r.StartTime, c.r.EndTime = start, &end
		if c.r.Direction == "" {
			c.r.Direction = CallDirectionInbound
		}
		if got := c.r.NobodyAnswered(c.hungUp); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestCheckMissedText(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:checkmissed?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Destination{}, &TimeCondition{}, &HolidayList{}, &Contact{}, &PersonalContact{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{ID: 1, Name: "Acme", Domain: "a.test"})
	db.Create(&Destination{ID: 7, TenantID: 1, DestinationNumber: "+15125550107", SMSEnabled: true})
	db.Create(&Destination{ID: 8, TenantID: 2, DestinationNumber: "+15125550108", SMSEnabled: true})
	hours := TimeCondition{ID: 4, TenantID: 1, Name: "Hours", Extension: "800", Enabled: true}
	if err := db.Create(&hours).Error; err != nil {
		t.Fatal(err)
	}
	p := func(n uint) *uint { return &n }
	for name, c := range map[string]struct {
		m   MissedCallText
		sms bool
		bad string
	}{
		"off":                    {MissedCallText{MissedTextFromID: p(99)}, false, ""},
		"from itself":            {MissedCallText{MissedTextOn: true}, true, ""},
		"can't text":             {MissedCallText{MissedTextOn: true}, false, "can't send texts"},
		"from another":           {MissedCallText{MissedTextOn: true, MissedTextFromID: p(7), MissedTextHoursID: p(4)}, false, ""},
		"from another tenant's":  {MissedCallText{MissedTextOn: true, MissedTextFromID: p(8)}, true, "texting numbers"},
		"hours that don't exist": {MissedCallText{MissedTextOn: true, MissedTextHoursID: p(5)}, true, "time condition"},
		"too long":               {MissedCallText{MissedTextOn: true, MissedTextOpen: strings.Repeat("a", 321)}, true, "320"},
	} {
		d := Destination{ID: 1, TenantID: 1, SMSEnabled: c.sms, MissedCallText: c.m}
		err := d.CheckMissedText(db, 1)
		if (err == nil) != (c.bad == "") || err != nil && !strings.Contains(err.Error(), c.bad) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A time condition that is gone means closed.
	d := Destination{TenantID: 1, MissedCallText: MissedCallText{MissedTextHoursID: p(99), MissedTextClosed: "Closed"}}
	if got := d.MissedText(db, time.Now(), ""); got != "Closed" {
		t.Error(got)
	}
}
