package esl

import (
	"errors"
	"fmt"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// What someone at the operator panel can do with a call they aren't on. The
// handlers check that the call is the tenant's.

var (
	ErrLegGone       = errors.New("That call has ended")
	ErrNotParkable   = errors.New("The call hasn't been answered, so it can't be parked")
	ErrAlreadyParked = errors.New("This call is already parked")
)

// TransferrerOf is the extension whose permissions decide where the person on
// leg may be sent: the one they are talking to, else their own. "" when
// neither is an extension.
func TransferrerOf(m apiCaller, leg string) string {
	info := GetLegInfo(m, leg)
	if ext := GetLegInfo(m, info.Peer()).Extension(); ext != "" {
		return ext
	}
	return info.Extension()
}

// MoveLeg sends the person on leg to dest in the tenant's dialplan. If they
// are talking to someone, that person's call ends and it's as if they had
// transferred it: their extension's permissions, as permsOf gives them,
// decide where it may go. A caller on their own (waiting in a queue, in a
// menu, parked, or not answered yet) keeps the permissions they have.
func MoveLeg(db *gorm.DB, m apiCaller, tenantID uint, leg, dest, domain string, permsOf func(ext string) models.EffectivePermissions) error {
	if !transferDest.MatchString(dest) {
		return ErrBadTransferDest
	}
	info := GetLegInfo(m, leg)
	if info == nil {
		return ErrLegGone
	}
	if peer := GetLegInfo(m, info.Peer()); peer != nil {
		by := peer.Extension()
		perms := models.EffectivePermissions{}
		if by != "" {
			perms = permsOf(by)
		}
		err := TransferOther(m, peer["Unique-ID"], dest, domain, perms, by)
		if !errors.Is(err, ErrNoOtherParty) {
			return err
		}
	}
	undo := models.MoveQueueCaller(db, tenantID, leg)
	err := transferLeg(m, fmt.Sprintf("%s %s XML %s", leg, dest, domain))
	if err != nil {
		undo()
	}
	return err
}

func transferLeg(m apiCaller, args string) error {
	out, err := m.API("uuid_transfer " + args)
	if err == nil && strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		err = errors.New(strings.TrimSpace(out))
	}
	return err
}

// ParkLeg puts the person on leg in the first free parking slot, and ends
// the call of whoever they were talking to. When no one picks them up they
// go back to that extension, as when it parks a call itself.
// services/parking lights the slot's lamp and frees it.
func ParkLeg(db *gorm.DB, m apiCaller, tenantID uint, domain, leg, by string) (*models.ParkSlot, error) {
	info := GetLegInfo(m, leg)
	if info == nil {
		return nil, ErrLegGone
	}
	if info["Answer-State"] != "answered" {
		return nil, ErrNotParkable
	}
	var n int64
	if db.Model(&models.ParkSlot{}).Where("call_uuid = ? AND is_occupied = ?", leg, true).Count(&n); n > 0 {
		return nil, ErrAlreadyParked
	}
	peer := GetLegInfo(m, info.Peer())
	set := models.ParkSettingsFor(db, tenantID, 0)
	call := models.ParkedCall{UUID: leg, ParkedBy: peer.Extension(), ReturnSecs: set.ReturnSecs,
		CallerName: info["Caller-Caller-ID-Name"], CallerNumber: info["Caller-Caller-ID-Number"]}
	if info["Call-Direction"] == "outbound" { // they were called: the caller ID is the other side's
		call.CallerName, call.CallerNumber = "", info["Caller-Destination-Number"]
		if ext := info.Extension(); ext != "" {
			call.CallerNumber = ext
		}
	}
	slot, err := models.ParkInSlot(db, tenantID, domain, "", 0, set.Slots, call)
	if err != nil {
		return nil, err
	}
	if music := models.HoldMusic(db, tenantID, nil); music != "" {
		m.API(fmt.Sprintf("uuid_setvar %s valet_hold_music %s", leg, music))
	}
	undo := func() {}
	if peer == nil {
		undo = models.MoveQueueCaller(db, tenantID, leg)
	}
	if err := transferLeg(m, fmt.Sprintf("%s 'valet_park:%s %d' inline", leg, models.ValetLot(domain, ""), slot.SlotNumber)); err != nil {
		undo()
		models.FreeSlot(db, leg)
		return nil, err
	}
	if other := peer["Unique-ID"]; other != "" {
		m.API("uuid_kill " + other + " NORMAL_CLEARING")
	}
	detail := "from the operator panel"
	if by != "" {
		detail += ", by " + by
	}
	models.LogCallStep(db, tenantID, info.callID(leg), models.StepPark, fmt.Sprintf("Parked in slot %d", slot.SlotNumber), detail)
	log.WithFields(log.Fields{"slot": slot.SlotNumber, "leg": leg, "domain": domain}).Info("Call parked from the panel")
	return slot, nil
}

// callID is the call a leg belongs to: its record's UUID.
func (i LegInfo) callID(leg string) string {
	if id := i["Channel-Call-UUID"]; id != "" {
		return id
	}
	return leg
}

// CallID is the call leg belongs to.
func CallID(m apiCaller, leg string) string { return GetLegInfo(m, leg).callID(leg) }

// How someone listens in.
const (
	ListenOnly    = "listen"
	ListenWhisper = "whisper" // only the colleague hears them
	ListenBarge   = "barge"   // everyone does
)

// WhisperVar makes the leg that's listened to, and no one else, hear the
// listener. Checked by sound: eavesdrop_whisper_aleg, for all its name, is
// heard by the person that leg is talking to.
const WhisperVar = "eavesdrop_whisper_bleg=true"

// ListenTimeout is how many seconds the listener's phone rings.
const ListenTimeout = 25

// ListenCommand rings an extension and, when it answers, lets it hear leg.
// It does what the listen, whisper and barge codes do. name is shown on the
// phone.
func ListenCommand(id, mode, leg, from, who, name, domain string) string {
	vars := []string{
		"origination_uuid=" + id,
		"domain_name=" + domain,
		fmt.Sprintf("originate_timeout=%d", ListenTimeout),
		"ignore_early_media=true",
		"origination_caller_id_name='" + plainName(name) + "'",
		"origination_caller_id_number=" + who,
	}
	app := "eavesdrop"
	switch mode {
	case ListenWhisper:
		vars = append(vars, "eavesdrop_enable_dtmf=false", WhisperVar)
	case ListenBarge:
		app = "three_way"
	default:
		// Keys would let them talk; the panel has its own choice for that.
		vars = append(vars, "eavesdrop_enable_dtmf=false")
	}
	return fmt.Sprintf("originate {%s}user/%s@%s &%s(%s)", strings.Join(vars, ","), from, domain, app, leg)
}

// plainName is s without what would end or split a dial string's variable.
func plainName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`'"\,{}[]<>$^|`, r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	return strings.TrimSpace(s)
}
