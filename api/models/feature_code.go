package models

import (
	"callsign/services/esl/route"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// FeatureCodeAction defines the action type for a feature code
type FeatureCodeAction string

const (
	FCActionVoicemail      FeatureCodeAction = "voicemail"
	FCActionCallForward    FeatureCodeAction = "call_forward"
	FCActionDND            FeatureCodeAction = "dnd"
	FCActionCallFlowToggle FeatureCodeAction = "call_flow_toggle"
	FCActionTransfer       FeatureCodeAction = "transfer"
	FCActionPark           FeatureCodeAction = "park"
	FCActionParkSlot       FeatureCodeAction = "park_slot"     // Park to specific slot
	FCActionParkRetrieve   FeatureCodeAction = "park_retrieve" // Retrieve from specific slot
	FCActionPickup         FeatureCodeAction = "pickup"
	FCActionIntercom       FeatureCodeAction = "intercom"
	FCActionPageGroup      FeatureCodeAction = "page_group"
	FCActionSpeedDial      FeatureCodeAction = "speed_dial"
	FCActionRecord         FeatureCodeAction = "record"
	FCActionQueueLogin     FeatureCodeAction = "queue_login"
	FCActionQueueLogout    FeatureCodeAction = "queue_logout"
	FCActionQueueToggle    FeatureCodeAction = "queue_toggle"
	FCActionDirectory      FeatureCodeAction = "directory"
	FCActionWakeup         FeatureCodeAction = "wakeup"
	FCActionCallerIDBlock  FeatureCodeAction = "caller_id_block"
	FCActionCallerIDShow   FeatureCodeAction = "caller_id_show"
	FCActionCallReturn     FeatureCodeAction = "call_return"
	FCActionMonitor        FeatureCodeAction = "monitor" // eavesdrop, whisper, barge
	FCActionHotDesk        FeatureCodeAction = "hot_desk"
	FCActionFollowMe       FeatureCodeAction = "follow_me"
	FCActionConference     FeatureCodeAction = "conference"
	FCActionAudioTest      FeatureCodeAction = "audio_test" // echo, hold music, tone
	FCActionCustom         FeatureCodeAction = "custom"
	FCActionWebhook        FeatureCodeAction = "webhook"
	FCActionLua            FeatureCodeAction = "lua"
)

// FeatureCode represents a configurable feature code
// These can be global (system_admin only) or tenant-specific
type FeatureCode struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership - null TenantID means global (system admin only)
	TenantID *uint `json:"tenant_id" gorm:"index"`

	// Code definition
	Code        string            `json:"code" gorm:"index;not null"` // e.g., "*55", "*70"
	CodeRegex   string            `json:"code_regex,omitempty"`       // Regex pattern, e.g., "^\*70(\d+)$" for *70[slot]
	Name        string            `json:"name" gorm:"not null"`
	Description string            `json:"description,omitempty"`
	Action      FeatureCodeAction `json:"action" gorm:"not null"`

	// Function is the typed feature this code runs (feature_functions.go),
	// with its options in Params. When set, it decides Action, and the
	// handler reads Params, never the digits or ActionData. Empty for codes
	// that still use the legacy Action/ActionData handling.
	Function string        `json:"function,omitempty" gorm:"size:64;index"`
	Params   FeatureParams `json:"params" gorm:"type:jsonb;default:'{}'"`

	// Optional extension alias (e.g., ext 700 for park)
	Extension string `json:"extension,omitempty" gorm:"index"`

	// Ordering for dialplan matching (lower = higher priority)
	Order int `json:"order" gorm:"default:100"`

	// Context for dialplan
	Context string `json:"context" gorm:"default:'default'"`

	// Action data (depends on action type)
	ActionData   string `json:"action_data,omitempty"`   // JSON or dial string
	ActionParams string `json:"action_params,omitempty"` // Additional params JSON

	// For park action
	ParkLotName  string `json:"park_lot_name,omitempty"`           // Named parking lot
	ParkTimeout  int    `json:"park_timeout,omitempty"`            // Seconds until a parked call goes back (0 = the tenant's setting)
	ParkAnnounce bool   `json:"park_announce" gorm:"default:true"` // Announce slot number

	// For webhook action
	WebhookURL    string `json:"webhook_url,omitempty"`
	WebhookMethod string `json:"webhook_method,omitempty"` // GET, POST

	// For custom/lua action
	LuaScript string `json:"lua_script,omitempty"`

	// For transfer action
	TransferDest    string `json:"transfer_dest,omitempty"`
	TransferContext string `json:"transfer_context,omitempty"`

	// For group actions (pickup, page)
	GroupID *uint `json:"group_id,omitempty"`

	// Requires PIN?
	RequirePIN bool   `json:"require_pin" gorm:"default:false"`
	PIN        string `json:"-"` // Never expose

	// BLF hint for presence
	BLFHint string `json:"blf_hint,omitempty"` // e.g., "park+*70${slot}@${domain}"

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID and validates
func (fc *FeatureCode) BeforeCreate(tx *gorm.DB) error {
	fc.UUID = uuid.New()
	return fc.Validate()
}

// BeforeUpdate validates before update
func (fc *FeatureCode) BeforeUpdate(tx *gorm.DB) error {
	return fc.Validate()
}

// Validate checks feature code validity
func (fc *FeatureCode) Validate() error {
	// Validate code format (must start with * or #, or be a regex)
	if fc.CodeRegex == "" {
		if len(fc.Code) < 2 {
			return errors.New("feature code must be at least 2 characters")
		}
		if fc.Code[0] != '*' && fc.Code[0] != '#' {
			return errors.New("feature code must start with * or #")
		}
	}

	// Validate regex if provided
	if fc.CodeRegex != "" {
		if _, err := regexp.Compile(fc.CodeRegex); err != nil {
			return errors.New("invalid code_regex pattern: " + err.Error())
		}
	}

	return fc.normalizeFunction()
}

// MaxRequestWaitMS is the longest a caller waits for a request's answer.
const MaxRequestWaitMS = 8000

// normalizeFunction checks a typed code's params against its function and
// fills in defaults. The function decides the action, so the two can't
// disagree.
func (fc *FeatureCode) normalizeFunction() error {
	if fc.Function == "" {
		// A code sent the old way (action + action_data) is stored typed.
		fnKey, params := fc.TypedFunction()
		if fnKey == "" {
			return nil
		}
		fc.Function, fc.Params = fnKey, params
	}
	fn, ok := LookupFeatureFunction(fc.Function)
	if !ok {
		return fmt.Errorf("unknown feature function %q", fc.Function)
	}
	params, err := fn.NormalizeParams(fc.Params)
	if err != nil {
		return err
	}
	fc.Params = params
	fc.Action = fn.Action
	fc.ActionData = ""
	if !hasCaptureGroup(fc.CodeRegex) {
		for _, p := range fn.Params {
			if p.Type != ParamEnum || !capturingValues[params[p.Key]] || !p.visible(params) {
				continue
			}
			opt := params[p.Key]
			for _, o := range p.Options {
				if o.Value == opt {
					opt = o.Label
				}
			}
			return fmt.Errorf(`"%s: %s" needs a pattern with a capture group for the digits after the code, e.g. ^\%s(\d+)$`,
				p.Label, opt, fc.Code)
		}
	}
	switch fn.Key {
	case FnTransferBlind, FnTransferAttended, FnRecordingCall:
		if err := fc.checkInCall(); err != nil {
			return err
		}
	case FnCustomDialplan:
		var tenantID uint
		if fc.TenantID != nil {
			tenantID = *fc.TenantID
		}
		if err := CheckCustomCommands(params["commands"], "", tenantID); err != nil {
			return err
		}
	case FnIntegrationRequest:
		if params["mode"] == "wait" {
			if ms, _ := strconv.Atoi(params["timeout_ms"]); ms < 500 || ms > MaxRequestWaitMS {
				return fmt.Errorf("The wait is 500 to %d ms", MaxRequestWaitMS)
			}
		}
	case FnWebhook:
		u := strings.ToLower(params["url"])
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return errors.New("URL must start with http:// or https://")
		}
	}
	return nil
}

