package models

import (
	"regexp"
	"testing"
)

func TestSpeedDialClean(t *testing.T) {
	g := SpeedDialGroup{Name: " Main ", Prefix: "*0", Entries: SpeedDialEntries{
		{Slot: 12, Label: " Vet ", Destination: "(415) 555-0100"}, {Slot: 1, Destination: "1001"}}}
	if err := g.Clean(); err != nil {
		t.Fatal(err)
	}
	if g.Name != "Main" || g.Entries[0].Slot != 1 || g.Entries[1] != (SpeedDialEntry{Slot: 12, Label: "Vet", Destination: "4155550100"}) {
		t.Fatalf("cleaned: %+v", g)
	}

	one := func(slot int, dest string) SpeedDialEntries {
		return SpeedDialEntries{{Slot: slot, Label: "x", Destination: dest}}
	}
	for name, g := range map[string]SpeedDialGroup{
		"no name":             {Prefix: "*0"},
		"no prefix":           {Name: "x"},
		"9 + 11 is 911":       {Name: "x", Prefix: "9", Entries: one(11, "1001")},
		"bad prefix":          {Name: "x", Prefix: "*0(", Entries: one(1, "1001")},
		"slot too high":       {Name: "x", Prefix: "*0", Entries: one(1000, "1001")},
		"negative slot":       {Name: "x", Prefix: "*0", Entries: one(-1, "1001")},
		"no number":           {Name: "x", Prefix: "*0", Entries: one(1, "")},
		"calls itself":        {Name: "x", Prefix: "*0", Entries: one(1, "*01")},
		"another dialplan":    {Name: "x", Prefix: "*0", Entries: one(1, "1001 XML other.test")},
		"the same code twice": {Name: "x", Prefix: "*0", Entries: append(one(1, "1001"), one(1, "1002")...)},
	} {
		if g.Clean() == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

func TestSpeedDialFor(t *testing.T) {
	db := numbersDB(t)
	mustCreate(t, db, &FeatureCode{TenantID: tid(1), Code: "*0", CodeRegex: `^\*0(\d)$`, Name: "Speed Dial", Action: FCActionSpeedDial, Enabled: true})
	mustCreate(t, db, &SpeedDialGroup{TenantID: 1, Name: "Main", Prefix: "*0", Enabled: true, Entries: SpeedDialEntries{
		{Slot: 1, Destination: "1001"}, {Slot: 12, Destination: "1002"},
		{Slot: 13, Destination: "1001 XML other.test"}}}) // saved before numbers were checked
	mustCreate(t, db, &SpeedDialGroup{TenantID: 1, Name: "Vendors", Prefix: "#7", Enabled: true, Entries: SpeedDialEntries{{Slot: 100, Destination: "+14155550100"}}})
	mustCreate(t, db, &SpeedDialGroup{TenantID: 2, Name: "Theirs", Prefix: "#8", Enabled: true, Entries: SpeedDialEntries{{Slot: 1, Destination: "2001"}}})

	want := map[string]string{"*01": "1001", "*012": "1002", "#7100": "+14155550100",
		"*02": "", "*013": "", "*0": "", "*0120": "", "#710": "", "#81": ""}
	check := func() {
		t.Helper()
		for dialled, dest := range want {
			got := ""
			if _, e := SpeedDialFor(db, 1, dialled); e != nil {
				got = e.Destination
			}
			if got != dest {
				t.Errorf("%s calls %q, want %q", dialled, got, dest)
			}
			// The dialplan must agree with the lookup.
			matched := false
			for _, g := range ActiveSpeedDials(db, 1) {
				matched = matched || regexp.MustCompile(g.DialplanExpression()).MatchString(dialled)
			}
			if matched != (dest != "") {
				t.Errorf("%s: in the dialplan %v", dialled, matched)
			}
		}
	}
	check()

	// Turning off the *0 code turns off its list, not the others.
	db.Model(&FeatureCode{}).Where("code = ?", "*0").UpdateColumn("enabled", false)
	want["*01"], want["*012"] = "", ""
	check()
	// And so does turning off a list.
	db.Model(&SpeedDialGroup{}).Where("prefix = ?", "#7").Update("enabled", false)
	want["#7100"] = ""
	check()
}
