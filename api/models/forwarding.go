package models

import (
	"regexp"

	"gorm.io/gorm"
)

// Forwarding when an extension can't take a call (busy, no answer, no phone
// signed in). Each is the extension's own (a number, or off), or inherited
// from the tenant's default. Forwarding every call has no default: a whole
// tenant's calls going elsewhere is a call flow, not forwarding.

// forwardSettings is the setting behind each event.
var forwardSettings = map[RuleEvent]string{
	RuleOnPhone:     SetCHForwardBusy,
	RuleNoAnswer:    SetCHForwardNoAnswer,
	RuleUnavailable: SetCHForwardOffline,
}

// forwardColumns are the extension's own switch and number for an event.
func (e *Extension) forwardColumns(ev RuleEvent) (**bool, *string) {
	switch ev {
	case RuleOnPhone:
		return &e.ForwardBusyEnabled, &e.ForwardBusyDestination
	case RuleNoAnswer:
		return &e.ForwardNoAnswerEnabled, &e.ForwardNoAnswerDestination
	case RuleUnavailable:
		return &e.ForwardUserNotRegisteredEnabled, &e.ForwardUserNotRegisteredDestination
	}
	return nil, nil
}

// OwnForward is the number an extension itself forwards to at ev, "" for
// none. set is false when it follows the tenant's default instead.
func (e *Extension) OwnForward(ev RuleEvent) (to string, set bool) {
	on, dest := e.forwardColumns(ev)
	if on == nil || *on == nil {
		return "", false
	}
	if !**on {
		return "", true
	}
	return *dest, true
}

// SetForward sets an extension's own forward at ev: a number, "" for off, or
// nil to follow the tenant's default.
func (e *Extension) SetForward(ev RuleEvent, to *string) {
	on, dest := e.forwardColumns(ev)
	if on == nil {
		return
	}
	if to == nil {
		*on, *dest = nil, ""
		return
	}
	yes := *to != ""
	*on = &yes
	if yes { // off keeps the number, for a code that turns it back on
		*dest = *to
	}
}

// DefaultForward is the tenant's default at ev for an extension that has
// nothing of its own there, or "".
func DefaultForward(db *gorm.DB, e *Extension, ev RuleEvent) string {
	key, ok := forwardSettings[ev]
	if _, set := e.OwnForward(ev); !ok || set {
		return ""
	}
	to := settingString(tenantLayers(db, e.TenantID), SettingsCallHandling, key)
	if to == e.Extension || (to != "" && to == e.NumberAlias) {
		return "" // the default's own extension
	}
	return to
}

// SavedForward is the number an extension last forwarded to at ev, on or off.
func (e *Extension) SavedForward(ev RuleEvent) string {
	_, dest := e.forwardColumns(ev)
	if dest == nil {
		return ""
	}
	return *dest
}

// EffectiveForward is where an extension's calls go at ev, whoever set it.
func EffectiveForward(db *gorm.DB, e *Extension, ev RuleEvent) string {
	e = WithLocks(db, e)
	if to, set := e.OwnForward(ev); set {
		return to
	}
	return DefaultForward(db, e, ev)
}

// OwnForwards reports whether an extension forwards calls by its own choice.
func (e *Extension) OwnForwards() bool {
	for ev := range forwardSettings {
		if to, _ := e.OwnForward(ev); to != "" {
			return true
		}
	}
	return e.ForwardAllEnabled
}

var diallable = regexp.MustCompile(`^(\+?[0-9]{1,20}|[*#0-9]{1,20})$`)

// migrateForwarding lets forwards that were off follow the tenant's
// default, once. No tenant has one yet, so nothing changes.
func migrateForwarding(db *gorm.DB) error {
	return RunOnce(db, "settings_forwarding_v1", func(tx *gorm.DB) error {
		for _, col := range []string{"forward_busy_enabled", "forward_no_answer_enabled", "forward_user_not_registered_enabled"} {
			if !tx.Migrator().HasTable(&Extension{}) || !tx.Migrator().HasColumn(&Extension{}, col) {
				continue
			}
			qs := []string{"UPDATE extensions SET " + col + " = NULL WHERE NOT " + col}
			if tx.Dialector.Name() == "postgres" {
				qs = append(qs, "ALTER TABLE extensions ALTER COLUMN "+col+" DROP DEFAULT")
			}
			for _, q := range qs {
				if err := tx.Exec(q).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
