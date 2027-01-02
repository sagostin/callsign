package models

import (
	"cmp"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// The tenant's shared contacts: what may be in one, and whose number a
// number is.

var contactNumberChars = regexp.MustCompile(`^\+?[0-9*#()\-./ ]{1,40}(?i:\s*(x|ext\.?)\s*[0-9]{1,10})?$`)

// ValidContactNumber reports whether s reads as a phone number, however it's
// spaced, with or without an extension after it (x12).
func ValidContactNumber(s string) bool {
	return contactNumberChars.MatchString(s) && nonDigits.ReplaceAllString(contactPhone(s), "") != ""
}

// ValidContactEmail reports whether s is one email address.
func ValidContactEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

// Label is what the contact is called: the name, or the company for one with
// no person. "" has neither.
func (c *Contact) Label() string {
	return cmp.Or(strings.TrimSpace(c.DisplayName), strings.TrimSpace(c.FirstName+" "+c.LastName), strings.TrimSpace(c.Company))
}

// Numbers are the contact's numbers: phone, mobile, other.
func (c *Contact) Numbers() []string { return []string{c.Phone, c.MobilePhone, c.PhoneAlt} }

// Check tidies what was typed for a contact and says what is wrong with it,
// if anything.
func (c *Contact) Check() string {
	for _, f := range []*string{&c.FirstName, &c.LastName, &c.DisplayName, &c.Company, &c.Title, &c.Email, &c.Phone, &c.PhoneAlt, &c.MobilePhone, &c.Notes} {
		*f = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(*f, "\x00", ""), ""))
	}
	for _, s := range []string{c.FirstName, c.LastName, c.DisplayName, c.Company, c.Title} {
		if len([]rune(s)) > 128 {
			return "A name can have up to 128 characters"
		}
	}
	if len(c.Email) > 255 {
		return "That email address is too long"
	}
	if len([]rune(c.Notes)) > 2000 {
		return "Notes can have up to 2,000 characters"
	}
	if c.Label() == "" {
		return "Add a name or a company"
	}
	if c.Phone == "" && c.MobilePhone == "" && c.PhoneAlt == "" && c.Email == "" {
		return "Add a phone number or an email address"
	}
	for _, n := range c.Numbers() {
		if n != "" && !ValidContactNumber(n) {
			return "A phone number can only have digits, +, *, #, spaces, dashes, dots and brackets, and an extension such as x12"
		}
	}
	if c.Email != "" && !ValidContactEmail(c.Email) {
		return "That email address doesn't look right"
	}
	return ""
}

// ContactNumberKey is a contact's number in one form, to compare: E.164 in
// the tenant's country. "" has no digits.
func ContactNumberKey(country Country, phone string) string {
	return country.Number(contactPhone(phone))
}

// contactForms are the ways a caller's number may have been written down.
func contactForms(country Country, caller string) []string {
	digits := nonDigits.ReplaceAllString(caller, "")
	if digits == "" {
		return nil
	}
	forms := callerReadings(caller, country)
	if !strings.HasPrefix(caller, "+") {
		forms = append(slices.Clone(forms), digits)
	}
	return forms
}

func sameContactNumber(country Country, forms []string, phone string) bool {
	phone = contactPhone(phone)
	d := nonDigits.ReplaceAllString(phone, "")
	return d != "" && (slices.Contains(forms, country.Number(phone)) || slices.Contains(forms, d))
}

const liveContacts = "tenant_id = ? AND COALESCE(status, '') <> 'archived'"

