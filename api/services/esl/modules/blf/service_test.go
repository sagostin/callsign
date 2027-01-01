package blf

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl/esltest"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

// A phone that subscribes to a lamp is told at once whether it is lit.
func TestLampsWhenAPhoneAsks(t *testing.T) {
	db := esltest.DB(t, &models.CallFlow{}, &models.ParkSlot{}, &models.CallHandlingRule{})
	box := &models.VoicemailBox{TenantID: 1, Extension: "1001", Enabled: true}
	esltest.Create(t, db, box, &models.VoicemailBox{TenantID: 1, Extension: "1002", Enabled: true},
		&models.CallFlow{TenantID: 1, Name: "Night", Extension: "702", FeatureCode: "*30", CurrentState: 1},
		&models.ParkSlot{TenantID: 1, SlotNumber: 1, IsOccupied: true},
		// Another tenant with the same numbers, and nothing lit.
		&models.Tenant{Name: "B", Domain: "b.test", Enabled: true}, &models.Extension{TenantID: 2, Extension: "1001", Enabled: true},
		&models.VoicemailBox{TenantID: 2, Extension: "1001", Enabled: true})
	esltest.Create(t, db, &models.VoicemailMessage{BoxID: box.ID, TenantID: 1, IsNew: true})
	db.Model(&models.Extension{}).Where("id = 1").Updates(map[string]interface{}{"do_not_disturb": true,
		"forward_all_enabled": true, "forward_all_destination": "1002"})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	conns := make(chan *eventsocket.Connection, 1)
	done := make(chan struct{})
	defer close(done)
	go eventsocket.ListenAndServe(addr, func(c *eventsocket.Connection) { conns <- c; <-done })
	var freeswitch net.Conn
	for i := 0; i < 400; i++ {
		if freeswitch, err = net.Dial("tcp", addr); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer freeswitch.Close()
	sent := make(chan string, 1)
	go func() {
		r := bufio.NewReader(freeswitch)
		for lines := []string{}; ; {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			} else if len(lines) > 0 {
				sent <- strings.Join(lines, "\n")
				lines = nil
				fmt.Fprint(freeswitch, "Content-Type: command/reply\nReply-Text: +OK\n\n")
			}
		}
	}()
	conn := <-conns
	svc := New(db)
	ask := func(proto, to string) string {
		t.Helper()
		if err := svc.HandlePresenceProbe(conn, &eventsocket.Event{Header: eventsocket.EventHeader{"Proto": proto, "To": to}}); err != nil {
			t.Errorf("%s %s: %v", proto, to, err)
		}
		select {
		case m := <-sent:
			if !strings.Contains(m, "from: "+to) {
				t.Errorf("%s: answered for another lamp: %s", to, m)
			}
			if strings.Contains(m, "answer-state: confirmed") {
				return "lit"
			}
			return "dark"
		default:
			return ""
		}
	}
	for _, c := range []struct{ proto, to, want string }{
		{"dnd", "dnd+1001@a.test", "lit"}, {"dnd", "dnd+1002@a.test", "dark"}, {"dnd", "dnd+1001@b.test", "dark"},
		{"forward", "forward+1001@a.test", "lit"}, {"forward", "forward+1001/1002@a.test", "lit"},
		{"forward", "forward+1001/1003@a.test", "dark"}, {"forward", "forward+1002@a.test", "dark"},
		{"voicemail", "voicemail+1001@a.test", "lit"}, {"voicemail", "voicemail+1002@a.test", "dark"}, {"voicemail", "voicemail+1001@b.test", "dark"},
		{"flow", "flow+702@a.test", "lit"}, {"flow", "flow+*30@a.test", "lit"}, {"flow", "flow+702@b.test", ""},
		{"park", "park+*5701@a.test", "lit"}, {"park", "park+*5702@a.test", "dark"},
		{"sip", "1001@a.test", ""},        // FreeSWITCH answers for calls itself
		{"dnd", "dnd+1999@a.test", ""},    // no such extension
		{"dnd", "dnd+1001@a.test\nx", ""}, // not an address
	} {
		if got := ask(c.proto, c.to); got != c.want {
			t.Errorf("%s: %q, want %q", c.to, got, c.want)
		}
	}
}
