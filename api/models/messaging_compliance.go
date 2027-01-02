package models

import "time"

// MessagingOptOut: a person (Peer) texted a stop word to one of the
// tenant's numbers. Sends from that number to them are refused until
// they text a start word.
type MessagingOptOut struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  uint      `json:"tenant_id" gorm:"not null;uniqueIndex:idx_opt_out"`
	Number    string    `json:"number" gorm:"size:32;not null;uniqueIndex:idx_opt_out"` // ours, E.164
	Peer      string    `json:"peer" gorm:"size:32;not null;uniqueIndex:idx_opt_out"`   // theirs, E.164
	Keyword   string    `json:"keyword" gorm:"size:16"`                                 // what they texted
}

// MessagingAutoReply remembers when an automatic reply last went from a
// number to a person, so replies can't loop with another auto-responder.
type MessagingAutoReply struct {
	ID         uint      `gorm:"primaryKey"`
	TenantID   uint      `gorm:"not null;uniqueIndex:idx_auto_reply"`
	Number     string    `gorm:"size:32;not null;uniqueIndex:idx_auto_reply"`
	Peer       string    `gorm:"size:32;not null;uniqueIndex:idx_auto_reply"`
	Kind       string    `gorm:"size:8;not null;uniqueIndex:idx_auto_reply"` // stop, start, help, missed
	LastSentAt time.Time `gorm:"not null"`
}

// MessagingSettings are a tenant's texting rules. With no row the
// defaults apply (DefaultMessagingSettings).
type MessagingSettings struct {
	ID          uint      `json:"-" gorm:"primaryKey"`
	UpdatedAt   time.Time `json:"updated_at"`
	TenantID    uint      `json:"-" gorm:"uniqueIndex;not null"`
	AutoReplies bool      `json:"auto_replies"`
	StopReply   string    `json:"stop_reply" gorm:"type:text"`
	StartReply  string    `json:"start_reply" gorm:"type:text"`
	HelpReply   string    `json:"help_reply" gorm:"type:text"`
}

// DefaultMessagingSettings are the replies a tenant gets until it sets
// its own; {name} is the tenant's name.
func DefaultMessagingSettings() MessagingSettings {
	return MessagingSettings{
		AutoReplies: true,
		StopReply:   "You won't get any more texts from {name} at this number. Reply START to get them again.",
		StartReply:  "You'll get texts from {name} at this number again. Reply STOP to stop them.",
		HelpReply:   "{name}: reply to this number to reach us. Reply STOP to stop texts. Message and data rates may apply.",
	}
}

// MessagingConnectorLog is one request between CallSign and a messaging
// connector: a send, or an inbound or status webhook. Only the last 100
// per connector are kept, and message text never is.
type MessagingConnectorLog struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	CreatedAt   time.Time `json:"created_at"`
	ConnectorID uint      `json:"connector_id" gorm:"index;not null"`
	Kind        string    `json:"kind" gorm:"size:8;not null"` // send, inbound, status
	HTTPStatus  int       `json:"http_status"`                 // the gateway's answer (send) or ours (webhooks); 0: no answer
	OK          bool      `json:"ok"`
	MS          int       `json:"ms"`
	From        string    `json:"from" gorm:"size:32"`
	To          string    `json:"to" gorm:"size:32"`
	ExternalID  string    `json:"external_id" gorm:"size:128"`
	Detail      string    `json:"detail" gorm:"size:500"` // the outcome or error
}
