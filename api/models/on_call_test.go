package models

import (
	"testing"
	"time"
)

func TestOnCallOrder(t *testing.T) {
	l := OnCallList{Contacts: []OnCallContact{{Name: "A"}, {Name: "B"}, {Name: "C"}}, RotateFrom: "2026-03-02", RotateHour: 8}
	zone, _ := time.LoadLocation("America/Chicago")
	at := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, zone) }
	for _, c := range []struct {
		rotate string
		at     time.Time
		want   string
	}{
		{"", at(20, 12), "ABC"},
		{"daily", at(2, 8), "ABC"},
		{"daily", at(3, 7), "ABC"}, // before the handover
		{"daily", at(3, 8), "BCA"},
		{"daily", at(5, 12), "ABC"},
		{"weekly", at(8, 23), "ABC"}, // the clocks changed that day
		{"weekly", at(9, 7), "ABC"},
		{"weekly", at(9, 8), "BCA"},
		{"weekly", at(16, 9), "CAB"},
		{"weekly", at(2, 7), "CAB"}, // before it starts, counted back
		{"daily", at(1, 9), "CAB"},
	} {
		l.Rotate = c.rotate
		got := ""
		for _, p := range l.Order(c.at) {
			got += p.Name
		}
		if got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.rotate, c.at, got, c.want)
		}
	}
}
