package esl

import (
	"fmt"
	"path/filepath"
	"strings"

	"callsign/models"
	"callsign/services/esl/route"
)

// VoicemailCall says whose mailbox a call is for.
type VoicemailCall struct {
	UUID       string
	Domain     string // tenant domain; mailboxes are looked up within it
	Mailbox    string // extension; empty for "check any" (the caller is asked)
	CallerID   string
	CallerName string
	// AuthExtension is the extension the calling endpoint signed in as
	// (models.AuthenticatedExtension), or "" for calls that didn't come from
	// one of the tenant's phones or apps. It, not CallerID, decides whether
	// the caller is the mailbox's owner: caller ID can be set to anything.
	AuthExtension string
	// Greeting is a file to play instead of the mailbox's greeting, or
	// models.GreetingStandard. GreetingName is it in words.
	Greeting, GreetingName string

	// Options set by the feature code that started the call (typed params
	// of voicemail.check / voicemail.deposit). Zero values keep the
	// mailbox's own behaviour.
	SkipPINForOwn    bool // check: no PIN when calling from the mailbox's own phone (AuthExtension)
	SkipGreeting     bool // deposit: go straight to the beep
	SkipInstructions bool // deposit: no "record your message" prompt
}

// Voicemail is implemented by the voicemail module. Other modules that are
// already holding a call (call control's no-answer fallback, the *97
// feature code) hand it over in-process instead of sending the call back
// through the dialplan. The call is still theirs to close.
type Voicemail interface {
	Deposit(call *Call, vc VoicemailCall)
	Check(call *Call, vc VoicemailCall)
}

// Voicemail returns the registered voicemail module, or nil.
func (m *Manager) Voicemail() Voicemail {
	if m == nil || m.Modules == nil {
		return nil
	}
	vm, _ := m.Modules.Get(route.Voicemail).(Voicemail)
	return vm
}

// VoicemailRoot is where mailboxes live. It follows mod_voicemail's layout
// (storage/voicemail/default/<domain>/<mailbox>/), as FusionPBX does, and
// sits in /var/lib/freeswitch, which the FreeSWITCH and API containers
// share: FreeSWITCH records the file, the API serves it to the portal.
var VoicemailRoot = "/var/lib/freeswitch/storage/voicemail/default"

// MailboxDir is the folder for one mailbox's messages and greetings.
// domain and mailbox must already be validated (no path separators).
func MailboxDir(domain, mailbox string) string {
	return filepath.Join(VoicemailRoot, domain, mailbox)
}

// answerMessageQuery replies to FreeSWITCH's MESSAGE_QUERY (sent when a
// phone registers or subscribes to message-summary) with the mailbox's
// current counts, so its lamp is right after a reboot. account is
// "sip:<mailbox>@<domain>" or "<mailbox>@<domain>".
func (m *Manager) answerMessageQuery(account string) {
	account = strings.TrimPrefix(strings.TrimSpace(account), "sip:")
	mailbox, domain, ok := strings.Cut(account, "@")
	if !ok || mailbox == "" || domain == "" || m.DB == nil {
		return
	}
	var box models.VoicemailBox
	err := m.DB.Joins("JOIN tenants ON tenants.id = voicemail_boxes.tenant_id").
		Where("tenants.domain = ? AND voicemail_boxes.extension = ? AND voicemail_boxes.enabled = ?", domain, mailbox, true).
		First(&box).Error
	if err != nil {
		return // no mailbox: nothing to report (mod_voicemail stays silent too)
	}
	n, s := box.Recount(m.DB)
	m.SendMWI(mailbox, domain, n, s)
}

// FaxRoot is where fax documents live, in the folder the FreeSWITCH and
// API containers share: FreeSWITCH's rxfax writes received TIFFs here and
// the API converts and serves them.
var FaxRoot = "/var/lib/freeswitch/storage/fax"

// FaxInboxPath is the TIFF path for a received fax.
func FaxInboxPath(tenantID uint, boxUUID, jobUUID string) string {
	return filepath.Join(FaxRoot, fmt.Sprint(tenantID), boxUUID, "inbox", jobUUID+".tif")
}
