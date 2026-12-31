package models

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

type endpointsFixture struct {
	db               *gorm.DB
	tenant           Tenant
	ext1, ext2       Extension
	reception, spare Device
}

func newEndpointsFixture(t *testing.T, name string) *endpointsFixture {
	t.Helper()
	db := modulesDB(t, name)
	if err := db.AutoMigrate(&User{}, &Extension{}, &Device{}, &DeviceLine{}, &ClientRegistration{}); err != nil {
		t.Fatal(err)
	}
	f := &endpointsFixture{db: db}
	f.tenant = Tenant{Name: "A", Domain: "a.test"}
	db.Create(&f.tenant)
	other := Tenant{Name: "B", Domain: "b.test"}
	db.Create(&other)
	f.ext1 = Extension{TenantID: f.tenant.ID, Extension: "1001", Domain: "a.test", Password: "x", Enabled: true}
	f.ext2 = Extension{TenantID: f.tenant.ID, Extension: "1002", Domain: "a.test", Password: "x", Enabled: true}
	db.Create(&f.ext1)
	db.Create(&f.ext2)

	// Reception phone: a line for each extension, plus a BLF key for 1002.
	f.reception = Device{TenantID: f.tenant.ID, MAC: "001565000001", Name: "Reception", Enabled: true}
	db.Create(&f.reception)
	db.Create(&DeviceLine{DeviceID: f.reception.ID, LineNumber: 1, ExtensionID: &f.ext1.ID, LineType: "line", Enabled: true})
	db.Create(&DeviceLine{DeviceID: f.reception.ID, LineNumber: 2, ExtensionID: &f.ext2.ID, LineType: "line", Enabled: true})
	db.Create(&DeviceLine{DeviceID: f.reception.ID, LineNumber: 3, ExtensionID: &f.ext2.ID, LineType: "blf", Enabled: true})
	// A spare phone with no lines.
	f.spare = Device{TenantID: f.tenant.ID, MAC: "001565000002", Name: "Spare", Enabled: true}
	db.Create(&f.spare)
	// Another tenant's device never rings our extension, even with a line for it.
	foreign := Device{TenantID: other.ID, MAC: "001565000003", Name: "Foreign", Enabled: true}
	db.Create(&foreign)
	db.Create(&DeviceLine{DeviceID: foreign.ID, LineNumber: 1, ExtensionID: &f.ext1.ID, LineType: "line", Enabled: true})

	db.Create(&ClientRegistration{TenantID: f.tenant.ID, ExtensionID: &f.ext1.ID, EndpointType: EndpointTypeWebClient,
		RegistrationUser: "web_1001_aa", DeviceLabel: "Chrome", Enabled: true})
	db.Create(&ClientRegistration{TenantID: f.tenant.ID, ExtensionID: &f.ext1.ID, EndpointType: EndpointTypeMobileApp,
		RegistrationUser: "app_1001_bb", DeviceLabel: "iPhone", Enabled: true})
	return f
}

func regUsers(es []Endpoint) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.RegistrationUser)
	}
	return out
}

func TestExtensionEndpoints(t *testing.T) {
	f := newEndpointsFixture(t, "endpoints")

	got, err := ExtensionEndpoints(f.db, &f.ext1)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"d_001565000001", "web_1001_aa", "app_1001_bb"}
	if !reflect.DeepEqual(regUsers(got), want) {
		t.Fatalf("1001 endpoints = %v, want %v", regUsers(got), want)
	}
	if got[2].Kind != EndpointKindMobile || got[1].Kind != EndpointKindSoftphone || got[0].Kind != EndpointKindDesk {
		t.Fatalf("kinds wrong: %+v", got)
	}

	// The shared reception phone rings for 1002 too; its BLF key doesn't add a second entry.
	got2, _ := ExtensionEndpoints(f.db, &f.ext2)
	if !reflect.DeepEqual(regUsers(got2), []string{"d_001565000001"}) {
		t.Fatalf("1002 endpoints = %v", regUsers(got2))
	}

	// Softphone off for the extension: apps drop out, desk phones stay.
	f.ext1.SoftphoneEnabled = boolp(false)
	got, _ = ExtensionEndpoints(f.db, &f.ext1)
	if !reflect.DeepEqual(regUsers(got), []string{"d_001565000001"}) {
		t.Fatalf("with softphone off = %v", regUsers(got))
	}

	// Softphone module off for the tenant: same.
	f.ext1.SoftphoneEnabled = nil
	if err := SetTenantModule(f.db, f.tenant.ID, ModuleSoftphone, boolp(false)); err != nil {
		t.Fatal(err)
	}
	if SoftphoneAllowed(f.db, &f.ext1) {
		t.Fatal("module off should block softphones")
	}
	got, _ = ExtensionEndpoints(f.db, &f.ext1)
	if len(got) != 1 {
		t.Fatalf("with module off = %v", regUsers(got))
	}
}

