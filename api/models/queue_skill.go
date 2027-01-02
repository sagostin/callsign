package models

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

// QueueSkill is something some of a tenant's people can do that a caller may
// need: "Spanish", "Billing". It counts in every queue they are an agent of.
type QueueSkill struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	TenantID uint   `json:"tenant_id" gorm:"index;not null"`
	Name     string `json:"name" gorm:"size:40;not null"`
	// ExtensionIDs are the people who have it, kept in QueueSkillAgent.
	ExtensionIDs []uint `json:"extension_ids" gorm:"-"`
}

// QueueSkillAgent is one person's skill.
type QueueSkillAgent struct {
	ID          uint `json:"id" gorm:"primaryKey"`
	TenantID    uint `json:"tenant_id" gorm:"index;not null"`
	SkillID     uint `json:"skill_id" gorm:"uniqueIndex:idx_queue_skill_agents_one;not null"`
	ExtensionID uint `json:"extension_id" gorm:"uniqueIndex:idx_queue_skill_agents_one;not null"`
}

// Limits of skills. Each queue has one of its own on the switch for every
// skill its agents have.
const (
	MaxQueueSkills    = 20
	MaxQueueSkillName = 40
	MaxSkillWait      = 3600
)

// How urgent a caller is, in every queue they come to. "" is not said, which
// leaves what was said before.
const (
	PriorityNormal = "normal"
	PriorityHigh   = "high"
	PriorityUrgent = "urgent"
)

var priorityLevels = map[string]int{PriorityHigh: 1, PriorityUrgent: 2}

// priorityStep is a level's head start in mod_callcenter's score, which is
// otherwise the seconds waited: more than anyone waits.
const priorityStep = 1_000_000

// PriorityLevel orders priorities: 0 for normal, more for more urgent.
func PriorityLevel(priority string) int { return priorityLevels[priority] }

// PriorityScore is the head start in the switch's score.
func PriorityScore(priority string) int { return priorityLevels[priority] * priorityStep }

// PriorityOfScore is PriorityScore backwards, for a score with a wait in it:
// "high", "urgent", or "" for a normal caller.
func PriorityOfScore(score int64) string {
	for p, n := range priorityLevels {
		if int(score/priorityStep) == n {
			return p
		}
	}
	return ""
}

// Variables of a call on its way to a queue.
const (
	PriorityVar = "callsign_queue_priority"
	SkillVar    = "callsign_queue_skill" // a QueueSkill's id
)

// QueueWants is what a number, a caller rule or a menu key says of its callers
// for any queue the call reaches.
type QueueWants struct {
	QueuePriority string `json:"queue_priority" gorm:"size:16;not null;default:''"`
	QueueSkillID  *uint  `json:"queue_skill_id"`
}

// Check makes sure the skill is one of the tenant's.
func (w *QueueWants) Check(db *gorm.DB, tenantID uint) error {
	switch w.QueuePriority {
	case "", PriorityNormal, PriorityHigh, PriorityUrgent:
	default:
		return fmt.Errorf("unknown priority %q", w.QueuePriority)
	}
	if w.QueueSkillID != nil && *w.QueueSkillID == 0 {
		w.QueueSkillID = nil
	}
	if w.QueueSkillID == nil {
		return nil
	}
	var n int64
	if err := db.Model(&QueueSkill{}).Where("id = ? AND tenant_id = ?", *w.QueueSkillID, tenantID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("that skill doesn't exist any more")
	}
	return nil
}

// Vars are the channel variables that say so.
func (w QueueWants) Vars() (out [][2]string) {
	if w.QueuePriority != "" {
		out = append(out, [2]string{PriorityVar, w.QueuePriority})
	}
	if w.QueueSkillID != nil && *w.QueueSkillID != 0 {
		out = append(out, [2]string{SkillVar, strconv.FormatUint(uint64(*w.QueueSkillID), 10)})
	}
	return out
}

// IVRQueueWants reads them from a flow step's or a menu key's settings.
func IVRQueueWants(config map[string]interface{}) QueueWants {
	w := QueueWants{QueuePriority: IVRConfigString(config, "queuePriority")}
	if id := IVRConfigInt(config, "queueSkillId", 0); id > 0 {
		skill := uint(id)
		w.QueueSkillID = &skill
	}
	return w
}

