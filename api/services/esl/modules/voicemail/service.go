package voicemail

import (
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"
	"callsign/services/oncall"
	"callsign/services/transcription"
	"crypto/subtle"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	ServiceName = "voicemail"

	maxPINAttempts = 3
)

// Service implements the voicemail ESL module with full IVR.
//
// Like FusionPBX's voicemail script, it replaces mod_voicemail's app: files
// go in mod_voicemail's folder layout (esl.MailboxDir) and the message list
// lives in the database the portal reads. It implements esl.Voicemail so
// other modules can hand it calls they hold.
type Service struct {
	*esl.BaseService
}

var _ esl.Voicemail = (*Service)(nil)

// New creates a new voicemail service
func New() *Service {
	return &Service{BaseService: esl.NewBaseService(ServiceName)}
}

// Init initializes the voicemail service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}

	// Ensure the shared voicemail root exists
	if err := os.MkdirAll(esl.VoicemailRoot, 0755); err != nil {
		log.Warnf("Could not create voicemail directory: %v", err)
	}

	log.Info("Voicemail service initialized")
	return nil
}

// Handle serves calls the dialplan sends here: vmdeposit-<mailbox> (deposit, used
// by inbound routes, IVRs and time conditions) and vmain.
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	mailbox := ev.Get("Variable_voicemail_id")
	if mailbox == "" {
		mailbox = route.VoicemailDepositMailbox(ev.Get("Caller-Destination-Number"))
	}
	vc := esl.VoicemailCall{
		UUID:       ev.Get("Unique-Id"),
		Domain:     ev.Get("Variable_domain_name"),
		Mailbox:    mailbox,
		CallerID:   ev.Get("Caller-Caller-Id-Number"),
		CallerName: ev.Get("Caller-Caller-Id-Name"),
	}
	if m := s.Manager(); m != nil {
		vc.AuthExtension = models.AuthenticatedExtensionForCall(m.DB, vc.Domain,
			ev.Get("Variable_sip_auth_username"), ev.Get("Variable_sip_auth_realm"))
	}
	if ev.Get("Variable_voicemail_action") == "check" {
		s.Check(conn, vc)
		return
	}
	s.Deposit(conn, vc)
}

// logger returns a logger for one voicemail call.
func vmLogger(vc esl.VoicemailCall, action string) *log.Entry {
	return log.WithFields(log.Fields{
		"uuid": vc.UUID, "caller": vc.CallerID, "mailbox": vc.Mailbox,
		"domain": vc.Domain, "action": action,
	})
}

// findBox looks a mailbox up within the caller's tenant. Extension numbers
// repeat across tenants, so the domain is part of the key.
func findBox(db *gorm.DB, domain, mailbox string) (*models.VoicemailBox, error) {
	var box models.VoicemailBox
	err := db.Joins("JOIN tenants ON tenants.id = voicemail_boxes.tenant_id").
		Where("tenants.domain = ? AND voicemail_boxes.extension = ? AND voicemail_boxes.enabled = ?",
			domain, mailbox, true).
		First(&box).Error
	return &box, err
}

// gone reports whether the caller has hung up or the socket closed; menu
// loops check it so they don't spin on empty input after a hangup.
func gone(conn *esl.Call) bool {
	if conn.HungUp() {
		return true
	}
	select {
	case <-conn.Done():
		return true
	default:
		return false
	}
}

// syncBox recounts the box from its messages and updates the phone's MWI
// lamp.
func (s *Service) syncBox(manager *esl.Manager, box *models.VoicemailBox, domain string) {
	n, sv := box.Recount(manager.DB)
	manager.SendMWI(box.Extension, domain, n, sv)
}

// moduleOff answers and plays "not available" when voicemail is turned off
// for the call's tenant. Every way in (call control, feature codes, the
// dialplan) already checks; this is the last line.
func moduleOff(conn *esl.Call, db *gorm.DB, domain string, logger *log.Entry) bool {
	if models.ModuleEnabledForDomain(db, domain, models.ModuleVoicemail) {
		return false
	}
	logger.Info("Voicemail is disabled for this tenant")
	conn.Execute("answer", "", true)
	conn.Execute("playback", "voicemail/vm-not_available.wav", true)
	conn.Execute("hangup", "", false)
	return true
}

// ========== Voicemail Deposit ==========

