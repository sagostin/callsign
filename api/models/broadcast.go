package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BroadcastStatus is where a campaign is.
type BroadcastStatus string

const (
	BroadcastStatusDraft     BroadcastStatus = "draft"
	BroadcastStatusScheduled BroadcastStatus = "scheduled" // starts itself at ScheduledAt
	BroadcastStatusRunning   BroadcastStatus = "running"
	BroadcastStatusPaused    BroadcastStatus = "paused" // by a person, or by the worker (see Note)
	BroadcastStatusCompleted BroadcastStatus = "completed"
)

// How a recipient's call went.
const (
	BroadcastPending  = "pending" // not called yet, or waiting for another try
	BroadcastCalling  = "calling"
	BroadcastAnswered = "answered"
	BroadcastBusy     = "busy"
	BroadcastNoAnswer = "no_answer"
	BroadcastFailed   = "failed"
	BroadcastSkipped  = "skipped" // opted out, or stopped by a call block
)

// Limits on a campaign.
const (
	MaxBroadcastRecipients = 10000
	MaxBroadcastConcurrent = 50
	MaxBroadcastRetries    = 5
	MaxBroadcastSay        = 500
)

// BroadcastCampaign calls a list of people and plays them a message.
type BroadcastCampaign struct {
	ID          uint            `json:"id" gorm:"primaryKey"`
	TenantID    uint            `json:"tenant_id" gorm:"index"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Status      BroadcastStatus `json:"status" gorm:"index;default:draft"`
	// Note says why the worker paused the campaign.
	Note string `json:"note"`

	// The message: a sound the tenant can play (IVR audio reference), or
	// text to speak.
	Play string `json:"play"`
	Say  string `json:"say"`

	CallerID        string `json:"caller_id"`   // one of the tenant's numbers
	CallerName      string `json:"caller_name"` // empty is the tenant's name
	ConcurrentLimit int    `json:"concurrent_limit" gorm:"default:5"`
	Timeout         int    `json:"timeout" gorm:"default:30"`       // seconds each call rings
	RetryAttempts   int    `json:"retry_attempts" gorm:"default:0"` // more tries when nobody answers
	RetryDelay      int    `json:"retry_delay" gorm:"default:300"`  // seconds between tries
	// International lets the campaign call other countries.
	International bool `json:"international"`
	// Calls are only placed between these times (HH:MM, the tenant's time
	// zone); empty is any time.
	WindowStart  string `json:"window_start"`
	WindowEnd    string `json:"window_end"`
	WeekdaysOnly bool   `json:"weekdays_only"`
	// OptOut offers "press 9 to stop getting these calls" after the message.
	OptOut bool `json:"opt_out"`

	ScheduledAt *time.Time `json:"scheduled_at"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`
}

// BroadcastRecipient is one number a campaign calls, and how it went.
type BroadcastRecipient struct {
	ID         uint `json:"id" gorm:"primaryKey"`
	TenantID   uint `json:"-" gorm:"index;not null"`
	CampaignID uint `json:"-" gorm:"not null;uniqueIndex:idx_broadcast_recipient;index:idx_broadcast_due"`
	// Number is E.164, or one of the tenant's extensions.
	Number   string `json:"number" gorm:"not null;uniqueIndex:idx_broadcast_recipient"`
	Status   string `json:"status" gorm:"not null;index:idx_broadcast_due"`
	Attempts int    `json:"attempts"`
	Result   string `json:"result"` // the last try, in words
	OptedOut bool   `json:"opted_out"`
	// NextAt is when a pending recipient may be tried again; while calling
	// it is a lease, after which the call is taken as lost.
	NextAt     *time.Time `json:"next_at"`
	CallUUID   string     `json:"call_uuid" gorm:"index"`
	StartedAt  *time.Time `json:"started_at"`
	AnsweredAt *time.Time `json:"answered_at"`
	EndedAt    *time.Time `json:"ended_at"`
	DurationS  int        `json:"duration_s"`
}

// BroadcastOptOut is a number that asked not to get a tenant's broadcasts.
type BroadcastOptOut struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	CreatedAt  time.Time `json:"created_at"`
	TenantID   uint      `json:"-" gorm:"not null;uniqueIndex:idx_broadcast_opt_out"`
	Number     string    `json:"number" gorm:"not null;uniqueIndex:idx_broadcast_opt_out"`
	CampaignID uint      `json:"campaign_id"` // the call they pressed 9 on; 0 = added by hand
}

// AddBroadcastOptOut stops a tenant's broadcasts to number.
func AddBroadcastOptOut(db *gorm.DB, tenantID uint, number string, campaignID uint) error {
	return db.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&BroadcastOptOut{TenantID: tenantID, Number: number, CampaignID: campaignID}).Error
}

// Editable reports whether the campaign's settings and list can change.
func (c *BroadcastCampaign) Editable() bool {
	switch c.Status {
	case BroadcastStatusRunning, BroadcastStatusCompleted:
		return false
	}
	return true
}

// InWindow reports whether calls may be placed at now, which is in the
// tenant's time zone.
func (c *BroadcastCampaign) InWindow(now time.Time) bool {
	if c.WeekdaysOnly && (now.Weekday() == time.Saturday || now.Weekday() == time.Sunday) {
		return false
	}
	if c.WindowStart == "" || c.WindowEnd == "" {
		return true
	}
	hm := now.Format("15:04")
	return hm >= c.WindowStart && hm < c.WindowEnd
}

var broadcastName = regexp.MustCompile(`^[^\x00-\x1f\x7f'",{}\[\]\\|^$<>]*$`)

func validHHMM(s string) bool {
	t, err := time.Parse("15:04", s)
	return err == nil && t.Format("15:04") == s
}

// Validate checks the settings a client sends (not the list).
func (c *BroadcastCampaign) Validate(db *gorm.DB) error {
	c.Name, c.Say = strings.TrimSpace(c.Name), strings.TrimSpace(c.Say)
	c.Play, c.CallerID, c.CallerName = strings.TrimSpace(c.Play), strings.TrimSpace(c.CallerID), strings.TrimSpace(c.CallerName)
	switch {
	case c.Name == "":
		return errors.New("give the broadcast a name")
	case c.Play != "" && c.Say != "":
		return errors.New("choose a recording or text to speak, not both")
	case len(c.Say) > MaxBroadcastSay:
		return fmt.Errorf("the message is up to %d characters", MaxBroadcastSay)
	case len(c.CallerName) > 60 || !broadcastName.MatchString(c.CallerName):
		return errors.New("the caller name is up to 60 characters, without quotes, commas or brackets")
	case c.ConcurrentLimit < 1 || c.ConcurrentLimit > MaxBroadcastConcurrent:
		return fmt.Errorf("calls at once must be 1 to %d", MaxBroadcastConcurrent)
	case c.Timeout < 10 || c.Timeout > 120:
		return errors.New("ring time must be 10 to 120 seconds")
	case c.RetryAttempts < 0 || c.RetryAttempts > MaxBroadcastRetries:
		return fmt.Errorf("more tries must be 0 to %d", MaxBroadcastRetries)
	case c.RetryDelay < 60 || c.RetryDelay > 86400:
		return errors.New("the wait between tries must be 1 minute to 24 hours")
	case (c.WindowStart == "") != (c.WindowEnd == ""):
		return errors.New("calling hours need a start and an end")
	case c.WindowStart != "" && (!validHHMM(c.WindowStart) || !validHHMM(c.WindowEnd)):
		return errors.New("calling hours are times like 09:00")
	case c.WindowStart != "" && c.WindowStart >= c.WindowEnd:
		return errors.New("calling hours must end after they start")
	}
	if err := ValidateIVRAudio(db, c.TenantID, c.Play); err != nil {
		return err
	}
	if c.CallerID != "" && !OwnsNumber(db, c.TenantID, c.CallerID) {
		return errors.New("the caller ID must be one of your numbers")
	}
	return nil
}

// OwnsNumber reports whether n is one of the tenant's enabled numbers.
func OwnsNumber(db *gorm.DB, tenantID uint, n string) bool {
	var count int64
	db.Model(&Destination{}).Where("tenant_id = ? AND destination_number = ? AND enabled = ?", tenantID, n, true).Count(&count)
	return count > 0
}

var (
	e164RE       = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	recipientSep = regexp.MustCompile(`[\r\n,;]+`)
	punctuation  = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "", "\t", "", "\u00a0", "")
)

// IsE164 reports whether n is a full international number.
func IsE164(n string) bool { return e164RE.MatchString(n) }

// BroadcastNumbers reads a list of recipients: outside numbers become
// E.164, the tenant's extensions stay as they are and repeats go. An
// error names the entries that can't be called.
func BroadcastNumbers(db *gorm.DB, tenantID uint, entries []string, international bool) ([]string, error) {
	var exts []string
	db.Model(&Extension{}).Where("tenant_id = ?", tenantID).Pluck("extension", &exts)
	isExt := map[string]bool{}
	for _, e := range exts {
		isExt[e] = true
	}
	country := TenantCountry(db, tenantID)
	out, seen := []string{}, map[string]bool{}
	var bad []string
	badCount := 0
	refuse := func(entry, why string) {
		if badCount++; len(bad) < 5 {
			if r := []rune(entry); len(r) > 40 {
				entry = string(r[:40]) + "…"
			}
			bad = append(bad, entry+" "+why)
		}
	}
	for _, line := range entries {
		for _, entry := range recipientSep.Split(line, -1) {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			n := entry
			if !isExt[n] {
				n = country.ToE164(punctuation.Replace(entry))
				switch {
				case country.IsEmergency(n) || country.IsEmergency(punctuation.Replace(entry)):
					refuse(entry, "is an emergency number")
					continue
				case !IsE164(n):
					refuse(entry, "isn't a phone number or one of your extensions")
					continue
				case !international && country.IsInternational(n):
					refuse(entry, "is in another country (turn on international calls to include it)")
					continue
				}
			}
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if badCount > 0 {
		msg := strings.Join(bad, "; ")
		if badCount > len(bad) {
			msg += fmt.Sprintf("; and %d more", badCount-len(bad))
		}
		return nil, errors.New(msg)
	}
	if len(out) > MaxBroadcastRecipients {
		return nil, fmt.Errorf("a broadcast can call up to %d numbers; this list has %d", MaxBroadcastRecipients, len(out))
	}
	return out, nil
}

// SetBroadcastRecipients makes numbers the campaign's list. People already
// called keep their result and aren't called again; ones not called yet
// that left the list are dropped.
func SetBroadcastRecipients(tx *gorm.DB, c *BroadcastCampaign, numbers []string) error {
	var have []BroadcastRecipient
	if err := tx.Select("id", "number", "status").Where("campaign_id = ?", c.ID).Find(&have).Error; err != nil {
		return err
	}
	want, known := map[string]bool{}, map[string]bool{}
	for _, n := range numbers {
		want[n] = true
	}
	var gone []uint
	for _, r := range have {
		known[r.Number] = true
		if !want[r.Number] && r.Status == BroadcastPending {
			gone = append(gone, r.ID)
		}
	}
	for len(gone) > 0 {
		n := min(len(gone), 500)
		if err := tx.Where("id IN ? AND status = ?", gone[:n], BroadcastPending).Delete(&BroadcastRecipient{}).Error; err != nil {
			return err
		}
		gone = gone[n:]
	}
	var add []BroadcastRecipient
	for _, n := range numbers {
		if !known[n] {
			add = append(add, BroadcastRecipient{TenantID: c.TenantID, CampaignID: c.ID, Number: n, Status: BroadcastPending})
		}
	}
	if len(add) == 0 {
		return nil
	}
	return tx.CreateInBatches(add, 500).Error
}

// BroadcastCounts is how far a campaign has got.
type BroadcastCounts struct {
	Total    int `json:"total"`
	Pending  int `json:"pending"`
	Calling  int `json:"calling"`
	Answered int `json:"answered"`
	Busy     int `json:"busy"`
	NoAnswer int `json:"no_answer"`
	Failed   int `json:"failed"`
	Skipped  int `json:"skipped"`
	Progress int `json:"progress"` // percent finished
}

// CountBroadcasts returns each campaign's counts.
func CountBroadcasts(db *gorm.DB, ids ...uint) (map[uint]BroadcastCounts, error) {
	out := map[uint]BroadcastCounts{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		CampaignID uint
		Status     string
		N          int
	}
	if err := db.Model(&BroadcastRecipient{}).Select("campaign_id, status, count(*) AS n").
		Where("campaign_id IN ?", ids).Group("campaign_id, status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		c := out[r.CampaignID]
		c.Total += r.N
		switch r.Status {
		case BroadcastPending:
			c.Pending = r.N
		case BroadcastCalling:
			c.Calling = r.N
		case BroadcastAnswered:
			c.Answered = r.N
		case BroadcastBusy:
			c.Busy = r.N
		case BroadcastNoAnswer:
			c.NoAnswer = r.N
		case BroadcastFailed:
			c.Failed = r.N
		case BroadcastSkipped:
			c.Skipped = r.N
		}
		c.Progress = (c.Total - c.Pending - c.Calling) * 100 / c.Total
		out[r.CampaignID] = c
	}
	return out, nil
}
