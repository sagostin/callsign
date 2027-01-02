package models

import (
	"bytes"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// The shared contacts as desk phones load them. Each maker has a file format
// of its own; the files sit next to the phones' settings files, behind the
// tenant's provisioning secret.

// PhonebookFormat is one maker's phonebook file.
type PhonebookFormat struct {
	Maker string
	File  string
	Max   int // contacts the phones are sent; the makers' own limits where they give one
	write func(list []PhonebookEntry) []byte
}

// PhonebookEntry is a contact on a phone.
type PhonebookEntry struct {
	First, Last, Company string
	Numbers              []PhonebookNumber
}

// PhonebookNumber is a number as a phone dials it.
type PhonebookNumber struct{ Kind, Number string } // work, mobile, other

// Name is the contact in one line.
func (e PhonebookEntry) Name() string { return strings.TrimSpace(e.First + " " + e.Last) }

const (
	maxPolycomContacts = 500
	maxSnomContacts    = 1000
)

// PhonebookFormats are the files there are. The last two have the names those
// phones look for.
var PhonebookFormats = []PhonebookFormat{
	{"yealink", "phonebook-yealink.xml", 5000, yealinkPhonebook},
	{"grandstream", "phonebook.xml", 2000, grandstreamPhonebook},
	{"polycom", "000000000000-directory.xml", maxPolycomContacts, polycomPhonebook},
}

// PhonebookFile finds a format by the file name a phone asked for.
func PhonebookFile(name string) *PhonebookFormat {
	for i := range PhonebookFormats {
		if strings.EqualFold(PhonebookFormats[i].File, name) {
			return &PhonebookFormats[i]
		}
	}
	return nil
}

// dialable is a contact's number without what a phone wouldn't dial.
func dialable(s string) string {
	s = contactPhone(s)
	out := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r == '*' || r == '#' {
			return r
		}
		return -1
	}, s)
	if strings.HasPrefix(s, "+") && out != "" {
		return "+" + out
	}
	return out
}

// Phonebook is the tenant's contacts with a number, by name, and no more
// than max of them.
func Phonebook(db *gorm.DB, tenantID uint, max int) ([]PhonebookEntry, error) {
	var list []Contact
	if err := db.Select("id", "first_name", "last_name", "display_name", "company", "phone", "phone_alt", "mobile_phone").
		Where(liveContacts, tenantID).Find(&list).Error; err != nil {
		return nil, err
	}
	out := []PhonebookEntry{}
	for i := range list {
		c := &list[i]
		e := PhonebookEntry{First: plainName(strings.TrimSpace(c.FirstName)), Last: plainName(strings.TrimSpace(c.LastName)), Company: plainName(c.Company)}
		if name := strings.TrimSpace(c.DisplayName); name != "" && name != strings.TrimSpace(c.FirstName+" "+c.LastName) || e.Name() == "" {
			e.First, e.Last = plainName(cmp.Or(c.Label(), dialable(c.Phone))), ""
		}
		for _, n := range []PhonebookNumber{{"work", c.Phone}, {"mobile", c.MobilePhone}, {"other", c.PhoneAlt}} {
			n.Number = dialable(n.Number)
			if n.Number != "" && !slices.ContainsFunc(e.Numbers, func(x PhonebookNumber) bool { return x.Number == n.Number }) {
				e.Numbers = append(e.Numbers, n)
			}
		}
		if len(e.Numbers) > 0 && e.Name() != "" {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b PhonebookEntry) int {
		return cmp.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})
	if len(out) > max {
		out = out[:max]
	}
	return out, nil
}

// Write gives the file with the contacts in it.
func (f *PhonebookFormat) Write(list []PhonebookEntry) []byte { return f.write(list) }

// xmlText escapes text for a file.
func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

const xmlHead = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

func yealinkPhonebook(list []PhonebookEntry) []byte {
	var b bytes.Buffer
	b.WriteString(xmlHead + "<YealinkIPPhoneBook>\n  <Title>Contacts</Title>\n  <Menu Name=\"Contacts\">\n")
	for _, e := range list {
		fmt.Fprintf(&b, `    <Unit Name="%s"`, xmlText(e.Name()))
		for i := range 3 {
			n := ""
			if i < len(e.Numbers) {
				n = e.Numbers[i].Number
			}
			fmt.Fprintf(&b, ` Phone%d="%s"`, i+1, xmlText(n))
		}
		b.WriteString(" default_photo=\"Resource:\"/>\n")
	}
	b.WriteString("  </Menu>\n</YealinkIPPhoneBook>\n")
	return b.Bytes()
}

