package models

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Email template kinds: the notifications a tenant can reword.
const (
	EmailVoicemail  = "voicemail"
	EmailMissedCall = "missed_call"
	EmailFax        = "fax"
	EmailFaxSent    = "fax_sent"
	EmailFaxFailed  = "fax_failed"
	EmailSMS        = "sms"
)

// EmailTemplate is the wording of one notification, for a tenant or (with
// tenant_id 0) for the whole system. A tenant with no row of its own uses
// the system's, and the system with none uses the built-in wording
// (EmailTemplateKinds).
type EmailTemplate struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TenantID  uint      `json:"tenant_id" gorm:"not null;uniqueIndex:idx_email_template_kind"`
	Kind      string    `json:"kind" gorm:"size:32;not null;uniqueIndex:idx_email_template_kind"`
	Subject   string    `json:"subject" gorm:"size:255"`
	Body      string    `json:"body" gorm:"type:text"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// EmailVar is a placeholder a template can use, written {name}.
type EmailVar struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Sample string `json:"sample"`
}

// EmailTemplateKind describes one notification and its built-in wording.
type EmailTemplateKind struct {
	Kind    string     `json:"kind"`
	Label   string     `json:"label"`
	Help    string     `json:"help"`
	Subject string     `json:"default_subject"`
	Body    string     `json:"default_body"`
	Vars    []EmailVar `json:"variables"`
}

var commonEmailVars = []EmailVar{
	{"tenant_name", "Tenant name", "Acme Ltd"},
	{"domain", "Tenant domain", "acme.example.com"},
	{"date", "Date (tenant time zone)", "2026-12-22"},
	{"time", "Time (tenant time zone)", "14:05"},
}

// EmailTemplateKinds lists every notification, in display order.
var EmailTemplateKinds = []EmailTemplateKind{
	{
		Kind:    EmailVoicemail,
		Label:   "New voicemail",
		Help:    "Sent to the mailbox's email address when a caller leaves a message.",
		Subject: "{urgent}New voicemail from {caller_name} ({caller_number}) - {duration}",
		Body: "You have a new voicemail in mailbox {mailbox}.\n\n" +
			"From: {caller_name} ({caller_number})\n" +
			"Received: {date} {time}\n" +
			"Length: {duration}\n\n" +
			"{summary}" +
			"{transcript}" +
			"{attachment_note}\n",
		Vars: append([]EmailVar{
			{"mailbox", "Mailbox number", "1001"},
			{"mailbox_name", "Mailbox name", "Jane Smith"},
			{"caller_name", "Caller's name", "John Doe"},
			{"caller_number", "Caller's number", "+15551234567"},
			{"duration", "Length, as m:ss", "0:42"},
			{"duration_seconds", "Length in seconds", "42"},
			{"attachment_note", "Says whether the recording is attached", "The recording is attached to this email."},
			{"transcript", "The message as text, under a \"Transcript\" heading; empty when there isn't one",
				"Transcript (automatic):\nHi, it's John. Please call me back about room twelve.\n\n"},
			{"summary", "The message's AI summary and what to do, under an \"AI summary\" heading; empty when there isn't one",
				"AI summary:\nJohn Doe wants a call back about the booking for room twelve.\nTo do: Call John back on 555 123 4567\n\n"},
			{"urgent", "\"Urgent: \" when the AI summary rates the message urgent, else empty; for the subject", "Urgent: "},
		}, commonEmailVars...),
	},
	{
		Kind:    EmailMissedCall,
		Label:   "Missed call",
		Help:    "Sent by a ring group with missed-call email turned on when nobody answers.",
		Subject: "Missed call on {group_name} ({group_extension})",
		Body: "A call to {group_name} ({group_extension}) was not answered.\n\n" +
			"From: {caller_name} ({caller_number})\n" +
			"Time: {date} {time}\n\n" +
			"Please follow up with the caller as needed.\n",
		Vars: append([]EmailVar{
			{"group_name", "Ring group name", "Sales"},
			{"group_extension", "Ring group number", "6000"},
			{"caller_name", "Caller's name", "John Doe"},
			{"caller_number", "Caller's number", "+15551234567"},
		}, commonEmailVars...),
	},
	{
		Kind:    EmailFax,
		Label:   "Fax received",
		Help:    "Sent with the document when a fax arrives at a number that delivers to email.",
		Subject: "Fax from {from_number} to {to_number}",
		Body: "You have received a fax in {box_name}.\n\n" +
			"From: {from_name} {from_number}\n" +
			"To: {to_number}\n" +
			"Pages: {pages}\n" +
			"Status: {status}\n" +
			"Received: {date} {time}\n\n" +
			"{attachment_note}\n",
		Vars: append([]EmailVar{
			{"from_number", "Sender's number", "+15551234567"},
			{"from_name", "Sender's name", "Head office"},
			{"to_number", "Fax number it was sent to", "+15557654321"},
			{"box_name", "Fax box name", "Main fax"},
			{"pages", "Number of pages", "3"},
			{"status", "Received, or partly received", "Received"},
			{"attachment_note", "Says what is attached", "The fax document is attached to this email."},
		}, commonEmailVars...),
	},
	{
		Kind:    EmailFaxSent,
		Label:   "Fax sent",
		Help:    "Sent to whoever sent a fax, or to a fax box's report addresses, when the fax has gone through.",
		Subject: "Fax to {to_number} sent",
		Body: "Your fax to {to_number} from {box_name} was sent.\n\n" +
			"Pages: {pages}\n" +
			"Attempts: {attempts}\n" +
			"Finished: {date} {time}\n\n" +
			"{attachment_note}\n",
		Vars: append([]EmailVar{
			{"to_number", "Number it was sent to", "+15557654321"},
			{"box_name", "Fax box name", "Main fax"},
			{"subject", "The fax's subject", "Signed contract"},
			{"pages", "Number of pages", "3"},
			{"attempts", "Calls it took", "1"},
			{"attachment_note", "Says what is attached", "The delivery report is attached."},
		}, commonEmailVars...),
	},
	{
		Kind:    EmailFaxFailed,
		Label:   "Fax not sent",
		Help:    "Sent to whoever sent a fax, or to a fax box's report addresses, when every attempt to send it failed.",
		Subject: "Fax to {to_number} not sent",
		Body: "Your fax to {to_number} from {box_name} could not be sent.\n\n" +
			"Reason: {reason}\n" +
			"Pages: {pages}\n" +
			"Attempts: {attempts}\n" +
			"Gave up: {date} {time}\n\n" +
			"{attachment_note}\n",
		Vars: append([]EmailVar{
			{"to_number", "Number it was sent to", "+15557654321"},
			{"box_name", "Fax box name", "Main fax"},
			{"subject", "The fax's subject", "Signed contract"},
			{"pages", "Number of pages", "3"},
			{"attempts", "Calls it took", "4"},
			{"reason", "Why the last attempt failed", "The number was busy"},
			{"attachment_note", "Says what is attached", "The delivery report and your document are attached."},
		}, commonEmailVars...),
	},
	{
		Kind:    EmailSMS,
		Label:   "Text message received",
		Help:    "Sent when a text or picture message arrives at a number set to email its texts.",
		Subject: "Text from {from_name} to {to_number}",
		Body: "{text}\n\n" +
			"From: {from_name} {from_number}\n" +
			"To: {to_number}\n" +
			"Received: {date} {time}\n" +
			"{media_note}\n",
		Vars: append([]EmailVar{
			{"from_number", "Sender's number", "+15551234567"},
			{"from_name", "Sender's name (or number)", "Jamie Rivera"},
			{"to_number", "Your number it was sent to", "+15557654321"},
			{"text", "The message", "Is the pool open late tonight?"},
			{"media_note", "Says what pictures or files came with it", "1 picture is attached."},
		}, commonEmailVars...),
	},
}

// EmailTemplateKindOf returns the description of a kind.
func EmailTemplateKindOf(kind string) (EmailTemplateKind, bool) {
	for _, k := range EmailTemplateKinds {
		if k.Kind == kind {
			return k, true
		}
	}
	return EmailTemplateKind{}, false
}

var emailPlaceholder = regexp.MustCompile(`\{([a-z_]+)\}`)

// UnknownEmailVars lists the {placeholders} in text that the kind doesn't
// offer, so a typo is caught when the template is saved.
func UnknownEmailVars(kind EmailTemplateKind, text string) []string {
	known := map[string]bool{}
	for _, v := range kind.Vars {
		known[v.Name] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range emailPlaceholder.FindAllStringSubmatch(text, -1) {
		if !known[m[1]] && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// FillEmail replaces each {name} with its value. Names it has no value
// for are left as written. Values are put in as plain text, once: a
// caller name containing "{x}" is not expanded again.
func FillEmail(text string, vars map[string]string) string {
	return emailPlaceholder.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := vars[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// oneLine keeps a subject on one line: caller ID is outside text, and a
// line break in it would start a new mail header.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// SampleEmailVars are the kind's sample values, for previews and tests.
func SampleEmailVars(kind EmailTemplateKind) map[string]string {
	out := map[string]string{}
	for _, v := range kind.Vars {
		out[v.Name] = v.Sample
	}
	return out
}

// Where an email's wording comes from.
const (
	EmailFromTenant  = "tenant"
	EmailFromSystem  = "system"
	EmailFromBuiltIn = "default"
)

// SystemEmailTenantID is the tenant_id of the system-wide templates.
const SystemEmailTenantID = 0

// storedEmail returns the saved template for an owner (a tenant, or 0 for
// the system), if it has a usable one.
func storedEmail(db *gorm.DB, owner uint, kind string) (EmailTemplate, bool) {
	var t EmailTemplate
	if db == nil || db.Where("tenant_id = ? AND kind = ?", owner, kind).First(&t).Error != nil {
		return t, false
	}
	return t, strings.TrimSpace(t.Subject) != "" && strings.TrimSpace(t.Body) != ""
}

// InheritedEmail is the wording an owner gets when it has none of its
// own: the system's for a tenant, the built-in for the system.
func InheritedEmail(db *gorm.DB, owner uint, kind string) (subject, body, from string) {
	k, _ := EmailTemplateKindOf(kind)
	if owner != SystemEmailTenantID {
		if t, ok := storedEmail(db, SystemEmailTenantID, kind); ok {
			return t.Subject, t.Body, EmailFromSystem
		}
	}
	return k.Subject, k.Body, EmailFromBuiltIn
}

// EmailTemplateFor is the wording a tenant's email uses: its own, else
// the system's, else the built-in one.
func EmailTemplateFor(db *gorm.DB, tenantID uint, kind string) (subject, body, from string) {
	if tenantID != SystemEmailTenantID {
		if t, ok := storedEmail(db, tenantID, kind); ok {
			return t.Subject, t.Body, EmailFromTenant
		}
	}
	return InheritedEmail(db, tenantID, kind)
}

// RenderEmail fills the wording a tenant's email uses (EmailTemplateFor)
// with vars (see RenderEmailText).
func RenderEmail(db *gorm.DB, tenantID uint, kind string, vars map[string]string) (subject, body string) {
	subject, body, _ = EmailTemplateFor(db, tenantID, kind)
	return RenderEmailText(db, tenantID, subject, body, vars)
}

// RenderEmailText fills a subject and body for a tenant, adding
// tenant_name, domain, date and time (in the tenant's time zone) unless
// vars already has them.
func RenderEmailText(db *gorm.DB, tenantID uint, subject, body string, vars map[string]string) (string, string) {
	all := map[string]string{}
	if db != nil && tenantID != 0 {
		var tn Tenant
		if db.Select("id", "name", "domain").First(&tn, tenantID).Error == nil {
			all["tenant_name"], all["domain"] = tn.Name, tn.Domain
		}
		now := time.Now().In(TenantLocation(db, tenantID))
		all["date"], all["time"] = now.Format("2006-01-02"), now.Format("15:04")
	}
	for name, v := range vars {
		all[name] = v
	}
	return oneLine(FillEmail(subject, all)), FillEmail(body, all)
}

// FormatDuration writes seconds as m:ss, or h:mm:ss from an hour.
func FormatDuration(sec int) string {
	if sec < 0 {
		sec = 0
	}
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// SummaryEmailBlock is a voicemail's AI summary for the {summary}
// placeholder: a heading, the gist and the action items, or nothing.
func SummaryEmailBlock(db *gorm.DB, m *VoicemailMessage) string {
	gist := strings.TrimSpace(m.Summary)
	if m.SummaryStatus != AIJobDone || gist == "" {
		return ""
	}
	b := "AI summary:\n" + gist + "\n"
	if s := LatestSummary(db, AISourceVoicemail, m.ID); s != nil {
		var f struct {
			ActionItems []string `json:"action_items"`
		}
		_ = json.Unmarshal([]byte(s.Fields), &f)
		for _, a := range f.ActionItems {
			if a = strings.TrimSpace(a); a != "" {
				b += "To do: " + a + "\n"
			}
		}
		// The tenant's own fields, with the labels of the version used.
		if t := SummaryTemplateByID(db, s.CustomTemplateID); t != nil && len(t.Fields) > 0 {
			var all map[string]interface{}
			_ = json.Unmarshal([]byte(s.Fields), &all)
			for _, cf := range t.Fields {
				if v := SummaryFieldValue(cf, all[cf.Key]); v != "" {
					b += cf.Label + ": " + v + "\n"
				}
			}
		}
	}
	return b + "\n"
}

// UrgentEmailPrefix is the {urgent} placeholder: "Urgent: " for a message
// the summary calls urgent, unless the tenant's template turned it off.
func UrgentEmailPrefix(db *gorm.DB, m *VoicemailMessage) string {
	if m.SummaryStatus != AIJobDone || m.SummaryUrgency != "high" {
		return ""
	}
	if t := ActiveSummaryTemplate(db, m.TenantID, AISourceVoicemail); t != nil && !t.UrgentSubject {
		return ""
	}
	return "Urgent: "
}

// TranscriptEmailBlock is a voicemail's transcript for the {transcript}
// placeholder: a heading and the text, or nothing.
func TranscriptEmailBlock(m *VoicemailMessage) string {
	text := strings.TrimSpace(m.Transcription)
	if m.TranscriptionStatus != AIJobDone || text == "" {
		return ""
	}
	return "Transcript (automatic):\n" + text + "\n\n"
}
