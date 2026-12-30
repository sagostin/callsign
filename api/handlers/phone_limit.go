package handlers

import (
	"regexp"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// FreeSWITCH refuses a phone over its extension's limit
// (models.ExtensionLimit), and counts what is on record: also the sign-in a
// phone had before it lost power, until that runs out. The phone would be
// locked out by itself for up to an hour.

// RegisterAttempt is FreeSWITCH's event for signing in.
const RegisterAttempt = "sofia::register_attempt"

var contactAddressRe = regexp.MustCompile(`(?i)sips?:(?:[^@>;]*@)?([^>;?]+)`)

func contactAddress(contact string) string {
	if m := contactAddressRe.FindStringSubmatch(contact); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// PhoneRefused clears a refused phone's own old sign-ins, and any that ran
// out, when its extension has a limit, so that its next try is let in. get
// reads a header of the event.
func (h *Handler) PhoneRefused(get func(string) string) {
	if strings.TrimSpace(get("Auth-Result")) != "FORBIDDEN" {
		return
	}
	user, domain := get("To-User"), get("To-Host")
	var ext models.Extension
	if user == "" || h.DB.Joins("JOIN tenants ON tenants.id = extensions.tenant_id AND tenants.deleted_at IS NULL").
		Where("extensions.extension = ? AND LOWER(tenants.domain) = LOWER(?)", user, domain).Limit(1).Find(&ext).RowsAffected == 0 ||
		models.ExtensionLimit(models.WithProfile(h.DB, &ext).MaxPhones) == 0 {
		return
	}
	regs, _ := h.allRegistrations(domain)
	address, ip := contactAddress(get("Contact")), get("Network-Ip")
	for _, r := range regs[user] {
		same := address != "" && r.NetworkIP == ip && contactAddress(r.Contact) == address && r.CallID != get("Call-Id")
		if !same && !r.over(0) || r.CallID == "" || strings.ContainsAny(r.CallID, " \t\r\n") {
			continue
		}
		if _, err := h.sofiaAPI("sofia profile internal flush_inbound_reg " + r.CallID); err != nil {
			log.Warnf("Couldn't clear an old sign-in of %s@%s: %v", user, domain, err)
		}
	}
}
