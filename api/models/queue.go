package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// QueueStrategy defines call distribution strategies (mod_callcenter's
// strategy param values)
type QueueStrategy string

const (
	QueueStrategyRingAll           QueueStrategy = "ring-all"
	QueueStrategyLongestIdle       QueueStrategy = "longest-idle-agent"
	QueueStrategyRoundRobin        QueueStrategy = "round-robin"
	QueueStrategyTopDown           QueueStrategy = "top-down"
	QueueStrategyAgentWithLeast    QueueStrategy = "agent-with-least-talk-time"
	QueueStrategyFewestCalls       QueueStrategy = "agent-with-fewest-calls"
	QueueStrategySequentially      QueueStrategy = "sequentially-by-agent-order"
	QueueStrategyRingProgressively QueueStrategy = "ring-progressively"
	QueueStrategyRandom            QueueStrategy = "random"
)

// AgentStatus defines agent availability states
type AgentStatus string

const (
	AgentStatusLoggedOut         AgentStatus = "Logged Out"
	AgentStatusAvailable         AgentStatus = "Available"
	AgentStatusAvailableOnDemand AgentStatus = "Available (On Demand)"
	AgentStatusOnBreak           AgentStatus = "On Break"
)

// AgentState defines agent call states
type AgentState string

const (
	AgentStateIdle      AgentState = "Idle"
	AgentStateWaiting   AgentState = "Waiting"
	AgentStateReceiving AgentState = "Receiving"
	AgentStateInCall    AgentState = "In a queue call"
)

// Queue represents a call center queue
type Queue struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Ownership
	TenantID  uint   `json:"tenant_id" gorm:"index;not null"`
	Name      string `json:"name" gorm:"not null"`
	Extension string `json:"extension" gorm:"index"` // Queue dial number

	// Strategy
	Strategy        QueueStrategy `json:"strategy" gorm:"default:'longest-idle-agent'"`
	MohSound        string        `json:"moh_sound"`        // Music on hold
	TimeBasedScore  string        `json:"time_based_score"` // queue, system
	TierRulesApply  bool          `json:"tier_rules_apply" gorm:"default:true"`
	TierRuleWaitSec int           `json:"tier_rule_wait_sec" gorm:"default:30"`

	// Timeouts
	MaxWaitTime                   int `json:"max_wait_time" gorm:"default:0"` // 0 = unlimited
	MaxWaitTimeNoAgent            int `json:"max_wait_time_no_agent" gorm:"default:90"`
	MaxWaitTimeNoAgentTimeReached int `json:"max_wait_time_no_agent_time_reached" gorm:"default:0"`

	// How long agents aren't offered another call, in seconds. FreeSWITCH
	// has one set per agent: see AgentTimings.
	WrapUpTime        int `json:"wrap_up_time" gorm:"default:10"`      // Seconds after call
	RejectDelayTime   int `json:"reject_delay_time" gorm:"default:60"` // After reject
	BusyDelayTime     int `json:"busy_delay_time" gorm:"default:60"`   // After busy
	NoAnswerDelayTime int `json:"no_answer_delay_time" gorm:"default:60"`
	MaxNoAnswer       int `json:"max_no_answer" gorm:"default:3"` // missed in a row before they go on break; 0 = never

	// Announcements
	JoinSound         string `json:"join_sound"`         // played once to each caller who joins
	AnnounceSound     string `json:"announce_sound"`     // Periodic announcement
	AnnounceFrequency int    `json:"announce_frequency"` // Seconds between
	AnnouncePosition  bool   `json:"announce_position" gorm:"default:true"`
	AnnounceWaitTime  bool   `json:"announce_wait_time" gorm:"default:false"`

	// Callback
	CallbackEnabled   bool `json:"callback_enabled" gorm:"default:false"`
	CallbackThreshold int  `json:"callback_threshold" gorm:"default:5"` // offered once this many callers are waiting; 0 = to everyone
	// CallbackCallerID is the tenant's number callbacks come from; "" is the
	// number the caller rang, else the tenant's fallback caller ID.
	CallbackCallerID      string `json:"callback_caller_id" gorm:"size:32"`
	CallbackInternational bool   `json:"callback_international" gorm:"default:false"` // may call numbers in other countries
	CallbackMaxAttempts   int    `json:"callback_max_attempts" gorm:"default:3"`
	CallbackRetryDelay    int    `json:"callback_retry_delay" gorm:"default:300"` // seconds between tries
	CallbackExpireHours   int    `json:"callback_expire_hours" gorm:"default:8"`  // given up when no agent was free in time

	// Callers ring the agent they last dealt with before they join.
	ReturningCallers `gorm:"embedded"`

	// SkillWait is how long a caller who needs a skill waits for someone with
	// it, in seconds, before the other agents are offered them too. 0 never
	// offers them to anyone else. See queue_skill.go.
	SkillWait int `json:"skill_wait" gorm:"not null;default:60"`

	// What callers are asked once their agent has hung up.
	QueueSurvey `gorm:"embedded"`

	// Exit destinations
	ExitAction      string `json:"exit_action"`      // destination type: hangup, voicemail, extension, queue, ring_group, ivr
	ExitDestination string `json:"exit_destination"` // number/mailbox/menu for ExitAction

	// AnswerWithin is the time callers should be answered in, in seconds. The
	// admins, and AlertEmails, are told when less than AlertShare percent of
	// today's calls were, or when someone waits longer than AlertWait seconds;
	// 0 turns either off. See services/alerts.
	AnswerWithin int    `json:"answer_within" gorm:"not null;default:20"`
	AlertShare   int    `json:"alert_share" gorm:"not null;default:0"`
	AlertWait    int    `json:"alert_wait" gorm:"not null;default:0"`
	AlertEmails  string `json:"alert_emails" gorm:"size:1000;not null;default:''"`

	// Status
	Enabled bool `json:"enabled" gorm:"default:true"`

	// Relations
	Agents []QueueAgent `json:"agents,omitempty" gorm:"foreignKey:QueueID"`
}

