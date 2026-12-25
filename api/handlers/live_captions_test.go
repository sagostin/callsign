package handlers

import (
	"testing"

	"callsign/models"
	"callsign/services/transcription"
)

func TestLiveCaptionsGoOnlyToThoseWhoMaySeeTheCall(t *testing.T) {
	db := newTestDB(t, &models.Extension{})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "1001"})
	db.Create(&models.Extension{ID: 12, TenantID: 1, Extension: "1002"})
	db.Create(&models.Extension{ID: 21, TenantID: 2, Extension: "1001"}) // another tenant's 1001

	m := &NotificationManager{clients: map[*NotificationClient]bool{}}
	client := func(role models.UserRole, tenant, ext uint) *NotificationClient {
		c := &NotificationClient{authenticated: true, role: string(role), tenantID: tenant, extensionID: ext,
			send: make(chan NotificationMessage, 8)}
		m.clients[c] = true
		return c
	}
	admin := client(models.RoleTenantAdmin, 1, 0)
	sys := client(models.RoleSystemAdmin, 0, 0)
	own := client(models.RoleUser, 1, 11)
	other := client(models.RoleUser, 1, 12)
	otherTenant := client(models.RoleTenantAdmin, 2, 0)
	sameNumberElsewhere := client(models.RoleUser, 2, 21)

	h := &Handler{DB: db, NotificationManager: m}
	lc := h.LiveCaptions()
	vars := map[string]string{"user_name": "1001", "caller_id_name": "Front Desk", "caller_id_number": "1001",
		"callee_id_number": "+15125550199", "direction": "inbound"}
	lc.vars = func(_, name string) string { return vars[name] }

	const call = "7e1a0c55-0000-4000-8000-0000000000c1"
	lc.Segment(1, transcription.LiveSegment{CallUUID: call, Track: 1, Start: 1.2, End: 2.5, Text: "<b>hello</b>"})
	for name, c := range map[string]*NotificationClient{"admin": admin, "system admin": sys, "own user": own} {
		select {
		case msg := <-c.send:
			d := msg.Data.(map[string]interface{})
			if msg.Type != "transcript" || d["speaker"] != "+15125550199" || d["text"] != "<b>hello</b>" || d["call_uuid"] != call {
				t.Fatalf("%s got %+v", name, msg)
			}
		default:
			t.Fatalf("%s got nothing", name)
		}
	}
	for name, c := range map[string]*NotificationClient{"another user": other, "another tenant": otherTenant,
		"the same number in another tenant": sameNumberElsewhere} {
		if len(c.send) != 0 {
			t.Fatalf("%s got the line", name)
		}
	}
	lc.Ended(1, call, nil)
	if msg := <-own.send; msg.Type != "transcript_end" {
		t.Fatalf("end: %+v", msg)
	}
	if len(lc.calls) != 0 {
		t.Fatal("the call is still cached")
	}
}

func TestSpeakerLabels(t *testing.T) {
	cases := []struct {
		vars map[string]string
		want [2]string
	}{
		{map[string]string{"caller_id_name": "Ann", "caller_id_number": "1001", "callee_id_name": "Bob", "direction": "inbound"},
			[2]string{"Ann", "Bob"}},
		// The called leg's own phone is the one called.
		{map[string]string{"caller_id_name": "Ann", "callee_id_number": "1002", "direction": "outbound"},
			[2]string{"1002", "Ann"}},
		// Names that say nothing give way to the numbers, then to roles.
		{map[string]string{"caller_id_name": "Outbound Call", "caller_id_number": "+15125550100", "direction": "inbound"},
			[2]string{"+15125550100", "Called party"}},
		{map[string]string{}, [2]string{"Caller", "Called party"}},
	}
	for _, c := range cases {
		if got := speakerLabels(func(k string) string { return c.vars[k] }); got != c.want {
			t.Errorf("%v: %v, want %v", c.vars, got, c.want)
		}
	}
}
