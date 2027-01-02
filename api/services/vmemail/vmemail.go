// Package vmemail emails voice messages to their mailbox's owner and keeps
// a record of how each email went.
package vmemail

import (
	"errors"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/email"
	"callsign/services/oncall"
	"callsign/services/transcription"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// What an email didn't go out for, as an admin reads it.
var (
	ErrOff       = errors.New("voicemail emails are turned off for this mailbox")
	ErrNoAddress = errors.New("the mailbox has no email address")
	ErrNoServer  = errors.New("no mail server is set up")
)

// Address is where a mailbox's emails go: its own address, else that of the
// user its extension belongs to.
func Address(db *gorm.DB, box *models.VoicemailBox) string {
	if box.Email != "" {
		return box.Email
	}
	var ext models.Extension
	if db.Where("extension = ? AND tenant_id = ?", box.Extension, box.TenantID).Limit(1).Find(&ext); ext.UserID == nil {
		return ""
	}
	var user models.User
	db.Where("id = ?", *ext.UserID).Limit(1).Find(&user)
	return user.Email
}

// Send emails a message to its mailbox's owner, waiting a little for an
// unfinished transcript if wait is set. deleted says the message is gone
// after it ("delete after emailing"): the caller recounts the mailbox.
func Send(db *gorm.DB, server *email.Service, box *models.VoicemailBox, m *models.VoicemailMessage, wait bool) (deleted bool, err error) {
	set := models.VoicemailSettingsFor(db, box)
	if !set.EmailNotify {
		return false, ErrOff
	}
	to := Address(db, box)
	if to == "" {
		return false, ErrNoAddress
	}
	name := models.ExtensionDisplayName(db, box.TenantID, box.Extension)
	if name == "" {
		name = box.Extension
	}
	var tenant models.Tenant
	db.Select("id", "settings").First(&tenant, box.TenantID)
	mailer := server.ForTenant(tenant.Settings)
	if mailer == nil {
		record(db, name, box, m, to, ErrNoServer)
		return false, ErrNoServer
	}

	if wait {
		secs := models.TranscriptionSettingsFor(db, box.TenantID).EmailWaitSecs
		if fresh := transcription.WaitVoicemail(db, m.ID, time.Duration(secs)*time.Second); fresh != nil {
			m = fresh
		}
	}
	attach, note := "", "Listen to it from your phone or the portal."
	if set.EmailAttach {
		if f, openErr := os.Open(m.FilePath); openErr == nil {
			f.Close()
			attach, note = m.FilePath, "The recording is attached to this email."
		} else {
			log.WithError(openErr).WithField("message_id", m.ID).Error("Voicemail email: the recording can't be read, sending without it")
			note = "The recording couldn't be attached."
		}
	}
	now := time.Now().In(models.ZoneOfNumber(db, box.TenantID, box.Extension))
	subject, body := models.RenderEmail(db, box.TenantID, models.EmailVoicemail, map[string]string{
		"date":             now.Format("2006-01-02"),
		"time":             now.Format("15:04"),
		"mailbox":          box.Extension,
		"mailbox_name":     name,
		"caller_name":      m.CallerIDName,
		"caller_number":    m.CallerIDNumber,
		"duration":         models.FormatDuration(m.Duration),
		"duration_seconds": strconv.Itoa(m.Duration),
		"attachment_note":  note,
		"transcript":       models.TranscriptEmailBlock(m),
		"summary":          models.SummaryEmailBlock(db, m),
		"urgent":           models.UrgentEmailPrefix(db, m),
	})
	if sendErr := mailer.Send(to, subject, body, attach); sendErr != nil {
		log.WithError(sendErr).WithFields(log.Fields{"tenant_id": box.TenantID, "mailbox": box.Extension, "message_id": m.ID}).
			Warn("Voicemail email failed")
		err = readable(sendErr, server.IsEnabled())
	}
	record(db, name, box, m, to, err)

	// Only when the recording went with the email, so a message is never
	// lost. People on call may still need it.
	if err != nil || !set.DeleteAfterEmail || attach == "" || oncall.HoldDelete(db, m.ID) {
		return false, err
	}
	if db.Delete(&models.VoicemailMessage{}, m.ID).Error != nil {
		return false, nil
	}
	models.DeleteSummaries(db, models.AISourceVoicemail, m.ID)
	models.RemoveVoicemailFileIfUnused(db, m.FilePath)
	return true, nil
}

// readable is a send error for the tenant's admin. What the mail server
// answered helps; how the system's own server is reached is not theirs to
// see (the log has it).
func readable(err error, shared bool) error {
	var answer *textproto.Error
	switch {
	case errors.As(err, &answer):
		return errors.New("the mail server answered: " + strconv.Itoa(answer.Code) + " " + strings.ReplaceAll(answer.Msg, "\n", " "))
	case shared:
		return errors.New("the system's mail server couldn't be used")
	}
	return err
}

// record keeps how a message's email went.
func record(db *gorm.DB, name string, box *models.VoicemailBox, m *models.VoicemailMessage, to string, sendErr error) {
	now := time.Now()
	r := models.VoicemailEmail{TenantID: box.TenantID, MessageID: m.ID, TriedAt: now, Mailbox: box.Extension, MailboxName: name,
		From: m.CallerIDNumber, FromName: m.CallerIDName, Duration: m.Duration, RecordedAt: m.RecordedAt,
		To: to, Status: models.VoicemailEmailSent, Tries: 1}
	if sendErr != nil {
		r.Status, r.Error = models.VoicemailEmailFailed, sendErr.Error()
	}
	err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "message_id"}}, DoUpdates: append(
		clause.AssignmentColumns([]string{"tried_at", "to", "status", "error"}),
		clause.Assignments(map[string]interface{}{"tries": gorm.Expr("voicemail_emails.tries + 1")})...)}).Create(&r).Error
	if err != nil {
		log.WithError(err).WithField("message_id", m.ID).Error("Voicemail email: couldn't record how it went")
	}
	db.Where("tenant_id = ? AND tried_at < ?", box.TenantID, now.Add(-models.VoicemailEmailKeep)).Delete(&models.VoicemailEmail{})
}
