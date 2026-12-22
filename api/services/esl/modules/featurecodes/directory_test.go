package featurecodes

import (
	"callsign/models"
	"testing"
)

func TestKeypadDigits(t *testing.T) {
	for in, want := range map[string]string{"Smith": "76484", "O'Neil": "66345", "Zoë 2": "962", "": ""} {
		if got := keypadDigits(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestDirectorySearch(t *testing.T) {
	exts := []models.Extension{
		{Extension: "1001", Enabled: true, DirectoryVisible: true, DirectoryFirstName: "Jane", DirectoryLastName: "Smith", DirectoryExtenVisible: true},
		{Extension: "1002", Enabled: true, DirectoryVisible: true, EffectiveCallerIDName: "Sam Jones Jr"},
		{Extension: "1003", Enabled: true, DirectoryVisible: false, DirectoryFirstName: "Hidden", DirectoryLastName: "Person"},
		{Extension: "1004", Enabled: false, DirectoryVisible: true, DirectoryFirstName: "Off", DirectoryLastName: "Line"},
		{Extension: "1005", Enabled: true, DirectoryVisible: true, DirectoryFirstName: "Extension", DirectoryLastName: "1005"},
		{Extension: "1006", Enabled: true, DirectoryVisible: true, DirectoryFirstName: "Janet", DirectoryLastName: "Adams"},
	}
	entries := directoryEntries(exts)
	if len(entries) != 3 {
		t.Fatalf("entries: got %+v", entries)
	}
	if e := entries[1]; e.First != "Sam" || e.Last != "Jones Jr" {
		t.Errorf("caller ID name split: got %+v", e)
	}
	names := func(es []dirEntry) (out []string) {
		for _, e := range es {
			out = append(out, e.Ext)
		}
		return
	}
	for _, c := range []struct {
		digits, by string
		want       []string
	}{
		{"526", "either", []string{"1006", "1001"}}, // Janet Adams, Jane Smith: by last name
		{"526", "first", []string{"1006", "1001"}},
		{"526", "last", nil},
		{"566", "either", []string{"1002"}}, // Jones
		{"726", "first", []string{"1002"}},  // Sam
		{"764", "last", []string{"1001"}},   // Smith
		{"999", "either", nil},
	} {
		got := names(searchDirectory(entries, c.digits, c.by))
		if len(got) != len(c.want) {
			t.Errorf("%s by %s: got %v, want %v", c.digits, c.by, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s by %s: got %v, want %v", c.digits, c.by, got, c.want)
			}
		}
	}
}
