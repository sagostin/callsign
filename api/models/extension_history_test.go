package models

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestExtensionHistory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&CallRecord{}, &CallEvent{}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	add := func(name string, r CallRecord) CallRecord {
		t.Helper()
		at = at.Add(time.Minute)
		r.UUID, r.StartTime, r.CallerIDName = uuid.New(), at, name
		r.AlegUUID = r.UUID.String()
		if r.TenantID == 0 {
			r.TenantID = 1
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	in := CallRecord{CallerIDNumber: "+15550002000", DestinationNumber: "+15550001000", Direction: CallDirectionInbound}
	add("out", CallRecord{Extension: "101", CallerIDNumber: "+15550001000", DestinationNumber: "+15550002000", Direction: CallDirectionOutbound})
	add("inside", CallRecord{Extension: "102", CallerIDNumber: "102", DestinationNumber: "101"})
	taken := in
	taken.AnsweredBy = "101"
	add("menu", taken)
	missed := add("missed", in)
	add("someone else's", CallRecord{Extension: "102", CallerIDNumber: "+15550001000", DestinationNumber: "+15550002000"})
	other := add("other tenant", CallRecord{TenantID: 2, Extension: "101"})
	add("never reached", in)
	for _, s := range []CallEvent{
		ReachedExtension(1, missed.AlegUUID, "101", "Pat (101)"),
		ReachedExtension(2, other.AlegUUID, "101", "Pat (101)"),
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	names := func(ext string, limit int) (out string) {
		calls, err := ExtensionHistory(db, 1, ext, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range calls {
			out += c.CallerIDName + ","
		}
		return
	}
	if got := names("101", 10); got != "missed,menu,inside,out," {
		t.Errorf("history: %s", got)
	}
	if got := names("101", 2); got != "missed,menu," {
		t.Errorf("limit: %s", got)
	}
	if got := names("", 10); got != "" {
		t.Errorf("no extension: %s", got)
	}
}
