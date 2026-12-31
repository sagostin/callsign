package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

// The status a person sets for themselves in the user portal: available,
// busy, away or do not disturb, with a note of their own and a time it ends.
//
// Do not disturb is Extension.DoNotDisturb, which star codes and call
// handling go by. UserStatus is what was picked, so that ending a status
// turns off only a do not disturb that the picker turned on.
const (
	StatusAvailable = "available"
	StatusBusy      = "busy" // calls still ring
	StatusAway      = "away"
	StatusDND       = "dnd"
)

// How an extension that's signed in and not on a call shows when its user
// picked away or busy. PresenceBusy is one on a call.
const (
	PresenceAway    PresenceState = "away"
	PresenceEngaged PresenceState = "engaged"
)

const maxStatusNote = 60

// StatusNow is the status in force.
func (e *Extension) StatusNow() string {
	switch {
	case e.DoNotDisturb:
		return StatusDND
	case e.UserStatus == StatusAway || e.UserStatus == StatusBusy:
		return e.UserStatus
	}
	return StatusAvailable
}

// StatusPresence is how a status shows when the lines have nothing to add.
func StatusPresence(status string) PresenceState {
	switch status {
	case StatusDND:
		return PresenceDND
	case StatusAway:
		return PresenceAway
	case StatusBusy:
		return PresenceEngaged
	}
	return PresenceAvailable
}

func checkStatus(state string) error {
	switch state {
	case StatusAvailable, StatusBusy, StatusAway, StatusDND:
		return nil
	}
	return fmt.Errorf("choose available, busy, away or dnd")
}

// PickStatus sets the status, a note with it, and when both end (nil:
// when it's changed).
func (e *Extension) PickStatus(state, text string, until *time.Time) error {
	if err := checkStatus(state); err != nil {
		return err
	}
	text, err := cleanStatusNote(text)
	if err != nil {
		return err
	}
	if state == StatusAvailable && text == "" {
		until = nil // nothing to end
	}
	e.DoNotDisturb, e.UserStatus, e.StatusNote, e.StatusUntil = state == StatusDND, state, text, until
	return nil
}

func cleanStatusNote(text string) (string, error) {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' { // keep joined emoji
			return -1
		}
		return r
	}, text)), " ")
	if len([]rune(text)) > maxStatusNote {
		return "", fmt.Errorf("the note can have at most %d characters", maxStatusNote)
	}
	return text, nil
}

// SavedStatus is a status with a note that someone keeps to pick again.
type SavedStatus struct {
	State string `json:"state"`
	Note  string `json:"note"`
}

// SavedStatuses is someone's own list, stored as JSON.
type SavedStatuses []SavedStatus

const maxSavedStatuses = 12

func (s SavedStatuses) Value() (driver.Value, error) {
	if s == nil {
		s = SavedStatuses{}
	}
	return json.Marshal(s)
}

func (s *SavedStatuses) Scan(value interface{}) error {
	*s = nil
	if value == nil {
		return nil
	}
	b, err := jsonBytes(value)
	if err != nil || len(b) == 0 {
		return err
	}
	return json.Unmarshal(b, s)
}

// Clean checks a list before it's saved, leaving out repeats.
func (s SavedStatuses) Clean() (SavedStatuses, error) {
	out := SavedStatuses{}
	seen := map[SavedStatus]bool{}
	for _, x := range s {
		err := checkStatus(x.State)
		if err != nil {
			return nil, err
		}
		if x.Note, err = cleanStatusNote(x.Note); err != nil {
			return nil, err
		}
		if x.Note == "" {
			return nil, fmt.Errorf("a saved status needs a note")
		}
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	if len(out) > maxSavedStatuses {
		return nil, fmt.Errorf("you can save up to %d statuses. Remove one first", maxSavedStatuses)
	}
	return out, nil
}

// DNDSetElsewhere notes that do not disturb was turned on or off other than
// with the picker, so the end of a picked status leaves it alone.
func (e *Extension) DNDSetElsewhere(was bool) {
	if e.DoNotDisturb != was && e.UserStatus == StatusDND {
		e.UserStatus = ""
	}
}

// StatusEnds is when a status picked now ends: after a time such as "30m"
// or "4h", at midnight ("today"), or nil for "".
func StatusEnds(after string, now time.Time) (*time.Time, error) {
	var t time.Time
	switch after {
	case "":
		return nil, nil
	case "today":
		t = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	default:
		d, err := time.ParseDuration(after)
		if err != nil || d < time.Minute || d > 31*24*time.Hour {
			return nil, fmt.Errorf("choose when the status ends")
		}
		t = now.Add(d)
	}
	t = t.UTC().Truncate(time.Second)
	return &t, nil
}

// EndStatuses clears the statuses whose time is up. It returns the
// extensions whose do not disturb it turned off, as they were before.
func EndStatuses(db *gorm.DB, now time.Time) ([]Extension, error) {
	var due []Extension
	if err := Here(db, "tenant_id").Where("status_until IS NOT NULL AND status_until <= ?", now.UTC()).Limit(500).Find(&due).Error; err != nil {
		return nil, err
	}
	var off []Extension
	for _, e := range due {
		set := map[string]interface{}{"user_status": "", "status_note": "", "status_until": nil}
		dnd := e.UserStatus == StatusDND && e.DoNotDisturb
		if dnd {
			set["do_not_disturb"] = false
		}
		// Unless it has been set again since.
		res := db.Model(&Extension{}).Where("id = ? AND status_until IS NOT NULL AND status_until <= ?", e.ID, now.UTC()).Updates(set)
		if res.Error != nil {
			return off, res.Error
		}
		if dnd && res.RowsAffected > 0 {
			off = append(off, e)
		}
	}
	return off, nil
}
