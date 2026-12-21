package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// IVRMenu represents an IVR/Auto-Attendant menu
type IVRMenu struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"not null"`

	// Extension to reach this IVR
	Extension string `json:"extension" gorm:"index"`

	// Greetings
	GreetLong     string `json:"greet_long"`     // Initial greeting audio
	GreetShort    string `json:"greet_short"`    // Short greeting on retry
	InvalidSound  string `json:"invalid_sound"`  // Invalid option audio
	ExitSound     string `json:"exit_sound"`     // Exit audio
	TransferSound string `json:"transfer_sound"` // Transfer confirmation

	// Timeouts & Limits
	Timeout        int `json:"timeout" gorm:"default:10"`            // Seconds to wait for input
	MaxFailures    int `json:"max_failures" gorm:"default:3"`        // Max invalid attempts
	MaxTimeouts    int `json:"max_timeouts" gorm:"default:3"`        // Max timeout attempts
	DigitLen       int `json:"digit_len" gorm:"default:4"`           // Max digits to collect
	InterDigitTime int `json:"inter_digit_time" gorm:"default:2000"` // ms between digits

	// Features
	DirectDial     bool   `json:"direct_dial" gorm:"default:false"` // Allow extension dialing
	Ringback       string `json:"ringback"`                         // Ringback tone
	CallerIDPrefix string `json:"caller_id_prefix"`                 // Prefix for caller ID

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`

	// Visual Flow Editor Data (stored as JSONB)
	FlowData IVRFlowData `json:"flow_data" gorm:"type:jsonb;default:'{}'"`

	// Relations
	Options []IVRMenuOption `json:"options,omitempty" gorm:"foreignKey:IVRMenuID"`
}

// IVRFlowData stores the visual editor graph (nodes + connections)
type IVRFlowData struct {
	Nodes       []IVRFlowNode       `json:"nodes"`
	Connections []IVRFlowConnection `json:"connections"`
}

// IVRFlowNode represents a node on the visual editor canvas
type IVRFlowNode struct {
	ID     string                 `json:"id"`
	Type   string                 `json:"type"` // gather, play_audio, play_tts, web_request, condition, extension, queue, ring_group, ivr_menu, voicemail, hangup, etc.
	Label  string                 `json:"label"`
	X      float64                `json:"x"`
	Y      float64                `json:"y"`
	Config map[string]interface{} `json:"config"` // Node-specific configuration
}

// IVRFlowConnection represents a connection between two nodes
type IVRFlowConnection struct {
	ID           string `json:"id"`
	SourceID     string `json:"sourceId"`
	TargetID     string `json:"targetId"`
	SourceOutput string `json:"sourceOutput"` // Output port name (match, timeout, invalid, next, true, false, etc.)
	Label        string `json:"label"`
}

// Value implements driver.Valuer for GORM JSONB storage
func (f IVRFlowData) Value() (driver.Value, error) {
	return json.Marshal(f)
}

// Scan implements sql.Scanner for GORM JSONB reading
func (f *IVRFlowData) Scan(value interface{}) error {
	if value == nil {
		*f = IVRFlowData{}
		return nil
	}
	b, ok := value.([]byte)
	if !ok {
		str, isStr := value.(string) // sqlite returns text
		if !isStr {
			return errors.New("type assertion to []byte failed for IVRFlowData")
		}
		b = []byte(str)
	}
	return json.Unmarshal(b, f)
}

// BeforeCreate generates UUID
func (m *IVRMenu) BeforeCreate(tx *gorm.DB) error {
	m.UUID = uuid.New()
	return nil
}

// IVRMenuOption represents a DTMF option in an IVR menu
type IVRMenuOption struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// Parent
	IVRMenuID uint `json:"ivr_menu_id" gorm:"index;not null"`
	TenantID  uint `json:"tenant_id" gorm:"index;not null"`

	// DTMF digit(s)
	Digits string `json:"digits" gorm:"not null"` // 1, 2, *, #, timeout, etc.

	// Action to execute
	Action      string `json:"action" gorm:"not null"` // transfer, ivr, voicemail, etc.
	ActionParam string `json:"action_param"`           // Destination/parameter

	// Display
	Description string `json:"description"`
	Order       int    `json:"order" gorm:"default:0"`

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// IVROptionAction constants
const (
	IVRActionTransfer  = "transfer"   // Transfer to extension
	IVRActionIVR       = "ivr"        // Go to another IVR
	IVRActionVoicemail = "voicemail"  // Send to voicemail
	IVRActionQueue     = "queue"      // Send to queue
	IVRActionRingGroup = "ring_group" // Send to ring group
	IVRActionPlayback  = "playback"   // Play audio
	IVRActionHangup    = "hangup"     // Hang up
	IVRActionRepeat    = "repeat"     // Repeat menu
	IVRActionExit      = "exit"       // Exit IVR
)

