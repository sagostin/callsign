package callcontrol

import (
	"callsign/models"
	"callsign/services/esl"
	"strings"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Automatic call recording.
//
// A call is recorded when the tenant has the recording module and any of:
// the extension being called has RecordInbound, the calling extension has
// RecordOutbound, or the channel carries record_session=true (set by the
// dialplan for an inbound number with recording on). Those flags are the
// effective ones, with the tenant's default (recording.automatic) in them.
// A call to a ring group or queue rings no one extension, so the tenant's
// default decides for it.

// shouldRecord is the recording decision. With the module off nothing is
// recorded, whatever the extension or number says.
func shouldRecord(moduleOn bool, callee, caller *models.Extension, recordSession bool) bool {
	if !moduleOn {
		return false
	}
	return recordSession ||
		(callee != nil && callee.RecordsReceived()) ||
		(caller != nil && caller.RecordsMade())
}

// recordingRequest describes a call about to be bridged.
type recordingRequest struct {
	TenantID      uint
	Domain        string
	CallUUID      string
	Direction     string // inbound, outbound, local
	CallerNumber  string
	CallerName    string
	CalleeNumber  string
	Callee        *models.Extension // extension being called, if any
	Caller        *models.Extension // calling extension, if any
	RecordSession bool
	Group         bool // a ring group or queue is being called
	Now           time.Time
}

// planRecording decides whether the call is recorded and, if so, stores its
// CallRecording row and returns it. It returns nil when the call isn't
// recorded, or already has a recording (a transferred call bridged again
// keeps the recording it has). One made on demand doesn't count: it only has
// part of the call.
func planRecording(db *gorm.DB, r recordingRequest) (*models.CallRecording, error) {
	if r.CallUUID == "" {
		return nil, nil
	}
	// An extension profile's recording permission overrides the
	// extension's own record flags.
	r.Callee, r.Caller = models.WithEffectiveRecording(db, r.Callee), models.WithEffectiveRecording(db, r.Caller)
	if !shouldRecord(models.ModuleEnabled(db, r.TenantID, models.ModuleRecording), r.Callee, r.Caller,
		r.RecordSession || r.Group && models.TenantRecordsReceived(db, r.TenantID)) {
		return nil, nil
	}
	var existing int64
	if err := db.Model(&models.CallRecording{}).Where("call_uuid = ? AND trigger <> ?", r.CallUUID, models.RecordingOnDemand).Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, nil
	}
	if models.RecordingStorageFull(db, r.TenantID) {
		log.WithFields(log.Fields{"uuid": r.CallUUID, "tenant": r.TenantID}).Warn("Recording: not recorded, the tenant's storage is full")
		models.LogCallStep(db, r.TenantID, r.CallUUID, models.StepRecording, "Not recorded: recording storage is full", "")
		return nil, nil
	}

	now := r.Now
	if now.IsZero() {
		now = time.Now()
	}
	path := models.CallRecordingPath(r.Domain, r.CallUUID, now)
	retention := models.RecordingRetentionDays(db, r.TenantID)

	rec := &models.CallRecording{
		TenantID:      r.TenantID,
		CallUUID:      r.CallUUID,
		Direction:     r.Direction,
		CallerNumber:  r.CallerNumber,
		CallerName:    r.CallerName,
		CalleeNumber:  r.CalleeNumber,
		StartTime:     now,
		FileName:      r.CallUUID + ".wav",
		FilePath:      path,
		FileFormat:    "wav",
		SampleRate:    8000,
		Channels:      2,
		StorageType:   "local",
		RetentionDays: retention,
		ExpiresAt:     now.AddDate(0, 0, retention),
		Trigger:       models.RecordingAutomatic,
		Notes:         "auto",
	}
	// The extension whose setting asked for the recording; the callee wins.
	switch {
	case r.Callee != nil && (r.Callee.RecordsReceived() || r.Caller == nil):
		rec.ExtensionID = &r.Callee.ID
	case r.Caller != nil:
		rec.ExtensionID = &r.Caller.ID
	}
	if r.Callee != nil && rec.CalleeName == "" {
		rec.CalleeName = r.Callee.EffectiveCallerIDName
	}
	if err := db.Create(rec).Error; err != nil {
		return nil, err
	}
	return rec, nil
}

// recordIfNeeded starts recording the call before a bridge when the tenant
// and the extensions involved ask for it. callee is the extension being
// called (nil for a ring group or an outside number); calleeNumber is what
// is being dialed. Call it before every bridge: it records a call once.
func (s *Service) recordIfNeeded(ctx *callContext, callee *models.Extension, calleeNumber string) {
	s.record(ctx, callee, calleeNumber, false)
}

// recordGroupIfNeeded is recordIfNeeded for a call to a ring group.
func (s *Service) recordGroupIfNeeded(ctx *callContext, number string) {
	s.record(ctx, nil, number, true)
}