// Deposit lets the caller leave a message in vc.Mailbox.
func (s *Service) Deposit(conn *esl.Call, vc esl.VoicemailCall) {
	manager := s.Manager()
	if manager == nil {
		log.Error("Voicemail: manager not initialized")
		return
	}
	db := manager.DB
	logger := vmLogger(vc, "deposit")
	uuid, callerID, callerName, extension, domain := vc.UUID, vc.CallerID, vc.CallerName, vc.Mailbox, vc.Domain
	logger.Info("Voicemail: deposit")
	if moduleOff(conn, db, domain, logger) {
		return
	}
	conn.Execute("answer", "", true)

	box, err := findBox(db, domain, extension)
	if err != nil {
		logger.Warnf("Voicemail box not found for extension %s", extension)
		var t models.Tenant
		if db.Select("id").Where("domain = ?", domain).First(&t).Error == nil {
			models.LogCallStep(db, t.ID, uuid, models.StepBlocked, "No voicemail box "+extension, "")
		}
		conn.Execute("playback", "voicemail/vm-not_available.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	// The mailbox's own settings, else the tenant's, plan's or system's.
	set := models.VoicemailSettingsFor(db, box)
	step := func(label, detail string) {
		models.LogCallStep(db, box.TenantID, uuid, models.StepVoicemail, label, detail)
	}
	boxName := models.ExtensionDisplayName(db, box.TenantID, box.Extension)
	if boxName == "" {
		boxName = box.Extension
	}
	step("Voicemail "+boxName, "")

	// Check if box is full
	if set.MaxMessages > 0 && (box.NewMessages+box.SavedMessages) >= set.MaxMessages {
		logger.Info("Voicemail box is full")
		step("Mailbox full", "no message left")
		conn.Execute("playback", "voicemail/vm-mailbox_full.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	// Play greeting
	if vc.SkipGreeting {
		// The feature code asked to go straight to the beep.
	} else if box.GreetingPath != "" && fileExists(box.GreetingPath) {
		conn.Execute("playback", box.GreetingPath, true)
	} else {
		conn.Execute("playback", "voicemail/vm-person.wav", true)
		conn.Execute("say", fmt.Sprintf("en number iterated %s", extension), true)
		conn.Execute("playback", "voicemail/vm-not_available.wav", true)
	}

	// Prompt to leave message
	if !set.SkipInstructions && !vc.SkipInstructions {
		conn.Execute("playback", "voicemail/vm-record_message.wav", true)
	}

	// Record message
	recordPath := recordingPath(domain, box.Extension, uuid)
	recordStart := time.Now()

	// Ensure directory exists
	os.MkdirAll(filepath.Dir(recordPath), 0755)

	// Record with max length, silence detection
	maxSecs := set.MaxMessageSecs
	// Execute returns when recording stops (silence, max length, # or the
	// caller hanging up); FreeSWITCH reports the recorded length.
	conn.Execute("set", "playback_terminators=#", true)
	recEv, _ := conn.Execute("record", fmt.Sprintf("%s %d 100 5", recordPath, maxSecs), true)

	recordEnd := time.Now()
	duration := int(recordEnd.Sub(recordStart).Seconds())
	if recEv != nil {
		if secs, err := strconv.Atoi(recEv.Get("Variable_record_seconds")); err == nil {
			duration = secs
		}
	}

	// Get file size
	var fileSize int64
	if info, err := os.Stat(recordPath); err == nil {
		fileSize = info.Size()
	}

	// Minimum duration check (ignore short recordings)
	if duration < set.MinMessageSecs {
		logger.Info("Recording too short, discarding")
		step("No message left", fmt.Sprintf("%ds recorded, under the %ds minimum", duration, set.MinMessageSecs))
		os.Remove(recordPath)
		conn.Execute("hangup", "", false)
		return
	}

	// Save to database
	message := &models.VoicemailMessage{
		BoxID:          box.ID,
		TenantID:       box.TenantID,
		CallerIDName:   callerName,
		CallerIDNumber: callerID,
		Duration:       duration,
		FilePath:       recordPath,
		FileSize:       fileSize,
		RecordedAt:     recordStart,
		IsNew:          true,
		ChannelUUID:    uuid,
	}

	if err := db.Create(message).Error; err != nil {
		logger.Errorf("Failed to save voicemail message: %v", err)
	} else {
		logger.Infof("Voicemail saved: %d seconds", duration)
		step(fmt.Sprintf("Left a %ds message", duration), "")
		publishMessage(db, publicURL(manager), box, boxName, message, "")
		oncall.Raise(db, box, boxName, message)
	}

	// Transcribe it, when the tenant transcribes every message.
	var trJob *models.AIJob
	if message.ID != 0 {
		var err error
		trJob, err = transcription.Enqueue(db, transcription.Request{TenantID: box.TenantID,
			SourceType: models.AISourceVoicemail, SourceID: message.ID, Trigger: models.AITriggerAutomatic})
		if err != nil {
			logger.WithError(err).Warn("Voicemail: could not queue the transcript")
		}
	}

	// Recount and light the MWI lamp
	s.syncBox(manager, box, domain)

	// Notify via WebSocket
	if manager.WSHub != nil {
		manager.NotifyCallEvent(box.TenantID, "voicemail_new", map[string]interface{}{
			"extension": box.Extension,
			"caller":    callerID,
			"duration":  duration,
		})
	}

	// Send email notification with .wav attachment (async), through the
	// global SMTP server, else the tenant's own if it enabled one.
	go func() {
		if !set.EmailNotify {
			return
		}
		var tenant models.Tenant
		db.Select("settings").First(&tenant, box.TenantID)
		mailer := manager.Email.ForTenant(tenant.Settings)
		if mailer == nil {
			return
		}
		// The mailbox's own "email to" address (set from the extension's
		// voicemail settings), else the email of the user linked to the
		// extension.
		emailAddr := box.Email
		if emailAddr == "" {
			var ext models.Extension
			if err := db.Where("extension = ? AND tenant_id = ?", box.Extension, box.TenantID).First(&ext).Error; err == nil && ext.UserID != nil {
				var user models.User
				if err := db.First(&user, *ext.UserID).Error; err == nil {
					emailAddr = user.Email
				}
			}
		}
		if emailAddr == "" {
			return
		}
		attach := ""
		if set.EmailAttach {
			attach = recordPath
		}
		note := "Listen to it from your phone or the portal."
		if attach != "" {
			note = "The recording is attached to this email."
		}
		// Wait a little for the transcript, so the email can carry it.
		transcript, summary, urgent := "", "", ""
		if trJob != nil && trJob.State == models.AIJobQueued {
			wait := time.Duration(models.TranscriptionSettingsFor(db, box.TenantID).EmailWaitSecs) * time.Second
			if m := transcription.WaitVoicemail(db, message.ID, wait); m != nil {
				transcript = models.TranscriptEmailBlock(m)
				summary, urgent = models.SummaryEmailBlock(db, m), models.UrgentEmailPrefix(db, m)
			}
		}
		subject, body := models.RenderEmail(db, box.TenantID, models.EmailVoicemail, map[string]string{
			"mailbox":          box.Extension,
			"mailbox_name":     boxName,
			"caller_name":      callerName,
			"caller_number":    callerID,
			"duration":         models.FormatDuration(duration),
			"duration_seconds": strconv.Itoa(duration),
			"attachment_note":  note,
			"transcript":       transcript,
			"summary":          summary,
			"urgent":           urgent,
		})
		err := mailer.Send(emailAddr, subject, body, attach)
		// "Delete after emailing" only when the recording went with the
		// email, so a message is never lost.
		if err == nil && set.DeleteAfterEmail && set.EmailAttach && message.ID != 0 && !oncall.HoldDelete(db, message.ID) {
			if db.Delete(&models.VoicemailMessage{}, message.ID).Error == nil {
				models.DeleteSummaries(db, models.AISourceVoicemail, message.ID)
				models.RemoveVoicemailFileIfUnused(db, recordPath)
				s.syncBox(manager, box, domain)
				logger.Info("Voicemail emailed and deleted")
			}
		}
	}()

	// Thank the caller
	conn.Execute("playback", "voicemail/vm-goodbye.wav", true)
	conn.Execute("hangup", "", false)
}

// ========== Voicemail Check (Full IVR) ==========

// Check runs the mailbox menu. An empty vc.Mailbox asks the caller which
// mailbox (*98); otherwise it is the caller's own (*97) or a given one.
func (s *Service) Check(conn *esl.Call, vc esl.VoicemailCall) {
	manager := s.Manager()
	if manager == nil {
		log.Error("Voicemail: manager not initialized")
		return
	}
	db := manager.DB
	logger := vmLogger(vc, "check")
	uuid, domain := vc.UUID, vc.Domain
	logger.Info("Voicemail: check")
	if moduleOff(conn, db, domain, logger) {
		return
	}
	conn.Execute("answer", "", true)

	mailbox := vc.Mailbox
	if mailbox == "" {
		mailbox = s.collectDigits(conn, uuid, "voicemail/vm-enter_id.wav", 1, 10, 5000)
	}
	// The caller owns the mailbox only if their phone or app signed in as
	// its extension; caller ID number is never enough.
	own := mailbox != "" && vc.AuthExtension != "" && mailbox == vc.AuthExtension

	box, err := findBox(db, domain, mailbox)
	if err != nil {
		logger.Warnf("No voicemail box %q", mailbox)
		conn.Execute("playback", "voicemail/vm-not_available.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	// --- PIN Authentication ---
	// Someone else's mailbox always needs its PIN; a box without one can
	// only be opened from its own extension.
	if box.Password == "" && !own {
		logger.Warn("Mailbox has no PIN; only its own extension may open it")
		conn.Execute("playback", "voicemail/vm-fail_auth.wav", true)
		conn.Execute("hangup", "", false)
		return
	}
	// No PIN from the mailbox's own phone only when both the feature code
	// and the mailbox's voicemail.pin_from_own_endpoint allow it.
	skipPIN := own && vc.SkipPINForOwn && models.VoicemailSettingsFor(db, box).SkipPINFromOwn
	if box.Password != "" && !skipPIN {
		authenticated := false
		for attempt := 0; attempt < maxPINAttempts && !gone(conn); attempt++ {
			pin := s.collectDigits(conn, uuid, "voicemail/vm-enter_pass.wav", 1, 10, 5000)
			if subtle.ConstantTimeCompare([]byte(pin), []byte(box.Password)) == 1 {
				authenticated = true
				break
			}
			conn.Execute("playback", "voicemail/vm-fail_auth.wav", true)
		}
		if !authenticated {
			logger.Warn("PIN auth failed after 3 attempts")
			conn.Execute("playback", "voicemail/vm-goodbye.wav", true)
			conn.Execute("hangup", "", false)
			return
		}
	}

	// --- Main Menu IVR ---
	s.mainMenu(conn, manager, uuid, box, domain, logger)
}

// mainMenu presents the main voicemail menu
func (s *Service) mainMenu(conn *esl.Call, manager *esl.Manager,
	uuid string, box *models.VoicemailBox, domain string, logger *log.Entry) {

	db := manager.DB

	for !gone(conn) {
		// Refresh message counts
		var newCount, savedCount int64
		db.Model(&models.VoicemailMessage{}).Where("box_id = ? AND is_new = true", box.ID).Count(&newCount)
		db.Model(&models.VoicemailMessage{}).Where("box_id = ? AND is_new = false AND deleted_at IS NULL", box.ID).Count(&savedCount)

		// Announce counts
		conn.Execute("playback", "voicemail/vm-you_have.wav", true)
		conn.Execute("say", fmt.Sprintf("en number pronounced %d", newCount), true)
		if newCount == 1 {
			conn.Execute("playback", "voicemail/vm-new.wav", true)
			conn.Execute("playback", "voicemail/vm-message.wav", true)
		} else {
			conn.Execute("playback", "voicemail/vm-new.wav", true)
			conn.Execute("playback", "voicemail/vm-messages.wav", true)
		}
		if savedCount > 0 {
			conn.Execute("say", fmt.Sprintf("en number pronounced %d", savedCount), true)
			conn.Execute("playback", "voicemail/vm-saved.wav", true)
			if savedCount == 1 {
				conn.Execute("playback", "voicemail/vm-message.wav", true)
			} else {
				conn.Execute("playback", "voicemail/vm-messages.wav", true)
			}
		}

		// Main menu prompt:
		// 1 = listen to new messages
		// 2 = listen to saved messages
		// 5 = greeting management
		// * = exit
		digit := s.menuKey(conn, menu(
			"voicemail/vm-listen_new", "1",
			"voicemail/vm-listen_saved", "2",
			"voicemail/vm-to_record_greeting", "5",
			"voicemail/vm-to_exit", "*"))

		switch digit {
		case "1":
			s.listenMessages(conn, manager, uuid, box, domain, true, logger)
		case "2":
			s.listenMessages(conn, manager, uuid, box, domain, false, logger)
		case "5":
			s.greetingMenu(conn, manager, uuid, box, domain, logger)
		case "*":
			conn.Execute("playback", "voicemail/vm-goodbye.wav", true)
			conn.Execute("hangup", "", false)
			return
		default:
			conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
		}
	}
}

// listenMessages plays messages and provides per-message DTMF controls
func (s *Service) listenMessages(conn *esl.Call, manager *esl.Manager,
	uuid string, box *models.VoicemailBox, domain string, isNew bool, logger *log.Entry) {

	db := manager.DB

	var messages []models.VoicemailMessage
	if isNew {
		db.Where("box_id = ? AND is_new = true", box.ID).Order("created_at ASC").Find(&messages)
	} else {
		db.Where("box_id = ? AND is_new = false AND deleted_at IS NULL", box.ID).Order("created_at ASC").Find(&messages)
	}

	if len(messages) == 0 {
		conn.Execute("playback", "voicemail/vm-you_have.wav", true)
		conn.Execute("say", "en number pronounced 0", true)
		conn.Execute("playback", "voicemail/vm-messages.wav", true)
		return
	}

	for i := 0; i < len(messages) && !gone(conn); i++ {
		msg := messages[i]

		// Announce message number and envelope info
		conn.Execute("playback", "voicemail/vm-message_number.wav", true)
		conn.Execute("say", fmt.Sprintf("en number pronounced %d", i+1), true)

		// Announce caller and timestamp
		if msg.CallerIDNumber != "" {
			conn.Execute("playback", "voicemail/vm-from.wav", true)
			conn.Execute("say", fmt.Sprintf("en number iterated %s", msg.CallerIDNumber), true)
		}
		conn.Execute("playback", "voicemail/vm-received.wav", true)
		conn.Execute("say", fmt.Sprintf("en current_date_time pronounced %d",
			msg.RecordedAt.Unix()), true)

		// Play message
		if fileExists(msg.FilePath) {
			conn.Execute("playback", msg.FilePath, true)
		}

		// Per-message DTMF menu
		// 1 = replay, 2 = save, 7 = delete, 8 = forward, 9 = return call, # = next
	msgMenu:
		for !gone(conn) {
			digit := s.menuKey(conn, menu(
				"voicemail/vm-listen_to_recording_again", "1",
				"voicemail/vm-save_recording", "2",
				"voicemail/vm-delete_recording", "7",
				"voicemail/vm-to_forward", "8",
				"voicemail/vm-return_call", "9",
				"voicemail/vm-play_next_message", "#"))

			switch digit {
			case "1": // Replay
				if fileExists(msg.FilePath) {
					conn.Execute("playback", msg.FilePath, true)
				}
				continue msgMenu

			case "2": // Save
				msg.MarkAsRead(db)
				s.syncBox(manager, box, domain)
				conn.Execute("playback", "voicemail/vm-saved.wav", true)
				break msgMenu

			case "7": // Delete
				db.Delete(&msg)
				models.DeleteSummaries(db, models.AISourceVoicemail, msg.ID)
				models.RemoveVoicemailFileIfUnused(db, msg.FilePath)
				s.syncBox(manager, box, domain)
				conn.Execute("playback", "voicemail/vm-deleted.wav", true)
				break msgMenu

			case "8": // Forward to another extension
				conn.Execute("playback", "voicemail/vm-forward_enter_ext.wav", true)
				fwdExt := s.collectDigits(conn, uuid, "silence_stream://500", 2, 8, 5000)
				if fwdExt != "" {
					s.forwardMessage(manager, &msg, fwdExt, box.TenantID, domain)
					conn.Execute("playback", "voicemail/vm-message_forwarded.wav", true)
				}
				break msgMenu

			case "9": // Return call
				conn.Execute("playback", "voicemail/vm-return_call.wav", true)
				if msg.CallerIDNumber != "" {
					conn.HandOff("transfer", fmt.Sprintf("%s XML %s", msg.CallerIDNumber, domain))
					return
				}
				break msgMenu

			case "#": // Next message
				if msg.IsNew {
					msg.MarkAsRead(db)
					s.syncBox(manager, box, domain)
				}
				break msgMenu

			default:
				conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
			}
		}
	}

	conn.Execute("playback", "voicemail/vm-no_more_messages.wav", true)
}

// ========== Greeting Management ==========

// greetingMenu manages greeting recordings
func (s *Service) greetingMenu(conn *esl.Call, manager *esl.Manager,
	uuid string, box *models.VoicemailBox, domain string, logger *log.Entry) {

	db := manager.DB

	for !gone(conn) {
		// 1 = record new greeting
		// 2 = listen to current greeting
		// 3 = delete greeting (use default)
		// * = return to main menu
		digit := s.menuKey(conn, menu(
			"voicemail/vm-to_record_greeting", "1",
			"voicemail/vm-listen_to_greeting", "2",
			"voicemail/vm-delete_greeting", "3",
			"voicemail/vm-to_exit", "*"))

		switch digit {
		case "1": // Record new greeting
			s.recordGreeting(conn, db, uuid, box, domain, logger)

		case "2": // Listen to current
			if box.GreetingPath != "" && fileExists(box.GreetingPath) {
				conn.Execute("playback", box.GreetingPath, true)
			} else {
				// No custom greeting: play the default one callers hear.
				conn.Execute("playback", "voicemail/vm-person.wav", true)
				conn.Execute("say", fmt.Sprintf("en number iterated %s", box.Extension), true)
				conn.Execute("playback", "voicemail/vm-not_available.wav", true)
			}

		case "3": // Delete greeting (use default)
			if box.GreetingPath != "" {
				os.Remove(box.GreetingPath)
				db.Model(box).Update("greeting_path", "")
				conn.Execute("playback", "voicemail/vm-deleted.wav", true)
			}

		case "*":
			return

		default:
			conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
		}
	}
}

// recordGreeting records a new greeting and keeps it only if the caller
// saves it. It records to a temporary file, so a bad take, "re-record" or
// "delete" never touches the greeting callers hear now.
func (s *Service) recordGreeting(conn *esl.Call, db *gorm.DB, uuid string,
	box *models.VoicemailBox, domain string, logger *log.Entry) {

	final := greetingPath(domain, box.Extension)
	tmp := filepath.Join(filepath.Dir(final), "greeting_new_"+uuid+".wav")
	os.MkdirAll(filepath.Dir(final), 0755)
	defer os.Remove(tmp)

	for attempt := 0; attempt < 3 && !gone(conn); attempt++ {
		conn.Execute("playback", "voicemail/vm-record_greeting.wav", true)
		conn.Execute("playback", "tone_stream://%(200,0,800)", true)
		conn.Execute("set", "playback_terminators=#", true)
		ev, err := conn.Execute("record", fmt.Sprintf("%s 60 100 5", tmp), true)
		if err != nil {
			return
		}
		if !hasAudio(ev, tmp) {
			logger.Info("Greeting recording empty, asking again")
			conn.Execute("playback", "voicemail/vm-too-small.wav", true)
			continue
		}

		switch s.menuKey(conn, menu(
			"voicemail/vm-listen_to_recording", "1",
			"voicemail/vm-save_recording", "2",
			"voicemail/vm-rerecord", "3")) {
		case "1": // listen, then save unless they re-record
			conn.Execute("playback", tmp, true)
			if s.menuKey(conn, menu("voicemail/vm-save_recording", "2", "voicemail/vm-rerecord", "3")) == "3" {
				continue
			}
			fallthrough
		case "2", "":
			if err := os.Rename(tmp, final); err != nil {
				logger.Errorf("Saving greeting: %v", err)
				return
			}
			db.Model(box).Update("greeting_path", final)
			conn.Execute("playback", "voicemail/vm-saved.wav", true)
			logger.Info("Greeting saved")
			return
		case "3":
			continue
		default:
			conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
		}
	}
}

// hasAudio reports whether a finished record produced at least half a
// second of audio (FreeSWITCH writes a 44-byte header even for nothing).
func hasAudio(ev *eventsocket.Event, path string) bool {
	if ms, err := strconv.Atoi(ev.Get("Variable_record_ms")); err == nil {
		return ms >= 500
	}
	info, err := os.Stat(path)
	return err == nil && info.Size() > 4044
}

// ========== MWI / BLF ==========

// MWI goes through esl.Manager.SendMWI (see syncBox).

// ========== Message Forwarding ==========

// forwardMessage copies a voicemail message to another extension's box
func (s *Service) forwardMessage(manager *esl.Manager, msg *models.VoicemailMessage, targetExt string, tenantID uint, domain string) {
	gdb := manager.DB

	var targetBox models.VoicemailBox
	if err := gdb.Where("extension = ? AND tenant_id = ? AND enabled = true",
		targetExt, tenantID).First(&targetBox).Error; err != nil {
		return
	}

	// Copy message record pointing to same file
	fwd := &models.VoicemailMessage{
		BoxID:          targetBox.ID,
		TenantID:       tenantID,
		CallerIDName:   msg.CallerIDName,
		CallerIDNumber: msg.CallerIDNumber,
		Duration:       msg.Duration,
		FilePath:       msg.FilePath, // Shared file reference
		FileSize:       msg.FileSize,
		RecordedAt:     msg.RecordedAt,
		IsNew:          true,
		ForwardedTo:    targetExt,
		ChannelUUID:    msg.ChannelUUID,
	}
	// A finished transcript goes with the copy: the audio is the same.
	if msg.TranscriptionStatus == models.AIJobDone {
		fwd.Transcription, fwd.TranscriptionStatus = msg.Transcription, msg.TranscriptionStatus
		fwd.TranscriptionLanguage, fwd.TranscriptionSegments = msg.TranscriptionLanguage, msg.TranscriptionSegments
		fwd.TranscribedAt = msg.TranscribedAt
	}
	if gdb.Create(fwd).Error == nil {
		name := models.ExtensionDisplayName(gdb, tenantID, targetBox.Extension)
		var from models.VoicemailBox
		gdb.Select("extension").First(&from, msg.BoxID)
		publishMessage(gdb, publicURL(manager), &targetBox, name, fwd, from.Extension)
		if name == "" {
			name = targetBox.Extension
		}
		oncall.Raise(gdb, &targetBox, name, fwd)
	}

	// Recount the target box and light its lamp
	s.syncBox(manager, &targetBox, domain)

	// Update original message
	gdb.Model(msg).Update("forwarded_to", targetExt)
}

// ========== DTMF Helpers ==========

// collectDigits plays a prompt and collects DTMF digits
func (s *Service) collectDigits(conn *esl.Call, uuid, prompt string,
	minDigits, maxDigits, timeoutMs int) string {

	cmd := fmt.Sprintf("%d %d 1 %d # %s silence_stream://250 digits \\d+ %d",
		minDigits, maxDigits, timeoutMs, prompt, timeoutMs)
	ev, err := conn.Execute("play_and_get_digits", cmd, true)
	if err != nil || ev == nil {
		return ""
	}
	result := strings.TrimSpace(ev.Get("Variable_digits"))
	if result == "_undef_" {
		return ""
	}
	return result
}

// menu builds a spoken menu from FreeSWITCH's stock voicemail fragments, as
// mod_voicemail does: "<phrase> press <key>" for each pair, one prompt.
func menu(pairs ...string) string {
	keys := map[string]string{"*": "digits/star", "#": "digits/pound"}
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		key := keys[pairs[i+1]]
		if key == "" {
			key = "digits/" + pairs[i+1]
		}
		parts = append(parts, pairs[i]+".wav", "voicemail/vm-press.wav", key+".wav")
	}
	return "file_string://" + strings.Join(parts, "!")
}

// menuKey plays a menu and returns the single key pressed (0-9, * or #),
// or "" on timeout. The caller can press during the menu. Unlike
// collectDigits, * and # are menu choices here, not terminators.
func (s *Service) menuKey(conn *esl.Call, prompt string) string {
	ev, err := conn.Execute("play_and_get_digits",
		fmt.Sprintf("1 1 1 5000 none %s silence_stream://250 menu_key ^[0-9*#]$ 5000", prompt), true)
	if err != nil {
		return ""
	}
	k := strings.TrimSpace(ev.Get("Variable_menu_key"))
	if k == "_undef_" {
		return ""
	}
	return k
}

// ========== Utility ==========

// recordingPath is where a new message is recorded, mod_voicemail style:
// <root>/<domain>/<mailbox>/msg_<uuid>.wav. domain is the caller's tenant
// domain and mailbox a box found in it, so neither is user-chosen text.
func recordingPath(domain, mailbox, uuid string) string {
	return filepath.Join(esl.MailboxDir(domain, mailbox), "msg_"+uuid+".wav")
}

// greetingPath is the mailbox's recorded greeting (mod_voicemail's name).
func greetingPath(domain, mailbox string) string {
	return filepath.Join(esl.MailboxDir(domain, mailbox), "greeting_1.wav")
}

// fileExists checks if a file exists
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