// TimeCondition represents time-based routing
type TimeCondition struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"not null"`

	// Extension to reach
	Extension string `json:"extension" gorm:"index"`

	// Schedule. Rules are OR'd time windows; the call goes to the match
	// destination when any rule matches. Weekdays/StartTime/EndTime are the
	// older single-window form, used only when Rules is empty.
	Rules     TimeRules     `json:"rules" gorm:"type:jsonb;default:'[]'"`
	Timezone  string        `json:"timezone" gorm:"default:'America/New_York'"`
	Weekdays  pq.Int32Array `json:"weekdays" gorm:"type:integer[]"` // 0=Sun, 1=Mon, etc.
	StartTime string        `json:"start_time"`                     // HH:MM
	EndTime   string        `json:"end_time"`                       // HH:MM

	// Holiday Override - links to HolidayList for override
	HolidayListID    *uint  `json:"holiday_list_id" gorm:"index"` // Optional link to HolidayList
	HolidayDestType  string `json:"holiday_dest_type"`            // extension, ivr, queue, etc.
	HolidayDestValue string `json:"holiday_dest_value"`           // Destination ID/number when holiday matches

	// Legacy: inline holiday dates (deprecated in favor of HolidayListID)
	Holidays pq.StringArray `json:"holidays" gorm:"type:text[]"` // YYYY-MM-DD dates

	// Destinations - using extension/feature code format
	MatchDestType    string `json:"match_dest_type"`  // extension, ivr, queue, etc.
	MatchDestValue   string `json:"match_dest_value"` // Destination extension/number
	NoMatchDestType  string `json:"nomatch_dest_type"`
	NoMatchDestValue string `json:"nomatch_dest_value"`

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID
func (t *TimeCondition) BeforeCreate(tx *gorm.DB) error {
	t.UUID = uuid.New()
	return nil
}

// TimeRule is one time window: days of the week (0=Sun … 6=Sat; empty means
// every day) and an HH:MM range (empty means all day).
type TimeRule struct {
	Weekdays  []int  `json:"weekdays"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
}

// TimeRules is a JSONB list of time windows.
type TimeRules []TimeRule

func (r TimeRules) Value() (driver.Value, error) {
	if r == nil {
		return "[]", nil
	}
	b, err := json.Marshal(r)
	return string(b), err
}

func (r *TimeRules) Scan(value interface{}) error {
	var b []byte
	switch v := value.(type) {
	case nil:
		*r = nil
		return nil
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("TimeRules: unsupported type %T", value)
	}
	return json.Unmarshal(b, r)
}

// EffectiveRules returns the windows to evaluate: Rules, or the single older
// window when Rules is empty.
func (t *TimeCondition) EffectiveRules() []TimeRule {
	if len(t.Rules) > 0 {
		return t.Rules
	}
	if len(t.Weekdays) == 0 && t.StartTime == "" && t.EndTime == "" {
		return nil
	}
	days := make([]int, len(t.Weekdays))
	for i, d := range t.Weekdays {
		days[i] = int(d)
	}
	return []TimeRule{{Weekdays: days, StartTime: t.StartTime, EndTime: t.EndTime}}
}

// CallFlow represents a multi-state toggle switch (day/night, or N custom states)
type CallFlow struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID    uint   `json:"tenant_id" gorm:"index;not null"`
	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`

	// Extension/feature code to toggle
	Extension   string `json:"extension" gorm:"index"`
	FeatureCode string `json:"feature_code"` // *30

	// Current state index (0 = first state, 1 = second, etc.)
	CurrentState int `json:"current_state" gorm:"default:0"`

	// Destinations array - minimum 2 states, can add more
	// Example: [{"label": "Day Mode", "dest_type": "ivr", "dest_value": "Main Menu"},
	//           {"label": "Night Mode", "dest_type": "voicemail", "dest_value": "100"}]
	Destinations CallFlowDestinations `json:"destinations" gorm:"type:jsonb;default:'[]'"`

	// Optional: Sound to play when toggling
	ToggleSound string `json:"toggle_sound"`

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// CallFlowDestination represents a single toggle state/destination
type CallFlowDestination struct {
	Label     string `json:"label"`      // e.g., "Day Mode", "Night Mode", "Holiday"
	DestType  string `json:"dest_type"`  // ivr, queue, ring_group, extension, voicemail, external
	DestValue string `json:"dest_value"` // The target value
	Sound     string `json:"sound"`      // Optional sound to play when entering this state
}

// CallFlowDestinations is a slice for JSONB storage
type CallFlowDestinations []CallFlowDestination

// GORM Value/Scan for CallFlowDestinations
func (d CallFlowDestinations) Value() (driver.Value, error) {
	return json.Marshal(d)
}

func (d *CallFlowDestinations) Scan(value interface{}) error {
	if value == nil {
		*d = CallFlowDestinations{}
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string: // sqlite returns JSON columns as text
		b = []byte(v)
	default:
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(b, d)
}

// BeforeCreate generates UUID
func (c *CallFlow) BeforeCreate(tx *gorm.DB) error {
	c.UUID = uuid.New()
	return nil
}

// Recording represents an audio file in the library
type Recording struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// File info
	Name        string `json:"name" gorm:"not null"`
	Description string `json:"description"`
	FilePath    string `json:"file_path" gorm:"not null"`
	FileName    string `json:"file_name"`
	FileSize    int64  `json:"file_size"`
	Duration    int    `json:"duration"` // seconds
	MimeType    string `json:"mime_type"`

	// Category
	Category string `json:"category"` // greeting, moh, ivr, prompt

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`
}

// BeforeCreate generates UUID
func (r *Recording) BeforeCreate(tx *gorm.DB) error {
	r.UUID = uuid.New()
	return nil
}

// NOTE: Contact model moved to chat.go with enhanced webhook/sync support
