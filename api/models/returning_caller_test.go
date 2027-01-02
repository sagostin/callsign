package models

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestLastDealtWith(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &CallRecord{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{Name: "A", Domain: "a.test", Settings: `{"country":"US"}`})
	now := time.Now()
	call := func(hoursAgo int, r CallRecord) {
		r.UUID, r.StartTime = uuid.New(), now.Add(-time.Duration(hoursAgo)*time.Hour)
		if r.TenantID == 0 {
			r.TenantID = 1
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	in := func(from, by string) CallRecord {
		return CallRecord{Direction: CallDirectionInbound, CallerIDNumber: from, DestinationNumber: "+15125550100", AnsweredBy: by}
	}
	out := func(ext, to string) CallRecord {
		return CallRecord{Direction: CallDirectionOutbound, Extension: ext, DestinationNumber: to, GatewayName: "main"}
	}
	call(30, in("+13105550177", "1001"))
	call(10, out("1002", "3105550177"))
	call(9, in("3105550177", "")) // a missed call says nothing
	barred := out("1003", "3105550177")
	barred.GatewayName = ""
	call(8, barred)
	call(7, out("1004", "+12125550177")) // ends the same, somebody else
	theirs := in("+13105550177", "1005")
	theirs.TenantID = 2
	call(1, theirs)
	call(5, in("+442079460177", "1006"))

	for _, c := range []struct {
		name, number string
		hours        int
		among        []string
		want         string
		called       bool
	}{
		{"who called them, though they wrote it otherwise", "+13105550177", 72, nil, "1002", true},
		{"the carrier sends ten digits", "3105550177", 72, nil, "1002", true},
		{"too long ago", "+13105550177", 5, nil, "", false},
		{"one of these", "+13105550177", 72, []string{"1001", "1009"}, "1001", false},
		{"none of these", "+13105550177", 72, []string{"1009"}, "", false},
		{"nobody is free", "+13105550177", 72, []string{}, "", false},
		{"from abroad", "+442079460177", 72, nil, "1006", false},
		{"a stranger", "+13105550178", 72, nil, "", false},
		{"hidden", "anonymous", 72, nil, "", false},
		{"a colleague", "1001", 72, nil, "", false},
	} {
		got, ok, err := LastDealtWith(db, 1, c.number, now.Add(-time.Duration(c.hours)*time.Hour), c.among)
		if err != nil || ok != (c.want != "") || got.Extension != c.want || got.Called != c.called {
			t.Errorf("%s: %+v %v %v", c.name, got, ok, err)
		}
	}
}

func TestReturningCallersSettings(t *testing.T) {
	for _, c := range []struct {
		in ReturningCallers
		ok bool
		to ReturningCallers
	}{
		{ReturningCallers{}, true, ReturningCallers{0, 15}},
		{ReturningCallers{24, 20}, true, ReturningCallers{24, 20}},
		{ReturningCallers{-1, 20}, false, ReturningCallers{}},
		{ReturningCallers{MaxReturnHours + 1, 20}, false, ReturningCallers{}},
		{ReturningCallers{24, 61}, false, ReturningCallers{}},
		{ReturningCallers{24, 2}, false, ReturningCallers{}},
	} {
		r := c.in
		if err := r.Clean(); (err == nil) != c.ok || c.ok && r != c.to {
			t.Errorf("%+v: %+v %v", c.in, r, err)
		}
	}
}
