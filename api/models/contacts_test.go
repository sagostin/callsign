package models

import (
	"strings"
	"testing"
)

func TestContactNames(t *testing.T) {
	db := seedTestDB(t)
	if err := db.AutoMigrate(&Tenant{}, &Contact{}, &PersonalContact{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Tenant{ID: 71, Name: "One", Domain: "one.test"})
	for _, c := range []Contact{
		{TenantID: 71, FirstName: "Ana", LastName: "Lopez", Phone: "(604) 555-0101", MobilePhone: "+44 20 7946 0000"},
		{TenantID: 71, FirstName: "Bo", Company: "Acme", Phone: "604-555-0102"},
		{TenantID: 71, FirstName: "Cy", Company: "acme", Phone: "+16045550102"},
		{TenantID: 71, FirstName: "Di", Phone: "6045550103"},
		{TenantID: 71, FirstName: "Ed", Phone: "6045550103"},
		{TenantID: 71, FirstName: "Gone", Phone: "6045550104", Status: "archived"},
		{TenantID: 72, FirstName: "Theirs", Phone: "6045550105"},
	} {
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	ext := &Extension{ID: 5, TenantID: 71}
	db.Create(&PersonalContact{TenantID: 71, ExtensionID: 5, Name: "Mum", Phone: "6045550101"})
	shared, err := ContactNames(db, 71, nil)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := ContactNames(db, 71, ext)
	if err != nil {
		t.Fatal(err)
	}
	for number, want := range map[string]string{
		"+16045550101": "Ana Lopez", "6045550101": "Ana Lopez", "16045550101": "Ana Lopez", "+442079460000": "Ana Lopez",
		"+16045550102": "Acme", "+16045550103": "Di", "+16045550104": "", "+16045550105": "", "anonymous": "", "": "", "5550101": "",
	} {
		one, err := ContactName(db, 71, nil, number)
		if err != nil {
			t.Fatal(err)
		}
		if one != want || shared(number) != want {
			t.Errorf("%q is %q and %q in a list, want %q", number, one, shared(number), want)
		}
	}
	one, _ := ContactName(db, 71, ext, "+16045550101")
	if one != "Mum" || mine("6045550101") != "Mum" || mine("+16045550103") != "Di" {
		t.Errorf("their own contact comes first: %q %q", one, mine("6045550101"))
	}
}

// Each maker's phone is pointed at the contacts in its own way, and a
// profile with a phonebook of its own keeps it.
func TestPhonebookSettings(t *testing.T) {
	db := seedTestDB(t)
	if err := db.AutoMigrate(&Contact{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&Contact{TenantID: 81, FirstName: "Ana", LastName: "O'Neil & Co", Phone: "+1 604 555 0101"})
	tenant := &Tenant{ID: 81, Domain: "a.test", PhonebookOnPhones: true}
	render := func(key string, d *Device) string {
		tmpl := seedText(t, key)
		d.Manufacturer = tmpl.Manufacturer
		vars := BuildProvisioningVariables(d, tmpl, tenant, d.CreatedAt)
		vars.SetPhoneURLs(d, tmpl, "https://pbx.test", "/p/", nil)
		if err := vars.SetPhonebook(db, d, tmpl, tenant, "https://pbx.test", "/p/"); err != nil {
			t.Fatal(err)
		}
		out, _, err := RenderDevice(d, tmpl, vars)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for key, want := range map[string][]string{
		"fusionpbx/yealink/t46u":        {"https://pbx.test/p/phonebook-yealink.xml"},
		"fusionpbx/yealink/t31g":        {"https://pbx.test/p/phonebook-yealink.xml"},
		"fusionpbx/grandstream/gxp21xx": {"<P330>3</P330>", "<P331>pbx.test/p</P331>", "<P332>720</P332>", "<P333>0</P333>"},
		"fusionpbx/grandstream/gxp2100": {"<P330>3</P330>", "<P331>pbx.test/p</P331>"},
		"fusionpbx/snom/7xx":            {"O&#39;Neil &amp; Co</name>", "<number>+16045550101</number>"},
		"fusionpbx/snom/D785":           {"<last_name>O&#39;Neil &amp; Co</last_name>"},
	} {
		out := render(key, &Device{MAC: "001565000001"})
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s has no %s", key, w)
			}
		}
	}
	own := render("fusionpbx/yealink/t46u", &Device{MAC: "001565000001", Profile: &DeviceProfile{ConfigOverrides: `{"yealink_remote_phonebook_1_url":"https://crm.test/book.xml","yealink_remote_phonebook_enable":"1"}`}})
	if !strings.Contains(own, "https://crm.test/book.xml") || strings.Contains(own, "phonebook-yealink") {
		t.Error("the profile's own phonebook was replaced")
	}
}
