package models

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CallResult is one of the ways a call can turn out, from the tenant's own
// list: "Sold", "Call back".
type CallResult struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"size:40;not null"`
	Position int    `json:"position"`
}

// CallNote is what people wrote about a call: a note and how it turned out.
// It belongs to the whole call, not to one person's part of it, and can be
// there before the call's record is.
type CallNote struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	TenantID  uint      `json:"tenant_id" gorm:"uniqueIndex:idx_call_notes_call;not null"`
	CallUUID  uuid.UUID `json:"call_id" gorm:"type:uuid;uniqueIndex:idx_call_notes_call;not null"` // CallRecord.UUID
	// Result is the name of a CallResult. It stays when the result is taken
	// off the list.
	Result string `json:"result" gorm:"size:40;index"`
	Note   string `json:"note" gorm:"type:text"`
	By     string `json:"by" gorm:"column:written_by;size:120"` // who changed it last
	// Version counts the changes, so nobody overwrites one they haven't seen.
	Version int `json:"version" gorm:"not null;default:1"`
}

// What a note and the list of results can hold.
const (
	MaxCallResults    = 50
	MaxCallResultName = 40
	MaxCallNote       = 2000
)

// NoteProblem is what's wrong with a note or a list of results that was sent.
type NoteProblem string

func (p NoteProblem) Error() string { return string(p) }

func noteProblem(format string, args ...any) error {
	return NoteProblem(fmt.Sprintf(format, args...))
}

// ErrNoteChanged is when someone else changed the note in the meantime.
var ErrNoteChanged = errors.New("someone else changed this note in the meantime")

// CallResults is the tenant's list, in its order.
func CallResults(db *gorm.DB, tenantID uint) ([]CallResult, error) {
	out := []CallResult{}
	err := db.Where("tenant_id = ?", tenantID).Order("position, id").Find(&out).Error
	return out, err
}

// SaveCallResults makes list the tenant's results. Those with an ID keep it,
// and a new name goes on the calls that had the old one. Calls keep a result
// that is taken off.
func SaveCallResults(db *gorm.DB, tenantID uint, list []CallResult) error {
	if len(list) > MaxCallResults {
		return noteProblem("up to %d results", MaxCallResults)
	}
	seen := map[string]bool{}
	for i := range list {
		name := strings.Join(strings.Fields(list[i].Name), " ")
		switch key := strings.ToLower(name); {
		case name == "":
			return noteProblem("a result needs a name")
		case utf8.RuneCountInString(name) > MaxCallResultName:
			return noteProblem("%q is too long: use up to %d characters", name, MaxCallResultName)
		case seen[key]:
			return noteProblem("%q is on the list twice", name)
		default:
			seen[key] = true
		}
		list[i].Name = name
	}
	return db.Transaction(func(tx *gorm.DB) error {
		had, err := CallResults(tx, tenantID)
		if err != nil {
			return err
		}
		old := map[uint]string{}
		for _, r := range had {
			old[r.ID] = r.Name
		}
		keep := []uint{0}
		renamed := map[string]string{}
		for i, r := range list {
			was, ok := old[r.ID]
			if !ok {
				continue
			}
			delete(old, r.ID) // listed twice, the second is a new one
			keep = append(keep, r.ID)
			if was != r.Name {
				renamed[was] = r.Name
			}
			if err := tx.Model(&CallResult{}).Where("id = ?", r.ID).Updates(map[string]any{"name": r.Name, "position": i}).Error; err != nil {
				return err
			}
			list[i].TenantID = tenantID
		}
		if err := tx.Where("tenant_id = ? AND id NOT IN ?", tenantID, keep).Delete(&CallResult{}).Error; err != nil {
			return err
		}
		for i, r := range list {
			if r.TenantID == tenantID {
				continue
			}
			if err := tx.Create(&CallResult{TenantID: tenantID, Name: r.Name, Position: i}).Error; err != nil {
				return err
			}
		}
		if len(renamed) == 0 {
			return nil
		}
		// In one go, so that two can swap names.
		sql, args := "CASE result", []any{}
		olds := []string{}
		for was, name := range renamed {
			sql += " WHEN ? THEN ?"
			args = append(args, was, name)
			olds = append(olds, was)
		}
		return tx.Model(&CallNote{}).Where("tenant_id = ? AND result IN ?", tenantID, olds).
			UpdateColumn("result", gorm.Expr(sql+" END", args...)).Error
	})
}

// CallNoteOf is a call's note, empty when it has none.
func CallNoteOf(db *gorm.DB, tenantID uint, call uuid.UUID) (CallNote, error) {
	var notes []CallNote
	err := db.Where("tenant_id = ? AND call_uuid = ?", tenantID, call).Limit(1).Find(&notes).Error
	if err != nil || len(notes) == 0 {
		return CallNote{TenantID: tenantID, CallUUID: call}, err
	}
	return notes[0], nil
}

// CallNotesOf are the notes of these calls that have something in them.
func CallNotesOf(db *gorm.DB, tenantID uint, calls []CallRecord) (map[uuid.UUID]CallNote, error) {
	out := map[uuid.UUID]CallNote{}
	if len(calls) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(calls))
	for i := range calls {
		ids[i] = calls[i].UUID
	}
	var notes []CallNote
	err := db.Where("tenant_id = ? AND call_uuid IN ? AND (result <> '' OR note <> '')", tenantID, ids).Find(&notes).Error
	for _, n := range notes {
		out[n.CallUUID] = n
	}
	return out, err
}

// SaveCallNote writes n over version n.Version, 0 for a call without a note,
// and returns what is stored. ErrNoteChanged comes with what is there instead.
func SaveCallNote(db *gorm.DB, n CallNote) (CallNote, error) {
	n.Note, n.Result = strings.TrimSpace(n.Note), strings.TrimSpace(n.Result)
	if utf8.RuneCountInString(n.Note) > MaxCallNote {
		return n, noteProblem("a note can have up to %d characters", MaxCallNote)
	}
	now, err := CallNoteOf(db, n.TenantID, n.CallUUID)
	if err != nil {
		return n, err
	}
	if now.Version != n.Version {
		return now, ErrNoteChanged
	}
	if now.Note == n.Note && now.Result == n.Result {
		return now, nil
	}
	if n.Result != "" && n.Result != now.Result {
		var ok int64
		if err := db.Model(&CallResult{}).Where("tenant_id = ? AND name = ?", n.TenantID, n.Result).Count(&ok).Error; err != nil {
			return n, err
		}
		if ok == 0 {
			return n, noteProblem("%q isn't one of your results", n.Result)
		}
	}
	if now.ID == 0 {
		n.ID, n.Version = 0, 1
		if err := db.Create(&n).Error; err != nil {
			// Two people at once: the first one's is there now.
			if first, e := CallNoteOf(db, n.TenantID, n.CallUUID); e == nil && first.ID != 0 {
				return first, ErrNoteChanged
			}
			return n, err
		}
		return n, nil
	}
	res := db.Model(&CallNote{}).Where("id = ? AND version = ?", now.ID, now.Version).
		Updates(map[string]any{"note": n.Note, "result": n.Result, "written_by": n.By, "version": now.Version + 1})
	if res.Error != nil {
		return n, res.Error
	}
	stored, err := CallNoteOf(db, n.TenantID, n.CallUUID)
	if err == nil && res.RowsAffected == 0 {
		err = ErrNoteChanged
	}
	return stored, err
}

// NotePass lets someone who was on a call write its note before the call has
// a record, such as after they transferred it. It lasts until a restart.
func NotePass(tenantID uint, ext string, call uuid.UUID) string {
	m := hmac.New(sha256.New, passKey)
	fmt.Fprintf(m, "note|%d|%s|%s", tenantID, ext, call)
	return hex.EncodeToString(m.Sum(nil))
}

// NotePassFits checks one.
func NotePassFits(pass string, tenantID uint, ext string, call uuid.UUID) bool {
	return hmac.Equal([]byte(pass), []byte(NotePass(tenantID, ext, call)))
}
