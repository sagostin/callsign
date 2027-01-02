package handlers

import (
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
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
	lc.leg = func(string) esl.LegInfo { return nil }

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

// A call to a softphone streams on the caller's leg. The one who answers gets
// the lines with their own phone's Call-ID, and after a transfer the next one
// does instead.
func TestLiveCaptionsFollowTheCall(t *testing.T) {
	db := newTestDB(t, &models.Extension{})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "1001", EffectiveCallerIDName: "Ann"})
	db.Create(&models.Extension{ID: 12, TenantID: 1, Extension: "1002"})
	m := &NotificationManager{clients: map[*NotificationClient]bool{}}
	client := func(ext uint) *NotificationClient {
		c := &NotificationClient{authenticated: true, role: string(models.RoleUser), tenantID: 1, extensionID: ext, send: make(chan NotificationMessage, 8)}
		m.clients[c] = true
		return c
	}
	first, second := client(11), client(12)
	lc := (&Handler{DB: db, NotificationManager: m}).LiveCaptions()
	now := time.Now()
	lc.now = func() time.Time { return now }
	lc.vars = func(_, name string) string {
		return map[string]string{"caller_id_number": "+15125550199", "callee_id_number": "1001", "dialed_user": "1001", "direction": "inbound"}[name]
	}
	legs := map[string]esl.LegInfo{
		"caller": {"Unique-ID": "caller", "Call-Direction": "inbound", "variable_bridge_uuid": "a", "variable_dialed_user": "1001", "variable_sip_call_id": "trunk"},
		"a":      {"Unique-ID": "a", "Call-Direction": "outbound", "variable_dialed_user": "1001", "variable_sip_call_id": "phone-a"},
		"b":      {"Unique-ID": "b", "Call-Direction": "outbound", "variable_dialed_user": "1002", "variable_sip_call_id": "phone-b"},
	}
	lc.leg = func(uuid string) esl.LegInfo { return legs[uuid] }
	line := func() { lc.Segment(1, transcription.LiveSegment{CallUUID: "caller", Text: "hi"}) }
	got := func(c *NotificationClient, want string) {
		t.Helper()
		if want == "" {
			if len(c.send) != 0 {
				t.Fatalf("got a line of a call they aren't on: %+v", <-c.send)
			}
			return
		}
		if len(c.send) == 0 {
			t.Fatal("got nothing")
		}
		if ids := (<-c.send).Data.(map[string]interface{})["sip_calls"].([2]string); ids != [2]string{"", want} {
			t.Fatalf("calls %q, want the other side %s, and nothing of the trunk's", ids, want)
		}
	}
	line()
	got(first, "phone-a")
	got(second, "")
	legs["caller"]["variable_bridge_uuid"] = "b" // transferred
	now = now.Add(partiesFor)
	line()
	got(first, "")
	got(second, "phone-b")
	// Hung up: the last line still goes to who was on it, and the names stay.
	legs = nil
	now = now.Add(partiesFor)
	lc.vars = func(string, string) string { return "" }
	line()
	got(second, "phone-b")
	if s := lc.Speakers(1, "caller"); s != [2]string{"+15125550199", "Ann"} {
		t.Fatalf("speakers %v", s)
	}
}

func TestExtensionOfAUserAccount(t *testing.T) {
	db := newTestDB(t, &models.Extension{}, &models.User{})
	db.Create(&models.Extension{ID: 11, TenantID: 1, Extension: "1001"})
	db.Create(&models.Extension{ID: 21, TenantID: 2, Extension: "1001"})
	db.Create(&models.User{ID: 5, Username: "ann", Extension: "1001"})
	db.Create(&models.User{ID: 6, Username: "bob"})
	h := &Handler{DB: db}
	one, two := uint(1), uint(2)
	for _, c := range []struct {
		claims middleware.Claims
		want   uint
	}{{middleware.Claims{UserID: 5, TenantID: &one}, 11}, {middleware.Claims{UserID: 5, TenantID: &two}, 21},
		{middleware.Claims{UserID: 5}, 0}, {middleware.Claims{UserID: 6, TenantID: &one}, 0}} {
		if got := h.ExtensionOf(&c.claims); got != c.want {
			t.Errorf("%+v: %d, want %d", c.claims, got, c.want)
		}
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
