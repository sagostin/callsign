package featurecodes

import (
	"callsign/models"
	"callsign/services/broadcast"
	"callsign/services/callrequest"
	"callsign/services/esl"
	"callsign/services/oncall"
	"callsign/services/wakeup"
	"fmt"
	"strings"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	ServiceName = "featurecodes"
)

// Service implements the feature code ESL module
type Service struct {
	*esl.BaseService
	db *gorm.DB
}

// New creates a new feature code service
func New(db *gorm.DB) *Service {
	return &Service{
		BaseService: esl.NewBaseService(ServiceName),
		db:          db,
	}
}

// Init initializes the feature code service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}
	log.Info("Feature codes service initialized")
	return nil
}

// Handle processes incoming feature code calls
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	// The dispatcher has already sent "connect"; ev is its reply.
	uuid := ev.Get("Unique-Id")
	callerID := ev.Get("Caller-Caller-Id-Number")
	destNumber := ev.Get("Caller-Destination-Number")
	domain := ev.Get("Variable_domain_name")
	callerName := ev.Get("Caller-Caller-Id-Name")

	logger := log.WithFields(log.Fields{
		"uuid":   uuid,
		"caller": callerID,
		"code":   destNumber,
		"domain": domain,
	})
	logger.Info("FeatureCodes: processing feature code")

	// myevents and linger are set up by esl.NewCall.

	// A code pressed during a call, on an extension's leg (models.InCallVars).
	// Whatever goes wrong, the two people are still talking, so the call
	// must not be hung up.
	inCallExt, inCallDomain, _ := strings.Cut(ev.Get("Variable_"+models.InCallExtVar), "@")
	peer := otherLeg(ev)
	inCall := inCallExt != "" && peer != ""
	if inCall {
		domain = inCallDomain
		// Lingering would keep the phone in a dead call for 10 seconds
		// after it has transferred it.
		conn.Send("nolinger")
	}
	refuse := func(prompt string) {
		conn.Execute("playback", prompt, true)
		if !inCall {
			conn.Execute("hangup", "NORMAL_CLEARING", true)
		}
	}

	// Answer the call
	conn.Execute("answer", "", true)

	// The tenant is the one that owns the call's domain. (This used to
	// default to tenant 1, and the dialplan never sets tenant_id, so every
	// tenant's codes were looked up as tenant 1's.)
	var tenant models.Tenant
	if err := s.db.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		logger.Warnf("Feature code from unknown domain %q", domain)
		refuse(promptCannotComplete)
		return
	}
	tenantID := tenant.ID

	// Who the caller really is: the extension their phone or app signed in
	// as. Caller ID number is chosen by the phone and can't be trusted.
	authExt, authUser := "", ""
	if realm := ev.Get("Variable_sip_auth_realm"); realm == "" || strings.EqualFold(realm, domain) {
		authUser = ev.Get("Variable_sip_auth_username")
		authExt = models.AuthenticatedExtension(s.db, tenantID, authUser)
	}

	// A message call placed on request.
	if token := ev.Get("Variable_" + callrequest.Var); token != "" {
		answerMessageCall(&ExecutionContext{Conn: conn, FeatureCode: &models.FeatureCode{}, Params: models.FeatureParams{},
			CallerID: callerID, Domain: domain, TenantID: tenantID, UUID: uuid, DB: s.db, Service: s}, token)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// A broadcast's recipient answered.
	if token := ev.Get("Variable_" + broadcast.Var); token != "" {
		answerBroadcastCall(&ExecutionContext{Conn: conn, FeatureCode: &models.FeatureCode{}, Params: models.FeatureParams{},
			CallerID: callerID, Domain: domain, TenantID: tenantID, UUID: uuid, DB: s.db, Service: s}, token)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// Someone on call answered about a new voice message.
	if token := ev.Get("Variable_" + oncall.Var); token != "" {
		answerOnCallAlert(&ExecutionContext{Conn: conn, FeatureCode: &models.FeatureCode{}, Params: models.FeatureParams{},
			CallerID: callerID, Domain: domain, TenantID: tenantID, UUID: uuid, DB: s.db, Service: s}, token)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// The answered leg of a scheduled call the worker placed.
	if token := ev.Get("Variable_" + wakeup.Var); token != "" {
		answerScheduledCall(&ExecutionContext{Conn: conn, FeatureCode: &models.FeatureCode{}, Params: models.FeatureParams{},
			CallerID: callerID, Domain: domain, TenantID: tenantID, UUID: uuid, DB: s.db, Service: s}, token)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// A paging group dialled by its own number (the dialplan sets
	// page_group_uuid).
	if pg := ev.Get("Variable_page_group_uuid"); pg != "" {
		var group models.PageGroup
		if s.db.Where("tenant_id = ? AND uuid = ? AND enabled = ?", tenantID, pg, true).First(&group).Error != nil {
			conn.Execute("playback", promptCannotComplete, true)
			conn.Execute("hangup", "NORMAL_CLEARING", true)
			return
		}
		pageGroup(&ExecutionContext{Conn: conn, FeatureCode: &models.FeatureCode{Code: destNumber},
			Params: models.FeatureParams{}, CallerID: callerID, CallerName: callerName, AuthExt: authExt,
			AuthUser: authUser, DestNumber: destNumber, Domain: domain, TenantID: tenantID, UUID: uuid,
			DB: s.db, Service: s}, &group)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// Look up feature code (supports regex matching)
	var key *lampKey
	if _, _, isKey := models.SplitLamp(destNumber); isKey && !inCall {
		if key = pressedLampKey(s.db, tenantID, destNumber, authExt); key == nil {
			logger.Info("Lamp key pressed: nothing to do for this caller")
			refuse(promptCannotComplete)
			return
		}
		if key.Dial != "" {
			conn.HandOff("transfer", fmt.Sprintf("%s XML %s", key.Dial, domain))
			return
		}
	}

	speedPrefix, speedDial := "", (*models.SpeedDialEntry)(nil)
	if !inCall && key == nil {
		speedPrefix, speedDial = models.SpeedDialFor(s.db, tenantID, destNumber)
	}
	var fc *models.FeatureCode
	var err error
	if key != nil {
		fc = key.Code
	} else if speedDial != nil {
		fc = speedDialCode(s.db, tenantID, speedPrefix)
	} else if inCall {
		// The leg still has the number of its call, not the code.
		fc = &models.FeatureCode{}
		err = s.db.Where("tenant_id = ? AND uuid = ? AND enabled = ?", tenantID, ev.Get("Variable_feature_code_uuid"), true).First(fc).Error
	} else {
		fc, err = models.GetFeatureCode(s.db, tenantID, destNumber)
	}
	if err != nil {
		logger.Warnf("Feature code not found: %s", destNumber)
		refuse(promptCannotComplete)
		return
	}

	// Codes saved before typed functions are read as their typed form.
	fnKey, params := fc.TypedFunction()
	if key != nil {
		fnKey, params = key.Function, key.Params
	}
	if speedDial != nil {
		fnKey, params = models.FnSpeedDial, models.FeatureParams{"target": "slot"}
	}
	if fn, ok := models.LookupFeatureFunction(fnKey); ok {
		fc.Action = fn.Action
	}

	// A code whose module is off for this tenant doesn't run. (The dialplan
	// also leaves it out; this covers a cached dialplan.)
	if mod, ok := featureModule(fc, fnKey); ok && !models.ModuleEnabled(s.db, tenantID, mod) {
		logger.Infof("Feature code %s: module %s is disabled for this tenant", fc.Code, mod)
		refuse(promptCannotComplete)
		return
	}

	// Get regex captures if any
	_, captures := fc.MatchesDialedNumber(destNumber)

	// Create execution context
	ctx := &ExecutionContext{
		Conn:        conn,
		FeatureCode: fc,
		Function:    fnKey,
		Params:      params,
		CallerID:    callerID,
		CallerName:  callerName,
		AuthExt:     authExt,
		AuthUser:    authUser,
		DestNumber:  destNumber,
		Domain:      domain,
		TenantID:    tenantID,
		ReferredBy:  ev.Get("Variable_sip_h_referred-by"),
		Captures:    captures,
		SpeedDial:   speedDial,
		UUID:        uuid,
		DB:          s.db,
		Service:     s,
	}

	if inCall {
		// A leg that was rung has no sign-in of its own to go by.
		ctx.AuthExt, ctx.InCall, ctx.Peer = inCallExt, true, peer
		ctx.Consulting = ev.Get("Variable_"+models.InCallConsultVar) != ""
		ctx.handedOff = true
	}

	// Execute the feature code action
	s.executeFeatureCode(ctx)
}

// ExecutionContext holds all context for feature code execution
type ExecutionContext struct {
	Conn        *esl.Call
	FeatureCode *models.FeatureCode
	Function    string               // typed function key ("" = legacy)
	Params      models.FeatureParams // its settings, never nil
	CallerID    string
	CallerName  string
	AuthExt     string // extension the caller's endpoint signed in as; "" if none
	AuthUser    string // the SIP username it signed in with (d_<mac> for a device)
	DestNumber  string // the digits dialled, for codes that read a capture
	Domain      string
	TenantID    uint
	ReferredBy  string                 // Referred-By header, when a phone transferred the call here
	Captures    map[string]string      // Regex captures from code match
	SpeedDial   *models.SpeedDialEntry // the speed dial entry dialled, if any
	UUID        string
	DB          *gorm.DB
	Service     *Service

	// InCall: the code was pressed during a call with the leg Peer, by the
	// extension AuthExt.
	InCall bool
	Peer   string
	// Consulting: the leg is on the second call of an attended transfer.
	Consulting bool

	// handedOff: the handler transferred the call to the dialplan (go to,
	// speed dial, *67…), so it must not be hung up after.
	handedOff bool
}

// transferTo sends the call on to dest in the tenant's dialplan, as if
// the caller had dialled it, and keeps it up after the handler returns.
func (ctx *ExecutionContext) transferTo(dest string) {
	ctx.handedOff = true
	ctx.Conn.HandOff("transfer", fmt.Sprintf("%s XML %s", dest, ctx.Domain))
}

// speedDialCode is the feature code a speed dial list runs under: the one
// with its prefix, so profiles that turn that code off cover the list, or
// a stand-in for a list with a prefix of its own.
func speedDialCode(db *gorm.DB, tenantID uint, prefix string) *models.FeatureCode {
	var fc models.FeatureCode
	if db.Where("tenant_id = ? AND code = ? AND action = ? AND enabled = ?", tenantID, prefix, models.FCActionSpeedDial, true).
		First(&fc).Error == nil {
		return &fc
	}
	return &models.FeatureCode{Code: prefix, Action: models.FCActionSpeedDial}
}

// GetCapture returns a captured value from regex match
func (ctx *ExecutionContext) GetCapture(name string) string {
	if ctx.Captures == nil {
		return ""
	}
	return ctx.Captures[name]
}

// executeFeatureCode routes to the appropriate handler
func (s *Service) executeFeatureCode(ctx *ExecutionContext) {
	logger := log.WithFields(log.Fields{
		"code":     ctx.FeatureCode.Code,
		"action":   ctx.FeatureCode.Action,
		"function": ctx.Function,
	})
	logger.Info("Executing feature code")
	what := ""
	if f, ok := models.LookupFeatureFunction(ctx.Function); ok {
		what = f.Label
	}
	models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepFeatureCode, "Feature code "+ctx.FeatureCode.Code, what)

	// The caller's extension profile can turn codes off.
	if ctx.AuthExt != "" {
		var me models.Extension
		if ctx.DB.Where("tenant_id = ? AND extension = ?", ctx.TenantID, ctx.AuthExt).First(&me).Error == nil &&
			!models.FeatureCodeAllowed(ctx.DB, &me, ctx.FeatureCode.ID) {
			logger.WithField("ext", ctx.AuthExt).Info("Feature code turned off by the extension's profile")
			models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Not allowed to use "+ctx.FeatureCode.Code, "turned off in the extension's profile")
			ctx.Conn.Execute("playback", promptNotAuthorized, true)
			return
		}
	}

	if ctx.Params == nil {
		ctx.Params = models.FeatureParams{}
	}
	if h, ok := functionHandlers[ctx.Function]; ok {
		h(ctx)
	} else {
		switch ctx.FeatureCode.Action {
		case models.FCActionLua:
			handleLua(ctx)
		default:
			ctx.Conn.Execute("playback", promptCannotComplete, true)
		}
	}

	// A call handed to the dialplan carries on there; hanging up here
	// used to end it as soon as the transfer started.
	if !ctx.handedOff {
		ctx.Conn.Execute("hangup", "NORMAL_CLEARING", true)
	}
}

// clearDirectoryCache drops cached directory entries after a code changed an
// extension's settings: the API's for the extension and the tenant's phones
// and apps (they may sign in under their own names), and FreeSWITCH's.
func (s *Service) clearDirectoryCache(domain, extension string) {
	manager := s.Manager()
	if manager == nil {
		return
	}
	if models.FlushDirectory != nil && manager.DB != nil {
		users := []string{extension}
		tenant := manager.DB.Model(&models.Tenant{}).Select("id").Where("domain = ?", domain)
		for _, m := range []interface{}{&models.Device{}, &models.ClientRegistration{}} {
			var own []string
			manager.DB.Model(m).Where("tenant_id IN (?) AND registration_user <> ''", tenant).Pluck("registration_user", &own)
			users = append(users, own...)
		}
		models.FlushDirectory(domain, users)
	}
	if manager.Client != nil {
		manager.Client.API("xml_flush_cache")
	}
}

// clearDialplanCache clears the dialplan cache for a domain
func (s *Service) clearDialplanCache(domain string) {
	manager := s.Manager()
	if manager != nil && manager.Client != nil {
		manager.Client.API(fmt.Sprintf("xml_flush_cache dialplan %s", domain))
	}
}

// functionHandlers runs each typed feature function.
var functionHandlers = map[string]func(*ExecutionContext){
	models.FnVoicemailCheck:     handleVoicemail,
	models.FnVoicemailDeposit:   handleVoicemail,
	models.FnCallForwardSet:     handleCallForward,
	models.FnDNDSet:             handleDND,
	models.FnCallFlowToggle:     handleCallFlowToggle,
	models.FnParkAuto:           handlePark,
	models.FnParkSlot:           handleParkSlot,
	models.FnParkRetrieve:       handleParkRetrieve,
	models.FnPickupGroup:        handlePickup,
	models.FnPickupDirected:     handlePickup,
	models.FnIntercom:           handleIntercom,
	models.FnPageGroup:          handlePageGroup,
	models.FnRecordingSet:       handleRecord,
	models.FnQueueLogin:         handleQueueLogin,
	models.FnQueueLogout:        handleQueueLogout,
	models.FnQueueToggle:        handleQueueToggle,
	models.FnDirectory:          handleDirectory,
	models.FnSpeedDial:          handleSpeedDial,
	models.FnCallerIDBlock:      handleCallerIDBlock,
	models.FnCallerIDShow:       handleCallerIDShow,
	models.FnCallReturn:         handleCallReturn,
	models.FnMonitorListen:      handleMonitor,
	models.FnMonitorWhisper:     handleMonitor,
	models.FnMonitorBarge:       handleMonitor,
	models.FnHotDeskLogin:       handleHotDeskLogin,
	models.FnFollowMeSet:        handleFollowMe,
	models.FnHotDeskLogout:      handleHotDeskLogout,
	models.FnConferenceJoin:     handleConference,
	models.FnGoTo:               handleGoTo,
	models.FnAudioTest:          handleAudioTest,
	models.FnRecordingCall:      handleInCallRecord,
	models.FnTransferBlind:      handleInCallTransfer,
	models.FnTransferAttended:   handleInCallTransfer,
	models.FnCustomDialplan:     handleCustom,
	models.FnWebhook:            handleWebhook,
	models.FnIntegrationRequest: handleIntegrationRequest,
	models.FnScheduleWakeup:     handleScheduleWakeup,
}

// featureModule is the capability module a code belongs to: its
// function's module, else its action's.
func featureModule(fc *models.FeatureCode, fnKey string) (models.ModuleKey, bool) {
	if fn, ok := models.LookupFeatureFunction(fnKey); ok && fn.Module != "" {
		return fn.Module, true
	}
	return models.ModuleForFeatureCodeAction(fc.Action)
}