// BeforeCreate generates UUID
func (q *Queue) BeforeCreate(tx *gorm.DB) error {
	q.UUID = uuid.New()
	return nil
}

// QueueAgent represents an agent assigned to a queue (tier)
type QueueAgent struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Assignment
	QueueID     uint `json:"queue_id" gorm:"index;not null"`
	ExtensionID uint `json:"extension_id" gorm:"index"`
	TenantID    uint `json:"tenant_id" gorm:"index;not null"`

	// Agent identity (for callcenter_config)
	AgentName string `json:"agent_name" gorm:"not null"` // e.g., "1001@domain.com"
	Contact   string `json:"contact"`                    // Dial string

	// Tier settings
	TierLevel    int `json:"tier_level" gorm:"default:1"`    // 1 = highest priority
	TierPosition int `json:"tier_position" gorm:"default:1"` // Order within tier

	// Status (synced with FreeSWITCH)
	Status        AgentStatus `json:"status" gorm:"default:'Logged Out'"`
	State         AgentState  `json:"state" gorm:"default:'Idle'"`
	LastBridgeEnd *time.Time  `json:"last_bridge_end,omitempty"`
}

// SwitchLevel is the agent's tier level as mod_callcenter numbers it.
// mod_callcenter holds a tier back until the caller has waited level ×
// the queue's tier wait, so tier 1 (offered first) is its level 0, tier 2
// its level 1, and so on. Writing tier 1 as level 1 meant no agent was
// offered a call for the first 30 s.
func (a QueueAgent) SwitchLevel() int {
	if a.TierLevel <= 1 {
		return 0
	}
	return a.TierLevel - 1
}

// QueueMember represents a caller waiting in queue (runtime, not persisted)
type QueueMember struct {
	UUID           string    `json:"uuid"`
	QueueName      string    `json:"queue_name"`
	CallerIDName   string    `json:"caller_id_name"`
	CallerIDNumber string    `json:"caller_id_number"`
	JoinedAt       time.Time `json:"joined_at"`
	State          string    `json:"state"` // Waiting, Trying, Answered
	ServingAgent   string    `json:"serving_agent,omitempty"`
}