// MailboxFromCapture returns the first regex capture of dialed, or "".
func (fc *FeatureCode) MailboxFromCapture(dialed string) string {
	if fc.CodeRegex == "" {
		return ""
	}
	re, err := regexp.Compile(fc.CodeRegex)
	if err != nil {
		return ""
	}
	m := re.FindStringSubmatch(dialed)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// MatchesDialedNumber checks if a dialed number matches this feature code
func (fc *FeatureCode) MatchesDialedNumber(dialed string) (bool, map[string]string) {
	captures := make(map[string]string)

	// First try regex match
	if fc.CodeRegex != "" {
		re, err := regexp.Compile(fc.CodeRegex)
		if err != nil {
			return false, nil
		}
		matches := re.FindStringSubmatch(dialed)
		if matches != nil {
			// Store captures
			for i, name := range re.SubexpNames() {
				if i > 0 && name != "" && i < len(matches) {
					captures[name] = matches[i]
				}
			}
			// Also store numbered captures
			for i := 1; i < len(matches); i++ {
				captures[string(rune('0'+i))] = matches[i]
			}
			return true, captures
		}
	}

	// Exact match
	if fc.Code == dialed {
		return true, captures
	}

	// Extension alias match
	if fc.Extension != "" && fc.Extension == dialed {
		return true, captures
	}

	return false, nil
}

// DialplanExpression is the destination_number regex for this code: CodeRegex
// when set, else the code matched literally. A bare code like "*82" is not a
// valid regex (FreeSWITCH logs a compile error and the condition never
// matches), so it is quoted and anchored.
func (fc *FeatureCode) DialplanExpression() string {
	if fc.CodeRegex != "" {
		return fc.CodeRegex
	}
	return "^" + regexp.QuoteMeta(fc.Code) + "$"
}

// ToDialplanXML generates FreeSWITCH dialplan XML for this feature code
func (fc *FeatureCode) ToDialplanXML(domain string) string {
	return `<extension name="` + xmlAttr(fc.Name) + `" continue="false">
  <condition field="destination_number" expression="` + xmlAttr(fc.DialplanExpression()) + `">
    <action application="set" data="feature_code_uuid=` + fc.UUID.String() + `"/>
` + route.SocketActions(route.FeatureCodes, "    ") + `  </condition>
</extension>`
}

// GetFeatureCode looks up a feature code for a specific tenant.
// No global fallback — all codes are per-tenant.
func GetFeatureCode(db *gorm.DB, tenantID uint, code string) (*FeatureCode, error) {
	var codes []FeatureCode
	db.Where("tenant_id = ? AND enabled = ?", tenantID, true).
		Order("\"order\" ASC").
		Find(&codes)

	for _, candidate := range codes {
		if matches, _ := candidate.MatchesDialedNumber(code); matches {
			return &candidate, nil
		}
	}

	return nil, gorm.ErrRecordNotFound
}

// ListFeatureCodes returns all feature codes for a specific tenant.
// No global fallback — all codes are per-tenant.
func ListFeatureCodes(db *gorm.DB, tenantID uint) ([]FeatureCode, error) {
	var codes []FeatureCode
	err := db.Where("tenant_id = ?", tenantID).
		Order("\"order\" ASC").
		Find(&codes).Error
	return codes, err
}

// =====================
// Park Slot Management
// =====================

// ParkSlot represents a call parking slot
type ParkSlot struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UpdatedAt time.Time `json:"updated_at"`

	// Ownership
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Domain   string `json:"domain" gorm:"index;not null"`

	// Slot info
	SlotNumber int    `json:"slot_number" gorm:"not null"`
	LotName    string `json:"lot_name" gorm:"default:'default'"`
	Extension  string `json:"extension,omitempty"` // e.g., *5701 for slot 01

	// Current state
	IsOccupied bool      `json:"is_occupied" gorm:"default:false"`
	CallUUID   string    `json:"call_uuid,omitempty"`
	ParkedBy   string    `json:"parked_by,omitempty"` // Extension that parked
	ParkedAt   time.Time `json:"parked_at,omitempty"`
	Timeout    int       `json:"timeout"` // Seconds before it goes back to ParkedBy (0 = never)
	// ReturnAt is when it goes back; nil when it doesn't.
	ReturnAt *time.Time `json:"return_at,omitempty"`
	// SelfParked: the leg in the slot is the parker's own (see parking.go).
	SelfParked bool `json:"self_parked" gorm:"not null;default:false"`

	// Caller info
	CallerIDName   string `json:"caller_id_name,omitempty"`
	CallerIDNumber string `json:"caller_id_number,omitempty"`

	// BLF
	BLFState string `json:"blf_state" gorm:"default:'idle'"` // idle, parked
}