// QueueSkills are the tenant's skills by name, with the people who have them.
func QueueSkills(db *gorm.DB, tenantID uint) ([]QueueSkill, error) {
	out := []QueueSkill{}
	if err := db.Where("tenant_id = ?", tenantID).Order("name, id").Find(&out).Error; err != nil || len(out) == 0 {
		return out, err
	}
	var has []QueueSkillAgent
	if err := db.Where("tenant_id = ? AND extension_id IN (?)", tenantID,
		db.Model(&Extension{}).Select("id").Where("tenant_id = ?", tenantID)).Order("id").Find(&has).Error; err != nil {
		return nil, err
	}
	for i := range out {
		out[i].ExtensionIDs = []uint{}
		for _, a := range has {
			if a.SkillID == out[i].ID {
				out[i].ExtensionIDs = append(out[i].ExtensionIDs, a.ExtensionID)
			}
		}
	}
	return out, nil
}

// SkillProblem is what's wrong with a list of skills that was sent.
type SkillProblem string

func (p SkillProblem) Error() string { return string(p) }

// SaveQueueSkills makes list the tenant's skills. Those with an ID keep it.
// One that something still asks for can't be taken off.
func SaveQueueSkills(db *gorm.DB, tenantID uint, list []QueueSkill) error {
	problem := func(format string, args ...any) error { return SkillProblem(fmt.Sprintf(format, args...)) }
	if len(list) > MaxQueueSkills {
		return problem("You can have up to %d skills", MaxQueueSkills)
	}
	seen := map[string]bool{}
	for i := range list {
		name := strings.Join(strings.Fields(list[i].Name), " ")
		key := strings.ToLower(name)
		switch {
		case name == "":
			return problem("Give each skill a name")
		case utf8.RuneCountInString(name) > MaxQueueSkillName:
			return problem("%q is too long: use up to %d characters", name, MaxQueueSkillName)
		case seen[key]:
			return problem("%q is on the list twice", name)
		}
		seen[key] = true
		list[i].Name = name
	}
	return db.Transaction(func(tx *gorm.DB) error {
		had, err := QueueSkills(tx, tenantID)
		if err != nil {
			return err
		}
		var people []uint
		if err := tx.Model(&Extension{}).Where("tenant_id = ?", tenantID).Pluck("id", &people).Error; err != nil {
			return err
		}
		for i, s := range list {
			for _, id := range s.ExtensionIDs {
				if !slices.Contains(people, id) {
					return problem("Someone picked for %q isn't one of your extensions", s.Name)
				}
			}
			if s.ID != 0 && !slices.ContainsFunc(had, func(h QueueSkill) bool { return h.ID == s.ID }) {
				list[i].ID = 0 // gone in the meantime, or never there
			}
		}
		for _, h := range had {
			if slices.ContainsFunc(list, func(s QueueSkill) bool { return s.ID == h.ID }) {
				continue
			}
			uses, err := skillUses(tx, tenantID, h.ID)
			if err != nil {
				return err
			}
			if len(uses) > 0 {
				return problem("%q is still used by %s. Change that first.", h.Name, strings.Join(uses, ", "))
			}
			if err := tx.Delete(&QueueSkill{}, h.ID).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&QueueSkillAgent{}).Error; err != nil {
			return err
		}
		for _, s := range list {
			row := QueueSkill{ID: s.ID, TenantID: tenantID, Name: s.Name}
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			for i, id := range s.ExtensionIDs {
				if slices.Contains(s.ExtensionIDs[:i], id) {
					continue
				}
				if err := tx.Create(&QueueSkillAgent{TenantID: tenantID, SkillID: row.ID, ExtensionID: id}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// skillUses lists what asks for a skill, the first few.
func skillUses(db *gorm.DB, tenantID, id uint) (out []string, err error) {
	is := func(w QueueWants) bool { return w.QueueSkillID != nil && *w.QueueSkillID == id }
	var numbers []Destination
	if err := db.Where("tenant_id = ?", tenantID).Order("id").Find(&numbers).Error; err != nil {
		return nil, err
	}
	for _, n := range numbers {
		if is(n.QueueWants) {
			out = append(out, "the number "+n.DestinationNumber)
		}
		for _, r := range n.CallerRules {
			if is(r.QueueWants) {
				out = append(out, fmt.Sprintf("the caller rule %q on %s", r.Name, n.DestinationNumber))
			}
		}
	}
	var menus []IVRMenu
	if err := db.Where("tenant_id = ?", tenantID).Order("id").Find(&menus).Error; err != nil {
		return nil, err
	}
	for i := range menus {
		if menuNeedsSkill(&menus[i], is) {
			out = append(out, fmt.Sprintf("the menu %q", menus[i].Name))
		}
	}
	return out[:min(len(out), 4)], nil
}

func menuNeedsSkill(m *IVRMenu, is func(QueueWants) bool) bool {
	for _, n := range m.FlowData.Nodes {
		if is(IVRQueueWants(n.Config)) {
			return true
		}
		for _, o := range IVRGatherOptions(n.Config) {
			if is(o.Wants()) {
				return true
			}
		}
	}
	return false
}

// =====================
// On the switch
// =====================

// mod_callcenter knows no skills. A queue has one more on the switch for each
// skill its agents have, "Sales~s3", which callers who need the skill wait in.
// Its agents with the skill are offered them first, and after the queue's
// SkillWait the others are too, without the caller leaving it. Scores are
// compared across queues, so an agent's next caller is the right one of all
// that wait.

// SwitchTier is an agent's place in a queue on the switch.
type SwitchTier struct {
	Agent           string
	Level, Position int
}

// SwitchQueue is a queue on the switch.
type SwitchQueue struct {
	Name      string      // "Sales" or "Sales~s3", without the domain
	Skill     *QueueSkill // nil for the queue itself
	TierRules bool        // whether the next level waits
	TierWait  int         // seconds for each level
	// SkipEmpty: a level where nobody is signed in isn't waited for.
	SkipEmpty bool
	Tiers     []SwitchTier
}

var skillSuffix = regexp.MustCompile(`~s\d+(@|$)`)

// skillQueueName is the queue for a skill's callers.
func skillQueueName(queue string, skill uint) string { return fmt.Sprintf("%s~s%d", queue, skill) }

// IsSkillQueue reports whether name, without its domain, is one of queue's for
// a skill.
func IsSkillQueue(name, queue string) bool {
	return strings.HasPrefix(name, queue+"~s") && skillSuffix.ReplaceAllString(name, "") == queue
}

// QueueOfSwitch is the queue's name as people know it ("Sales@domain") from
// the one on the switch ("Sales~s3@domain").
func QueueOfSwitch(name string) string { return skillSuffix.ReplaceAllString(name, "$1") }

// SwitchQueues are what q is on the switch, the queue itself first. Its agents
// must be loaded.
func (q *Queue) SwitchQueues(skills []QueueSkill, domain string) []SwitchQueue {
	type agent struct {
		QueueAgent
		tier SwitchTier
	}
	var agents []agent
	main := SwitchQueue{Name: q.Name, TierRules: q.TierRulesApply, TierWait: q.TierRuleWaitSec}
	for _, a := range q.Agents {
		if _, ok := a.LiveContact(domain); !ok {
			continue
		}
		t := SwitchTier{Agent: a.AgentName, Level: a.SwitchLevel(), Position: a.TierPosition}
		agents = append(agents, agent{a, t})
		main.Tiers = append(main.Tiers, t)
	}
	out := []SwitchQueue{main}
	for i := range skills {
		s := &skills[i]
		sq := SwitchQueue{Name: skillQueueName(q.Name, s.ID), Skill: s}
		able := 0
		for _, a := range agents {
			has := a.ExtensionID != 0 && slices.Contains(s.ExtensionIDs, a.ExtensionID)
			t := a.tier
			switch {
			case has:
				able++
			case q.SkillWait == 0:
				continue // only people with the skill, however long it takes
			}
			if q.SkillWait > 0 {
				// The levels are needed for who has the skill. The queue's own
				// order stays within each.
				t.Position += t.Level * 1000
				if t.Level = 1; has {
					t.Level = 0
				}
			}
			sq.Tiers = append(sq.Tiers, t)
		}
		if able == 0 {
			continue
		}
		if sq.TierRules, sq.TierWait = q.TierRulesApply, q.TierRuleWaitSec; q.SkillWait > 0 {
			sq.TierRules, sq.TierWait, sq.SkipEmpty = true, q.SkillWait, true
		}
		out = append(out, sq)
	}
	return out
}

// LoadSwitchQueues is SwitchQueues with what it needs from the database.
func LoadSwitchQueues(db *gorm.DB, q *Queue, domain string) ([]SwitchQueue, error) {
	skills, err := QueueSkills(db, q.TenantID)
	if err != nil {
		return nil, err
	}
	full := *q
	if err := db.Where("queue_id = ? AND tenant_id = ?", q.ID, q.TenantID).Order("id").Find(&full.Agents).Error; err != nil {
		return nil, err
	}
	return full.SwitchQueues(skills, domain), nil
}
