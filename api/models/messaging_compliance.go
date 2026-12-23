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
	Kind       string    `gorm:"size:8;not null;uniqueIndex:idx_auto_reply"` // stop, start, help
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