func (s *Service) record(ctx *callContext, callee *models.Extension, calleeNumber string, group bool) {
	tenantID := ctx.tenantID
	if callee != nil {
		tenantID = callee.TenantID
	}
	direction := "local"
	switch {
	case ctx.callDirection == "inbound":
		direction = "inbound"
	case callee == nil && !group:
		direction = "outbound"
	}
	startRecording(ctx.conn, s.Manager(), ctx.db, ctx.logger, recordingRequest{
		TenantID:      tenantID,
		Domain:        ctx.domain,
		CallUUID:      ctx.uuid,
		Direction:     direction,
		CallerNumber:  ctx.callerID,
		CallerName:    ctx.callerName,
		CalleeNumber:  calleeNumber,
		Callee:        callee,
		Caller:        s.callerExtension(ctx),
		RecordSession: ctx.recordSession,
		Group:         group,
	})
}

// RecordQueueCall starts recording a caller about to join a queue, when the
// tenant, the inbound number or the calling extension asks for it. Only what
// is said once an agent answers is recorded. ev has the caller's variables.
func RecordQueueCall(conn *esl.Call, m *esl.Manager, tenantID uint, domain, number string, ev *eventsocket.Event) {
	r := recordingRequest{
		TenantID:      tenantID,
		Domain:        domain,
		CallUUID:      ev.Get("Unique-Id"),
		Direction:     "local",
		CallerNumber:  ev.Get("Caller-Caller-Id-Number"),
		CallerName:    ev.Get("Caller-Caller-Id-Name"),
		CalleeNumber:  number,
		RecordSession: ev.Get("Variable_record_session") == "true",
		Group:         true,
	}
	if ev.Get("Variable_call_direction") == "inbound" {
		r.Direction = "inbound"
	}
	if number := ev.Get("Variable_" + models.CallbackVar); number != "" {
		// The queue rang them back: the call's caller ID is the tenant's.
		r.Direction, r.CallerNumber, r.CallerName = "outbound", number, ""
	}
	r.Caller = callingExtension(m.DB, domain, ev.Get("Variable_user_name"), r.CallerNumber, r.Direction)
	startRecording(conn, m, m.DB, log.WithFields(log.Fields{"uuid": r.CallUUID, "queue": number}), r)
}

// startRecording records the call if planRecording says so.
func startRecording(conn *esl.Call, m *esl.Manager, db *gorm.DB, logger *log.Entry, r recordingRequest) {
	rec, err := planRecording(db, r)
	if err != nil {
		logger.WithError(err).Error("Recording: failed to store recording")
		return
	}
	if rec == nil {
		return
	}

	// Stereo like the directory's record_stereo. record_session needs media,
	// so on a caller that hasn't been answered it would pre-answer them;
	// instead it starts when the call is answered (execute_on_answer). A
	// caller who is already answered (sent here from an IVR, say) is
	// recorded straight away.
	conn.Execute("set", "RECORD_STEREO=true", true)
	conn.Execute("set", "RECORD_BRIDGE_REQ=true", true)
	conn.Execute("set", "recording_follow_transfer=true", true)
	conn.Execute("set", "record_path="+rec.FilePath, true)
	app, data := "set", "execute_on_answer=record_session "+rec.FilePath
	if channelAnswered(m, r.CallUUID) {
		app, data = "record_session", rec.FilePath
	}
	if _, err := conn.Execute(app, data, true); err != nil {
		logger.WithError(err).Error("Recording: record_session failed, dropping recording")
		db.Unscoped().Delete(rec)
		return
	}
	logger.WithField("path", rec.FilePath).Info("Recording: call is being recorded")
}

// channelAnswered asks FreeSWITCH whether the channel has been answered. The
// state is a field of the channel, not a variable uuid_getvar can read.
func channelAnswered(m *esl.Manager, uuid string) bool {
	if m == nil || m.Client == nil {
		return false
	}
	out, err := m.Client.API("uuid_dump " + uuid)
	return err == nil && dumpAnswered(out)
}

func dumpAnswered(dump string) bool {
	for _, l := range strings.Split(dump, "\n") {
		if v, ok := strings.CutPrefix(l, "Answer-State:"); ok {
			return strings.TrimSpace(v) == "answered"
		}
	}
	return false
}

// lookupExtension finds an enabled extension in the call's domain.
func (s *Service) lookupExtension(ctx *callContext, number string) *models.Extension {
	var ext models.Extension
	if err := ctx.db.
		Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
		Where("tenants.domain = ? AND extensions.extension = ? AND extensions.enabled = ?", ctx.domain, number, true).
		First(&ext).Error; err != nil {
		return nil
	}
	return &ext
}

// callerExtension returns the calling extension, if the call comes from one.
// The authenticated user (user_name) is trusted; the caller ID number only
// for calls that didn't come in from outside.
func (s *Service) callerExtension(ctx *callContext) *models.Extension {
	if ctx.callerExt != nil || ctx.callerLooked {
		return ctx.callerExt
	}
	ctx.callerLooked = true
	direction := ctx.callDirection
	ctx.callerExt = callingExtension(ctx.db, ctx.domain, ctx.userName, ctx.callerID, direction)
	return ctx.callerExt
}

func callingExtension(db *gorm.DB, domain, userName, callerID, direction string) *models.Extension {
	number := userName
	if number == "" && direction != "inbound" {
		number = callerID
	}
	if number == "" {
		return nil
	}
	var ext models.Extension
	if err := db.
		Joins("JOIN tenants ON tenants.id = extensions.tenant_id").
		Where("tenants.domain = ? AND extensions.extension = ?", domain, number).
		First(&ext).Error; err != nil {
		return nil
	}
	return &ext
}