// QueueCallback represents a callback request from a caller in queue
type QueueCallback struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Queue reference
	QueueID  uint `json:"queue_id" gorm:"index;not null"`
	TenantID uint `json:"tenant_id" gorm:"index;not null"`

	// Caller info
	CallerNumber   string `json:"caller_number" gorm:"not null"`
	CallerName     string `json:"caller_name"`
	CallbackNumber string `json:"callback_number" gorm:"not null"` // E.164 (+…), or one of the tenant's extensions
	InboundNumber  string `json:"inbound_number"`                  // the tenant's number they rang, if any

	// Priority and SkillID are what the caller came to the queue with.
	Priority string `json:"priority" gorm:"size:16;not null;default:''"`
	SkillID  *uint  `json:"skill_id"`

	Status string `json:"status" gorm:"default:'pending';index"`
	Result string `json:"result" gorm:"size:255"` // how it ended, or how the last try went
	// CallUUID is the call of the current or last try.
	CallUUID string `json:"call_uuid" gorm:"size:64;index"`
	// NextAt is when a pending callback may be tried again, or when a call
	// under way is written off because nothing was heard of it.
	NextAt *time.Time `json:"next_at,omitempty"`
	// Unanswered is the hangup cause its call record gave for a try whose
	// worker hasn't reported it (it may be gone).
	Unanswered  string     `json:"-" gorm:"size:64"`
	RequestedAt time.Time  `json:"requested_at"`
	CalledAt    *time.Time `json:"called_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Attempts    int        `json:"attempts" gorm:"default:0"`
	MaxAttempts int        `json:"max_attempts" gorm:"default:3"`
}

// States of a callback. Pending, calling and connected are open; the rest
// are final.
const (
	CallbackPending   = "pending"   // waiting for a free agent, or for the next try
	CallbackCalling   = "calling"   // ringing them
	CallbackConnected = "connected" // they answered and are waiting for the agent
	CallbackCompleted = "completed" // they spoke to an agent
	CallbackFailed    = "failed"    // given up; Result says why
	CallbackExpired   = "expired"   // no agent was free in time
	CallbackCancelled = "cancelled" // an administrator took it off the list
)

// CallbackVar marks the call that rings someone back for a queue; its value
// is their number.
const CallbackVar = "queue_callback"

// SwitchQueueName is a queue's name as an argument to mod_callcenter:
// "name@domain", quoted when it has a space (arguments are split on
// spaces, so the queue "Sales Main" was looked up as "Sales"). Names saved
// before ValidQueueName may hold quotes, backslashes or control characters;
// those are left out, so the result is always a single argument.
func SwitchQueueName(name, domain string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || strings.ContainsRune(`'"\`, r) {
			return -1
		}
		return r
	}, name)
	if domain != "" {
		name += "@" + domain
	}
	if strings.Contains(name, " ") {
		return "'" + name + "'"
	}
	return name
}

// Estimates look at the last few answered calls, no older than this.
const (
	queueWaitWindow = time.Hour
	queueWaitCalls  = 10
)

// EstimatedQueueWait is how long the queue's last callers waited for an
// agent, on average: up to 10 calls answered from the last hour's. It is 0
// when there were none. Callers rung back don't count (see
// CallRecord.QueueWaitSec).
func EstimatedQueueWait(db *gorm.DB, tenantID uint, queue, domain string, now time.Time) time.Duration {
	var waits []int
	if err := db.Model(&CallRecord{}).
		Where("tenant_id = ? AND queue_name = ? AND queue_wait_sec IS NOT NULL AND start_time > ?",
			tenantID, queue+"@"+domain, now.Add(-queueWaitWindow)).
		Order("start_time DESC").Limit(queueWaitCalls).Pluck("queue_wait_sec", &waits).Error; err != nil || len(waits) == 0 {
		return 0
	}
	sum := 0
	for _, w := range waits {
		sum += w
	}
	return time.Duration(sum) * time.Second / time.Duration(len(waits))
}
