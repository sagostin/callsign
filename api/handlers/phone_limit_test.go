package handlers

import (
	"strconv"
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/esl"
)

// A refused phone gets its own old sign-in cleared, not anyone else's.
func TestPhoneRefused(t *testing.T) {
	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.ExtensionProfile{})
	one := 1
	db.Create(&models.Tenant{ID: 1, Name: "One", Domain: "one.test"})
	db.Create(&models.Extension{ID: 1, TenantID: 1, Extension: "1001", MaxPhones: &one})
	db.Create(&models.Extension{ID: 2, TenantID: 1, Extension: "1002"})

	reg := func(id, user, contact, ip, left string) string {
		return "<registration><call-id>" + id + "</call-id><user>" + user + "@one.test</user><contact>&lt;sip:" + user + "@" + contact +
			"&gt;</contact><status>Registered(UDP)(unknown) exp(x) expsecs(" + left + ")</status><network-ip>" + ip + "</network-ip></registration>"
	}
	table := "<profile><registrations>" + reg("before", "1001", "192.168.1.5:5060;ob", "198.51.100.1", "900") +
		reg("elsewhere", "1001", "192.168.1.5:5060", "198.51.100.2", "900") + reg("neighbour", "1001", "192.168.1.6:5060", "198.51.100.1", "900") +
		reg("ended", "1001", "192.168.1.9:5060", "198.51.100.9", "-500") + reg("unlimited", "1002", "192.168.1.5:5060", "198.51.100.1", "900") +
		"</registrations></profile>"
	var cmds []string
	connected, api := fsConnected, fsAPIFunc
	t.Cleanup(func() { fsConnected, fsAPIFunc = connected, api })
	fsConnected = func(*Handler) bool { return true }
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) {
		if strings.Contains(cmd, "xmlstatus") {
			return table, nil
		}
		cmds = append(cmds, strings.TrimPrefix(cmd, "sofia profile internal flush_inbound_reg "))
		return "+OK", nil
	}
	h := &Handler{DB: db, ESLManager: &esl.Manager{}}
	try := func(result, user string) {
		event := map[string]string{"Auth-Result": result, "To-User": user, "To-Host": "ONE.test", "Network-Ip": "198.51.100.1",
			"Contact": `"" <sip:` + user + `@192.168.1.5:5060;ob>`, "Call-Id": "after"}
		h.PhoneRefused(func(k string) string { return event[k] })
	}
	try("SUCCESS ", "1001")
	try("FORBIDDEN ", "1002")
	try("FORBIDDEN ", "9999")
	eq(t, cmds, nil)
	try("FORBIDDEN ", "1001")
	eq(t, cmds, []string{"before", "ended"})
}

func TestSavingLimits(t *testing.T) {
	withFakeFS(t)
	db := newTestDB(t, append(models.NumberModels(), &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.VoicemailBox{},
		&models.SettingValue{}, &models.ClassOfService{}, &models.ExtensionProfile{}, &models.Location{}, &models.Device{}, &models.DeviceLine{},
		&models.ClientRegistration{}, &models.ModuleState{}, &models.CallHandlingRule{}, &models.HolidayList{}, &models.EmergencyRoute{})...)
	h := &Handler{DB: db}
	app := tenantApp(1)
	app.Post("/profiles", h.CreateExtensionProfile)
	app.Put("/profiles/:id", h.UpdateExtensionProfile)
	app.Post("/profiles/:id/duplicate", h.DuplicateExtensionProfile)
	app.Delete("/profiles/:id", h.DeleteExtensionProfile)
	app.Post("/extensions", h.CreateExtension)
	app.Put("/extensions/:ext", h.UpdateExtension)
	db.Create(&models.Tenant{ID: 1, Name: "A", Domain: "a.test", Enabled: true})
	do := func(method, path, body string, want int) {
		t.Helper()
		if st, b := doJSON(t, app, method, path, body); st != want {
			t.Fatalf("%s %s %s: %d, want %d: %s", method, path, body, st, want, b)
		}
	}
	show := func(calls, phones *int) string {
		s := ""
		for _, n := range []*int{calls, phones} {
			if n == nil {
				s += "- "
			} else {
				s += strconv.Itoa(*n) + " "
			}
		}
		return s
	}
	is := func(id uint, want string) {
		t.Helper()
		var e models.Extension
		db.First(&e, id)
		if got := show(e.MaxCalls, e.MaxPhones); got != want {
			t.Errorf("extension %d: %s, want %s", id, got, want)
		}
	}

	do("POST", "/profiles", `{"name":"Rooms","max_calls":2,"max_phones":1}`, 201)
	do("PUT", "/profiles/1", `{"max_calls":-1}`, 400)
	do("PUT", "/profiles/1", `{"name":"Room"}`, 200)
	do("POST", "/profiles/1/duplicate", ``, 201)
	var copied models.ExtensionProfile
	db.First(&copied, 2)
	if got := show(copied.MaxCalls, copied.MaxPhones); got != "2 1 " {
		t.Errorf("copy: %s", got)
	}
	do("POST", "/extensions", `{"extension":"1001","password":"long-enough-1"}`, 201)
	is(1, "- - ")
	do("POST", "/extensions", `{"extension":"1002","password":"long-enough-1","max_calls":"many"}`, 400)
	do("PUT", "/extensions/1", `{"max_calls":3,"max_phones":0,"profile_id":1}`, 200)
	is(1, "3 0 ")
	do("PUT", "/extensions/1", `{"max_calls":null,"max_phones":1.5}`, 400)
	is(1, "3 0 ")
	do("PUT", "/extensions/1", `{"max_calls":null}`, 200)
	is(1, "- 0 ")
	do("DELETE", "/profiles/1", ``, 200)
	is(1, "2 0 ") // the profile's last word, and its own
}