// findContacts lists the contacts with the number: the tenant's shared ones
// and the extension's own, oldest first. whose narrows it to one kind.
// Numbers are compared in international format, however they were typed.
func findContacts(db *gorm.DB, tenantID uint, ext *Extension, whose, number string) (shared []Contact, own []PersonalContact, err error) {
	country := TenantCountry(db, tenantID)
	forms := contactForms(country, number)
	if len(forms) == 0 {
		return nil, nil, nil
	}
	// The database finds numbers with the same end; the rest is looked at here.
	digits := nonDigits.ReplaceAllString(number, "")
	end := "%" + digits[max(0, len(digits)-7):] + "%"
	bare := func(col string) string {
		for _, c := range []string{" ", "-", "(", ")", ".", "/"} {
			col = "REPLACE(" + col + ", '" + c + "', '')"
		}
		return col + " LIKE ?"
	}
	if whose != ContactsOwn {
		var list []Contact
		if err := db.Select("id", "first_name", "last_name", "display_name", "company", "phone", "phone_alt", "mobile_phone").
			Where(liveContacts, tenantID).
			Where(bare("phone")+" OR "+bare("phone_alt")+" OR "+bare("mobile_phone"), end, end, end).Order("id").Find(&list).Error; err != nil {
			return nil, nil, err
		}
		for _, c := range list {
			if slices.ContainsFunc(c.Numbers(), func(n string) bool { return sameContactNumber(country, forms, n) }) {
				shared = append(shared, c)
			}
		}
	}
	if whose != ContactsShared && ext != nil {
		var list []PersonalContact
		if err := db.Select("id", "name", "phone").Where("tenant_id = ? AND extension_id = ?", tenantID, ext.ID).
			Where(bare("phone"), end).Order("id").Find(&list).Error; err != nil {
			return nil, nil, err
		}
		for _, c := range list {
			if sameContactNumber(country, forms, c.Phone) {
				own = append(own, c)
			}
		}
	}
	return shared, own, nil
}

// sharedLabel names a number several contacts have: their company when it's
// the same one, else the oldest of them.
func sharedLabel(list []Contact) string {
	if len(list) == 0 {
		return ""
	}
	if co := strings.TrimSpace(list[0].Company); len(list) > 1 && co != "" &&
		!slices.ContainsFunc(list, func(c Contact) bool { return !strings.EqualFold(strings.TrimSpace(c.Company), co) }) {
		return co
	}
	return list[0].Label()
}

// ContactName is who has the number: the extension's own contact first (ext
// may be nil), then a shared one. "" is nobody.
func ContactName(db *gorm.DB, tenantID uint, ext *Extension, number string) (string, error) {
	shared, own, err := findContacts(db, tenantID, ext, ContactsAny, number)
	if err != nil {
		return "", err
	}
	if len(own) > 0 {
		return own[0].Name, nil
	}
	return sharedLabel(shared), nil
}

// ContactIDByNumber finds the oldest shared contact with the number. 0 is
// none.
func ContactIDByNumber(db *gorm.DB, tenantID uint, number string) (uint, error) {
	shared, _, err := findContacts(db, tenantID, nil, ContactsShared, number)
	if err != nil || len(shared) == 0 {
		return 0, err
	}
	return shared[0].ID, nil
}

// ContactNames is ContactName for a list of calls: it reads the contacts
// once.
func ContactNames(db *gorm.DB, tenantID uint, ext *Extension) (func(number string) string, error) {
	country := TenantCountry(db, tenantID)
	shared, own := map[string][]Contact{}, map[string]string{}
	keys := func(phone string) []string {
		phone = contactPhone(phone)
		d := nonDigits.ReplaceAllString(phone, "")
		if d == "" {
			return nil
		}
		return []string{country.Number(phone), d}
	}
	var list []Contact
	if err := db.Select("id", "first_name", "last_name", "display_name", "company", "phone", "phone_alt", "mobile_phone").
		Where(liveContacts, tenantID).Order("id").Find(&list).Error; err != nil {
		return nil, err
	}
	for _, c := range list {
		for _, n := range c.Numbers() {
			for _, k := range keys(n) {
				if have := shared[k]; len(have) == 0 || have[len(have)-1].ID != c.ID {
					shared[k] = append(have, c)
				}
			}
		}
	}
	if ext != nil {
		var mine []PersonalContact
		if err := db.Select("id", "name", "phone").Where("tenant_id = ? AND extension_id = ?", tenantID, ext.ID).Order("id DESC").Find(&mine).Error; err != nil {
			return nil, err
		}
		for _, c := range mine {
			for _, k := range keys(c.Phone) {
				own[k] = c.Name // the oldest stays
			}
		}
	}
	return func(number string) string {
		forms := contactForms(country, number)
		for _, f := range forms {
			if n := own[f]; n != "" {
				return n
			}
		}
		for _, f := range forms {
			if l := shared[f]; len(l) > 0 {
				return sharedLabel(l)
			}
		}
		return ""
	}, nil
}

// OutsideNumber is the other end of a call with the outside, or "" for one
// inside the company.
func (r *CallRecord) OutsideNumber() string {
	switch r.Direction {
	case CallDirectionInbound:
		return r.CallerIDNumber
	case CallDirectionOutbound:
		return r.DestinationNumber
	}
	return ""
}
