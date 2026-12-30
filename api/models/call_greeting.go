package models

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// The greeting a voicemail step plays instead of the mailbox's own:
// "recording:<id>" (Audio → Recordings, the shared ones too),
// "greeting:<id>" (one the extension's user made in the portal) or
// GreetingStandard. It names the row, not the file, so a recording made
// again keeps playing.
const GreetingStandard = "standard"

var greetingRefRE = regexp.MustCompile(`^(recording|greeting):([1-9]\d{0,17})$`)

// GreetingRef splits a step's greeting; kind is "" for one that names no row.
func GreetingRef(ref string) (kind string, id uint64) {
	m := greetingRefRE.FindStringSubmatch(ref)
	if m == nil {
		return "", 0
	}
	id, _ = strconv.ParseUint(m[2], 10, 64)
	return m[1], id
}

// GreetingChoice is a greeting a voicemail step can play.
type GreetingChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
	Own   bool   `json:"own"` // the extension user's, not a recording

	path string
}

func recordingGreetings(db *gorm.DB, tenantID uint) *gorm.DB {
	return db.Where("tenant_id IN ? AND path <> ''", []uint{tenantID, 0})
}

// ownGreetingsOf are the greetings the extension's user made: signed in with
// the extension, or with a user account that has it.
func ownGreetingsOf(db *gorm.DB, ext *Extension) *gorm.DB {
	users := db.Model(&User{}).Select("id").Where("tenant_id = ? AND extension = ?", ext.TenantID, ext.Extension)
	q := db.Where("extension_id = ?", ext.ID).Or("extension_id IS NULL AND user_id <> 0 AND user_id IN (?)", users)
	if ext.UserID != nil {
		q = q.Or("extension_id IS NULL AND user_id <> 0 AND user_id = ?", *ext.UserID)
	}
	return db.Where("tenant_id = ? AND file_path <> ''", ext.TenantID).Where(q)
}

// GreetingChoices lists what a voicemail step of ext's can play. ext is nil
// for a profile, whose extensions each have their own.
func GreetingChoices(db *gorm.DB, tenantID uint, ext *Extension) []GreetingChoice {
	out := []GreetingChoice{}
	if ext != nil {
		var mine []GreetingScript
		ownGreetingsOf(db, ext).Order("name, id").Find(&mine)
		for _, g := range mine {
			out = append(out, GreetingChoice{Value: fmt.Sprintf("greeting:%d", g.ID), Name: g.Name, Own: true, path: g.FilePath})
		}
	}
	var files []MediaFile
	recordingGreetings(db, tenantID).Order("name, id").Find(&files)
	for _, m := range files {
		out = append(out, GreetingChoice{Value: fmt.Sprintf("recording:%d", m.ID), Name: m.Name, path: m.PlaybackPath})
	}
	return out
}

// FindGreeting finds a step's greeting, nil when there's none such (any
// more). ext is nil for a profile.
func FindGreeting(db *gorm.DB, tenantID uint, ext *Extension, ref string) *GreetingChoice {
	switch kind, id := GreetingRef(ref); {
	case kind == "recording":
		var m MediaFile
		if recordingGreetings(db, tenantID).Where("id = ?", id).Limit(1).Find(&m).Error == nil && m.ID != 0 {
			return &GreetingChoice{Value: ref, Name: m.Name, path: m.PlaybackPath}
		}
	case kind == "greeting" && ext != nil:
		var g GreetingScript
		if ownGreetingsOf(db, ext).Where("id = ?", id).Limit(1).Find(&g).Error == nil && g.ID != 0 {
			return &GreetingChoice{Value: ref, Name: g.Name, Own: true, path: g.FilePath}
		}
	}
	return nil
}

// Path is the file that plays.
func (g *GreetingChoice) Path() string { return g.path }

// CheckGreetings refuses steps with a greeting that can't be played.
func (s HandlingSteps) CheckGreetings(db *gorm.DB, tenantID uint, ext *Extension) error {
	for i, x := range s {
		if x.Greeting != "" && x.Greeting != GreetingStandard && FindGreeting(db, tenantID, ext, x.Greeting) == nil {
			return fmt.Errorf("step %d: choose a greeting", i+1)
		}
	}
	return nil
}

// NameGreetings is the steps with their greetings' names, for showing them.
func (s HandlingSteps) NameGreetings(db *gorm.DB, tenantID uint, ext *Extension) HandlingSteps {
	out := append(HandlingSteps{}, s...)
	for i := range out {
		out[i].GreetingName = ""
		switch ref := out[i].Greeting; ref {
		case "":
		case GreetingStandard:
			out[i].GreetingName = "the standard greeting"
		default:
			out[i].GreetingName = "a greeting that's gone"
			if g := FindGreeting(db, tenantID, ext, ref); g != nil {
				out[i].GreetingName = "“" + g.Name + "”"
			}
		}
	}
	return out
}

// RulesPlaying lists the call handling rules that play a greeting, for
// whoever wants to delete it. tenantID is 0 for every tenant's.
func RulesPlaying(db *gorm.DB, tenantID uint, ref string) []string {
	if kind, _ := GreetingRef(ref); kind == "" || !db.Migrator().HasTable(&CallHandlingRule{}) {
		return nil
	}
	q := db.Where("CAST(steps AS TEXT) LIKE ?", "%"+ref+"%")
	if tenantID != 0 {
		q = q.Where("tenant_id = ?", tenantID)
	}
	var rules []CallHandlingRule
	q.Order("id").Find(&rules)
	var out []string
	for _, r := range rules {
		for _, s := range r.Steps {
			if s.Greeting == ref {
				out = append(out, fmt.Sprintf("Call handling rule %q", strings.TrimSpace(r.Name)))
				break
			}
		}
	}
	return out
}
