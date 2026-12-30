package models

import (
	"slices"
	"strings"

	"gorm.io/gorm"
)

// Conditions about people: whether the caller is a contact, and whether
// someone here is free.
const (
	CondContact      = "contact"
	CondAvailability = "availability"
)

// Whose contacts a contact condition looks in.
const (
	ContactsAny    = "any"
	ContactsShared = "shared" // the tenant's
	ContactsOwn    = "own"    // the extension's, from the user portal
)

// An availability condition's operators. Its value is an extension number,
// or AvailabilityOwn for the extension the call is for.
const (
	AvailFree    = "free" // signed in, not on a call, and their status is available
	AvailNotFree = "not_free"
	AvailOnCall  = "on_call"
	AvailOffline = "offline"
	AvailDND     = "dnd"
	AvailAway    = "away" // the status they set in the portal
	AvailBusy    = "busy" // the same

	AvailabilityOwn = "own"
)

var availabilityText = map[string]string{AvailFree: "is free", AvailNotFree: "isn't free", AvailOnCall: "is on a call",
	AvailOffline: "isn't signed in anywhere", AvailDND: "has do not disturb on", AvailAway: "is marked as away", AvailBusy: "is marked as busy"}

// LineState says how an extension is on the switch now. ok is false when it
// can't be told.
type LineState func(ext *Extension) (signedIn, onCall, ok bool)

// contactPhone is a contact's number as digits, without what's written after
// it (x12, ext. 12).
func contactPhone(s string) string {
	if i := strings.IndexFunc(s, func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune(",;#", r)
	}); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// isContact reports whether the caller is one of the contacts. Numbers are
// compared in international format, however they were typed.
func isContact(db *gorm.DB, tenantID uint, ext *Extension, whose, caller string) (bool, error) {
	digits := nonDigits.ReplaceAllString(caller, "")
	if digits == "" {
		return false, nil
	}
	country := TenantCountry(db, tenantID)
	forms := callerReadings(caller, country)
	if !strings.HasPrefix(caller, "+") {
		forms = append(forms, digits)
	}
	same := func(phone string) bool {
		phone = contactPhone(phone)
		d := nonDigits.ReplaceAllString(phone, "")
		return d != "" && (slices.Contains(forms, country.Number(phone)) || slices.Contains(forms, d))
	}
	// The database finds numbers with the same end; the rest is looked at here.
	end := "%" + digits[max(0, len(digits)-7):] + "%"
	bare := func(col string) string {
		for _, c := range []string{" ", "-", "(", ")", ".", "/"} {
			col = "REPLACE(" + col + ", '" + c + "', '')"
		}
		return col + " LIKE ?"
	}
	if whose != ContactsOwn {
		var list []Contact
		if err := db.Select("id", "phone", "phone_alt", "mobile_phone").
			Where("tenant_id = ? AND COALESCE(status, '') <> 'archived'", tenantID).
			Where(bare("phone")+" OR "+bare("phone_alt")+" OR "+bare("mobile_phone"), end, end, end).Find(&list).Error; err != nil {
			return false, err
		}
		for _, c := range list {
			if same(c.Phone) || same(c.PhoneAlt) || same(c.MobilePhone) {
				return true, nil
			}
		}
	}
	if whose != ContactsShared && ext != nil {
		var list []PersonalContact
		if err := db.Select("id", "phone").Where("tenant_id = ? AND extension_id = ?", tenantID, ext.ID).
			Where(bare("phone"), end).Find(&list).Error; err != nil {
			return false, err
		}
		for _, c := range list {
			if same(c.Phone) {
				return true, nil
			}
		}
	}
	return false, nil
}

// matchesPerson checks a condition about people. One that can't be told
// (the switch doesn't answer, the extension is gone) never matches.
func (c CallHandlingCondition) matchesPerson(db *gorm.DB, call RuleCall, tenantID uint, ext *Extension) bool {
	val, op := conditionValue(c.Value), strings.ToLower(c.Op)
	if c.Type == CondContact {
		is, err := isContact(db, tenantID, ext, val, call.CallerNumber)
		return err == nil && negate(op, is)
	}
	who := availabilityExtension(db, tenantID, ext, val)
	if who == nil {
		return false
	}
	// What they set themselves needs no asking.
	status := who.StatusNow()
	switch {
	case op == AvailDND:
		return status == StatusDND
	case op == AvailAway:
		return status == StatusAway
	case op == AvailBusy:
		return status == StatusBusy
	case status != StatusAvailable && (op == AvailFree || op == AvailNotFree):
		return op == AvailNotFree
	case call.Line == nil:
		return false
	}
	signedIn, onCall, ok := call.Line(who)
	if !ok {
		return false
	}
	switch op {
	case AvailFree:
		return signedIn && !onCall
	case AvailNotFree:
		return !signedIn || onCall
	case AvailOnCall:
		return onCall
	case AvailOffline:
		return !signedIn
	}
	return false
}

func availabilityExtension(db *gorm.DB, tenantID uint, ext *Extension, val string) *Extension {
	if val == AvailabilityOwn {
		return ext
	}
	var e Extension
	if val == "" || db.Where("tenant_id = ? AND extension = ? AND enabled = ?", tenantID, val, true).Limit(1).Find(&e).Error != nil || e.ID == 0 {
		return nil
	}
	return &e
}

// describePerson is Describe for a condition about people.
func (c CallHandlingCondition) describePerson(db *gorm.DB, tenantID uint) string {
	val, op := conditionValue(c.Value), strings.ToLower(c.Op)
	if c.Type == CondContact {
		where := map[string]string{ContactsShared: "the shared contacts", ContactsOwn: "the extension's own contacts"}[val]
		if where == "" {
			where = "the contacts"
		}
		if negate(op, true) {
			return "the caller is in " + where
		}
		return "the caller isn't in " + where
	}
	who := "the extension itself"
	if val != AvailabilityOwn {
		if who = ExtensionDisplayName(db, tenantID, val); who == "" {
			who = "an extension that's gone"
		}
	}
	return who + " " + availabilityText[op]
}