func grandstreamPhonebook(list []PhonebookEntry) []byte {
	kinds := map[string]string{"work": "Work", "mobile": "Mobile", "other": "Home"}
	var b bytes.Buffer
	b.WriteString(xmlHead + "<AddressBook>\n  <version>1</version>\n")
	for _, e := range list {
		fmt.Fprintf(&b, "  <Contact>\n    <FirstName>%s</FirstName>\n    <LastName>%s</LastName>\n", xmlText(e.First), xmlText(e.Last))
		for _, n := range e.Numbers {
			fmt.Fprintf(&b, "    <Phone type=\"%s\"><phonenumber>%s</phonenumber><accountindex>0</accountindex></Phone>\n", kinds[n.Kind], xmlText(n.Number))
		}
		if e.Company != "" {
			fmt.Fprintf(&b, "    <Company>%s</Company>\n", xmlText(e.Company))
		}
		b.WriteString("  </Contact>\n")
	}
	b.WriteString("</AddressBook>\n")
	return b.Bytes()
}

// A Polycom entry has one number, so a contact with two is there twice.
func polycomPhonebook(list []PhonebookEntry) []byte {
	var b bytes.Buffer
	b.WriteString(xmlHead + "<directory>\n  <item_list>\n")
	left := maxPolycomContacts
	for _, e := range list {
		for i, n := range e.Numbers {
			if left == 0 {
				break
			}
			left--
			first, last := e.First, e.Last
			if i > 0 {
				if last == "" {
					first += " (" + n.Kind + ")"
				} else {
					last += " (" + n.Kind + ")"
				}
			}
			fmt.Fprintf(&b, "    <item><ln>%s</ln><fn>%s</fn><ct>%s</ct></item>\n", xmlText(last), xmlText(first), xmlText(n.Number))
		}
	}
	b.WriteString("  </item_list>\n</directory>\n")
	return b.Bytes()
}

// SetPhonebook points the phone at the shared contacts, if the tenant has
// them on its phones. base and settingsDir are SetPhoneURLs'. A device
// profile with phonebook settings of its own keeps them.
func (p *ProvisioningVariables) SetPhonebook(db *gorm.DB, d *Device, t *DeviceTemplate, tenant *Tenant, base, settingsDir string) error {
	if !tenant.PhonebookOnPhones {
		return nil
	}
	own := map[string]interface{}{}
	if d.Profile != nil && d.Profile.ConfigOverrides != "" {
		_ = json.Unmarshal([]byte(d.Profile.ConfigOverrides), &own)
	}
	for k := range own {
		if strings.Contains(k, "phonebook") {
			return nil
		}
	}
	text := t.ConfigTemplate
	set := func(name, value string) {
		p.phonebook = append(p.phonebook, ConfigAddition{Name: name, Value: value, From: "contacts"})
	}
	switch {
	case strings.Contains(text, "features.remote_phonebook.enable"):
		set("features.remote_phonebook.enable", "1")
		set("remote_phonebook.data.1.name", "Contacts")
		set("remote_phonebook.data.1.url", base+settingsDir+"phonebook-yealink.xml")
		for _, n := range []string{"2", "3"} {
			// What the template puts here is a page CallSign doesn't have.
			if strings.Contains(text, "remote_phonebook.data."+n+".url") && p.Settings["yealink_remote_phonebook_"+n+"_url"] == "" {
				set("remote_phonebook.data."+n+".name", "")
				set("remote_phonebook.data."+n+".url", "")
			}
		}
	case strings.Contains(text, "<P331>"):
		scheme, rest, _ := strings.Cut(base, "://")
		set("P330", map[bool]string{true: "1", false: "3"}[scheme == "http"])
		set("P331", strings.TrimSuffix(rest+settingsDir, "/"))
		set("P332", "720")
		set("P333", "0") // what was typed on the phone stays
	case strings.Contains(text, "$.Contacts"):
		list, err := Phonebook(db, tenant.ID, maxSnomContacts)
		if err != nil {
			return err
		}
		for i, e := range list {
			c := ContactVariables{ID: fmt.Sprint(i), Category: "contacts", GivenName: xmlText(e.First), FamilyName: xmlText(e.Last), Organization: xmlText(e.Company), PhoneNumber: xmlText(e.Numbers[0].Number)}
			for _, n := range e.Numbers {
				c.Numbers = append(c.Numbers, ContactNumber{PhoneNumber: xmlText(n.Number)})
			}
			p.Contacts = append(p.Contacts, c)
		}
	}
	return nil
}