// TableName for ParkSlot
func (ParkSlot) TableName() string {
	return "park_slots"
}

// GetSlotByNumber gets a specific parking slot
func GetSlotByNumber(db *gorm.DB, tenantID uint, slotNumber int, lotName string) (*ParkSlot, error) {
	var slot ParkSlot
	if lotName == "" {
		lotName = "default"
	}

	err := db.Where("tenant_id = ? AND lot_name = ? AND slot_number = ?", tenantID, lotName, slotNumber).
		First(&slot).Error

	return &slot, err
}

// EnsureParkSlots creates parking slots for a domain if they don't exist
func EnsureParkSlots(db *gorm.DB, tenantID uint, domain string, count int, startNumber int) error {
	for i := 0; i < count; i++ {
		slotNum := startNumber + i
		var existing ParkSlot
		err := db.Where("tenant_id = ? AND slot_number = ? AND lot_name = ?", tenantID, slotNum, "default").
			First(&existing).Error

		if err == gorm.ErrRecordNotFound {
			slot := &ParkSlot{
				TenantID:   tenantID,
				Domain:     domain,
				SlotNumber: slotNum,
				LotName:    "default",
				Extension:  "*57" + fmt.Sprintf("%02d", slotNum),
			}
			if err := db.Create(slot).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// =====================
// Presence / BLF
// =====================

// PresenceState represents the BLF/presence state of an extension
type PresenceState string

const (
	PresenceIdle      PresenceState = "idle"
	PresenceRinging   PresenceState = "ringing"
	PresenceBusy      PresenceState = "busy"
	PresenceOnHold    PresenceState = "onhold"
	PresenceDND       PresenceState = "dnd"
	PresenceOffline   PresenceState = "offline"
	PresenceParked    PresenceState = "parked"
	PresenceAvailable PresenceState = "available"
)

// ExtensionPresence represents the current presence/BLF state of an extension
type ExtensionPresence struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UpdatedAt time.Time `json:"updated_at"`

	// Identity
	TenantID    uint   `json:"tenant_id" gorm:"index;not null"`
	ExtensionID uint   `json:"extension_id" gorm:"uniqueIndex;not null"`
	Extension   string `json:"extension" gorm:"index;not null"`

	// Presence state
	State         PresenceState `json:"state" gorm:"default:'offline'"`
	StatusMessage string        `json:"status_message,omitempty"`

	// Call info (when busy/ringing)
	CurrentCallUUID string `json:"current_call_uuid,omitempty"`
	CallerIDName    string `json:"caller_id_name,omitempty"`
	CallerIDNumber  string `json:"caller_id_number,omitempty"`
	Direction       string `json:"direction,omitempty"` // inbound/outbound

	// Features
	DND           bool `json:"dnd" gorm:"default:false"`
	CallForwarded bool `json:"call_forwarded" gorm:"default:false"`
	Registered    bool `json:"registered" gorm:"default:false"`

	// Last activity
	LastRegistration time.Time `json:"last_registration,omitempty"`
	LastCall         time.Time `json:"last_call,omitempty"`
}

// UpdatePresence updates the presence state for an extension
func UpdatePresence(db *gorm.DB, tenantID uint, extension string, state PresenceState) error {
	return db.Model(&ExtensionPresence{}).
		Where("tenant_id = ? AND extension = ?", tenantID, extension).
		Updates(map[string]interface{}{
			"state":      state,
			"updated_at": time.Now(),
		}).Error
}

// GetPresence gets the current presence for an extension
func GetPresence(db *gorm.DB, tenantID uint, extension string) (*ExtensionPresence, error) {
	var p ExtensionPresence
	err := db.Where("tenant_id = ? AND extension = ?", tenantID, extension).First(&p).Error
	return &p, err
}

// NotifyPresenceChange sends a NOTIFY for BLF subscription
// This should be called whenever presence changes
func NotifyPresenceChange(db *gorm.DB, tenantID uint, extension string, state PresenceState) error {
	// Update DB
	if err := UpdatePresence(db, tenantID, extension, state); err != nil {
		return err
	}

	// The actual SIP NOTIFY would be sent via ESL:
	// event PRESENCE_IN 'proto=sip|status=...|...'
	// This is handled by the ESL manager

	return nil
}

// xmlAttr escapes s for use inside a double-quoted XML attribute.
func xmlAttr(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// CheckFeatureCodeOwned checks that what a code's options name (a request
// code's connector, the number a caller ID code shows) is the tenant's
// own; it returns why not, or "".
func CheckFeatureCodeOwned(db *gorm.DB, tenantID uint, fc *FeatureCode) string {
	switch fc.Function {
	case FnIntegrationRequest:
		var n int64
		db.Model(&Connector{}).Where("id = ? AND tenant_id = ?", fc.Params["connector"], tenantID).Count(&n)
		if n == 0 {
			return "Choose one of this tenant's connectors"
		}
	case FnCallerIDShow:
		if !TenantHasNumber(db, tenantID, fc.Params["show"]) {
			return "Choose one of this tenant's phone numbers to show"
		}
	}
	return ""
}

// TenantHasNumber reports whether number, as it is stored, is one of the
// tenant's phone numbers.
func TenantHasNumber(db *gorm.DB, tenantID uint, number string) bool {
	var n int64
	db.Model(&Destination{}).Where("tenant_id = ? AND destination_number = ?", tenantID, number).Count(&n)
	return number != "" && n > 0
}

// FeatureCodesUsingConnector lists the codes of a tenant that send to a
// connector.
func FeatureCodesUsingConnector(db *gorm.DB, tenantID, connectorID uint) []string {
	var codes []FeatureCode
	db.Where("tenant_id = ? AND function = ?", tenantID, FnIntegrationRequest).Find(&codes)
	var out []string
	want := strconv.FormatUint(uint64(connectorID), 10)
	for _, fc := range codes {
		if fc.Params["connector"] == want {
			out = append(out, fc.Code)
		}
	}
	return out
}