func TestExtensionDialString(t *testing.T) {
	ds := ExtensionDialString("1001", "a.test", []Endpoint{
		{RegistrationUser: "d_aa"}, {RegistrationUser: "web_1001_x"}, {RegistrationUser: "d_aa"}, {RegistrationUser: "1001"},
	})
	want := "{presence_id=1001@a.test}${sofia_contact(1001@a.test)},${sofia_contact(d_aa@a.test)},${sofia_contact(web_1001_x@a.test)}"
	if ds != want {
		t.Fatalf("dial string\n got %s\nwant %s", ds, want)
	}
	if !strings.HasPrefix(ExtensionDialString("1001", "a.test", nil), "{presence_id=1001@a.test}${sofia_contact(1001@a.test)}") {
		t.Fatal("no endpoints should still ring the extension")
	}
}

func TestDevicePrimaryExtension(t *testing.T) {
	f := newEndpointsFixture(t, "primary")
	ext, err := DevicePrimaryExtension(f.db, &f.reception)
	if err != nil || ext.Extension != "1001" {
		t.Fatalf("reception primary = %v, %v; want 1001 (line 1)", ext, err)
	}
	if _, err := DevicePrimaryExtension(f.db, &f.spare); err == nil {
		t.Fatal("a spare device with no lines and no owner has no extension")
	}
	// Owned spare falls back to the owner's extension.
	u := User{TenantID: &f.tenant.ID, Username: "pat", Email: "pat@a.test"}
	f.db.Create(&u)
	f.db.Model(&f.ext2).Update("user_id", u.ID)
	f.spare.UserID = &u.ID
	ext, err = DevicePrimaryExtension(f.db, &f.spare)
	if err != nil || ext.Extension != "1002" {
		t.Fatalf("owned spare = %v, %v; want 1002", ext, err)
	}
}

// A closed app rings through a leg of its own, for as long as its sign-in
// lasts.
func TestWakeLegs(t *testing.T) {
	db := modulesDB(t, "wakes")
	if err := db.AutoMigrate(&User{}, &Extension{}, &Device{}, &DeviceLine{}, &ClientRegistration{}, &PushSubscription{}, &AuthSession{}); err != nil {
		t.Fatal(err)
	}
	ext := &Extension{TenantID: 1, Extension: "1001", Enabled: true}
	db.Create(ext)
	reg := &ClientRegistration{TenantID: 1, ExtensionID: &ext.ID, EndpointType: EndpointTypeWebClient, RegistrationUser: "web_1001_a", Enabled: true}
	db.Create(reg)
	now := time.Now().UTC()
	ses := &AuthSession{Key: "k", ExpiresAt: now.Add(time.Hour), IdleUntil: now.Add(time.Hour)}
	db.Create(ses)
	sub := &PushSubscription{TenantID: 1, ExtensionID: ext.ID, ClientRegistrationID: reg.ID, SessionKey: "k", Endpoint: "x", P256dh: "x", Auth: "x"}
	db.Create(sub)
	const leg = ",[callsign_app=wake,callsign_wake=1,process_cdr=false]loopback/socket:127.0.0.1:9001 async full/default/inline"

	eps, err := ExtensionEndpoints(db, ext)
	if err != nil {
		t.Fatal(err)
	}
	if ds := ExtensionDialString("1001", "a.test", eps); !strings.HasSuffix(ds, "${sofia_contact(web_1001_a@a.test)}"+leg) {
		t.Errorf("dial string: %s", ds)
	}
	if _, wakes := DeviceUsers(db, ext, []string{DeviceSoftphone}); len(wakes) != 1 {
		t.Errorf("ringing softphones: %v", wakes)
	}
	if _, wakes := DeviceUsers(db, ext, []string{DeviceDesk}); len(wakes) != 0 {
		t.Errorf("ringing desk phones only: %v", wakes)
	}
	if s, r, e := LivePushSubscription(db, sub.ID); s == nil || r.ID != reg.ID || e.ID != ext.ID {
		t.Error("the subscription isn't found")
	}
	db.Model(ses).Update("revoked_at", now)
	eps, _ = ExtensionEndpoints(db, ext)
	if s, _, _ := LivePushSubscription(db, sub.ID); s != nil || len(WakeLegs(eps)) != 0 {
		t.Error("it still rings after signing out")
	}
}
