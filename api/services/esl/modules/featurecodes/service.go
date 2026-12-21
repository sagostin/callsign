package featurecodes

import (
	"callsign/models"
	"callsign/services/esl"
	"fmt"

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

	// Answer the call
	conn.Execute("answer", "", true)

	// The tenant is the one that owns the call's domain. (This used to
	// default to tenant 1, and the dialplan never sets tenant_id, so every
	// tenant's codes were looked up as tenant 1's.)
	var tenant models.Tenant
	if err := s.db.Where("domain = ?", domain).First(&tenant).Error; err != nil {
		logger.Warnf("Feature code from unknown domain %q", domain)
		conn.Execute("playback", "ivr/ivr-invalid_selection.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}
	tenantID := tenant.ID

	// Look up feature code (supports regex matching)
	fc, err := models.GetFeatureCode(s.db, tenantID, destNumber)
	if err != nil {
		logger.Warnf("Feature code not found: %s", destNumber)
		conn.Execute("playback", "ivr/ivr-invalid_selection.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// A code whose module is off for this tenant doesn't run. (The dialplan
	// also leaves it out; this covers a cached dialplan.)
	if mod, ok := models.ModuleForFeatureCodeAction(fc.Action); ok && !models.ModuleEnabled(s.db, tenantID, mod) {
		logger.Infof("Feature code %s: module %s is disabled for this tenant", fc.Code, mod)
		conn.Execute("playback", "voicemail/vm-not_available.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", true)
		return
	}

	// Get regex captures if any
	_, captures := fc.MatchesDialedNumber(destNumber)

	// Create execution context
	ctx := &ExecutionContext{
		Conn:        conn,
		FeatureCode: fc,
		CallerID:    callerID,
		CallerName:  callerName,
		DestNumber:  destNumber,
		Domain:      domain,
		TenantID:    tenantID,
		Captures:    captures,
		UUID:        uuid,
		DB:          s.db,
		Service:     s,
	}

	// Execute the feature code action
	s.executeFeatureCode(ctx)
}

// ExecutionContext holds all context for feature code execution
type ExecutionContext struct {
	Conn        *esl.Call
	FeatureCode *models.FeatureCode
	CallerID    string
	CallerName  string
	DestNumber  string // the digits dialled, for codes that read a capture
	Domain      string
	TenantID    uint
	Captures    map[string]string // Regex captures from code match
	UUID        string
	DB          *gorm.DB
	Service     *Service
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
		"code":   ctx.FeatureCode.Code,
		"action": ctx.FeatureCode.Action,
	})
	logger.Info("Executing feature code")

	switch ctx.FeatureCode.Action {
	case models.FCActionVoicemail:
		handleVoicemail(ctx)

	case models.FCActionCallForward:
		handleCallForward(ctx)

	case models.FCActionDND:
		handleDND(ctx)

	case models.FCActionCallFlowToggle:
		handleCallFlowToggle(ctx)

	case models.FCActionPark:
		handlePark(ctx)

	case models.FCActionParkSlot:
		handleParkSlot(ctx)

	case models.FCActionParkRetrieve:
		handleParkRetrieve(ctx)

	case models.FCActionPickup:
		handlePickup(ctx)

	case models.FCActionIntercom:
		handleIntercom(ctx)

	case models.FCActionPageGroup:
		handlePageGroup(ctx)

	case models.FCActionTransfer:
		handleTransfer(ctx)

	case models.FCActionWebhook:
		handleWebhook(ctx)

	case models.FCActionLua:
		handleLua(ctx)

	case models.FCActionRecord:
		handleRecord(ctx)

	case models.FCActionQueueLogin:
		handleQueueLogin(ctx)

	case models.FCActionQueueLogout:
		handleQueueLogout(ctx)

	case models.FCActionSpeedDial:
		handleSpeedDial(ctx)

	case models.FCActionConference:
		handleConference(ctx)

	case models.FCActionCustom:
		handleCustom(ctx)

	default:
		ctx.Conn.Execute("playback", "ivr/ivr-invalid_selection.wav", true)
	}

	ctx.Conn.Execute("hangup", "NORMAL_CLEARING", true)
}

// clearDirectoryCache clears the directory cache for a domain
func (s *Service) clearDirectoryCache(domain string) {
	manager := s.Manager()
	if manager != nil && manager.Client != nil {
		manager.Client.API(fmt.Sprintf("xml_flush_cache directory %s", domain))
	}
}

// clearDialplanCache clears the dialplan cache for a domain
func (s *Service) clearDialplanCache(domain string) {
	manager := s.Manager()
	if manager != nil && manager.Client != nil {
		manager.Client.API(fmt.Sprintf("xml_flush_cache dialplan %s", domain))
	}
}

// sendPresenceNotify sends a BLF presence update
func (s *Service) sendPresenceNotify(domain, user, state string) {
	manager := s.Manager()
	if manager != nil && manager.Client != nil {
		// Send presence event
		manager.Client.API(fmt.Sprintf(
			"presence in %s@%s|%s",
			user, domain, state,
		))
	}
}
