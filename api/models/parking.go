package models

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Call parking. FreeSWITCH (mod_valet_parking) holds the parked call; the
// park_slots rows say who is where, for *58, the lamps and sending calls
// back. The rows follow the switch's own parking events
// (services/parking): when someone calls the park code, hears the slot and
// completes the transfer, the caller takes the slot over from their leg.

// ErrNoFreeSlot is returned when every slot is taken.
var ErrNoFreeSlot = errors.New("no free parking slot")

// claimMu keeps two calls parked at the same moment out of the same slot:
// valet_park would connect them to each other.
var claimMu sync.Mutex

// ParkedCall is a call to put in a slot.
type ParkedCall struct {
	UUID         string
	ParkedBy     string // the extension that parked it, "" if unknown
	CallerName   string
	CallerNumber string
	// ReturnSecs is how long until it goes back to ParkedBy (0 = never).
	ReturnSecs int
	// Self: the leg is the parker's own (they may be about to transfer
	// their caller into the slot), so there is no one to send back.
	Self bool
}

func (p ParkedCall) columns(domain string, now time.Time) map[string]interface{} {
	var due *time.Time
	if !p.Self && p.ParkedBy != "" && p.ReturnSecs > 0 {
		t := now.Add(time.Duration(p.ReturnSecs) * time.Second)
		due = &t
	}
	name := p.CallerName
	if name == "Outbound Call" {
		name = "" // what the switch calls someone we rang
	}
	return map[string]interface{}{
		"domain": domain, "is_occupied": true, "call_uuid": p.UUID, "parked_by": p.ParkedBy, "parked_at": now,
		"caller_id_name": name, "caller_id_number": p.CallerNumber, "blf_state": "parked",
		"timeout": p.ReturnSecs, "return_at": due, "self_parked": p.Self,
	}
}

func parkLotName(lot string) string {
	if lot = strings.TrimSpace(lot); lot != "" {
		return lot
	}
	return "default"
}

// slotRow is the row of a slot, made when it's first used.
func slotRow(db *gorm.DB, tenantID uint, domain, lot string, number int) (*ParkSlot, error) {
	s, err := GetSlotByNumber(db, tenantID, number, lot)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		s = &ParkSlot{TenantID: tenantID, Domain: domain, SlotNumber: number, LotName: lot}
		err = db.Create(s).Error
	}
	return s, err
}

func claim(db *gorm.DB, s *ParkSlot, domain string, call ParkedCall) (bool, error) {
	res := db.Model(&ParkSlot{}).Where("id = ? AND is_occupied = ?", s.ID, false).Updates(call.columns(domain, time.Now()))
	return res.RowsAffected == 1, res.Error
}

// ParkInSlot takes slot number for a call, or the first free slot of
// 1..slots when number is 0. ErrNoFreeSlot when it, or every one, is taken.
func ParkInSlot(db *gorm.DB, tenantID uint, domain, lot string, number, slots int, call ParkedCall) (*ParkSlot, error) {
	claimMu.Lock()
	defer claimMu.Unlock()
	lot = parkLotName(lot)
	first, last := number, number
	if number == 0 {
		first, last = 1, slots
	}
	var taken []int
	if err := db.Model(&ParkSlot{}).Where("tenant_id = ? AND lot_name = ? AND is_occupied = ?", tenantID, lot, true).
		Pluck("slot_number", &taken).Error; err != nil {
		return nil, err
	}
	busy := map[int]bool{}
	for _, n := range taken {
		busy[n] = true
	}
	for n := first; n <= last; n++ {
		if busy[n] {
			continue
		}
		s, err := slotRow(db, tenantID, domain, lot, n)
		if err != nil {
			return nil, err
		}
		if ok, err := claim(db, s, domain, call); err != nil {
			return nil, err
		} else if ok {
			return s, nil
		}
	}
	return nil, ErrNoFreeSlot
}

// TakeOverSlot records that the switch now holds call in a slot, whoever
// had it before. The parker carries over from a leg of theirs that held
// the slot, with its return time.
func TakeOverSlot(db *gorm.DB, tenantID uint, domain, lot string, number int, call ParkedCall) (*ParkSlot, error) {
	claimMu.Lock()
	defer claimMu.Unlock()
	s, err := slotRow(db, tenantID, domain, parkLotName(lot), number)
	if err != nil || (s.IsOccupied && s.CallUUID == call.UUID) {
		return s, err
	}
	if s.IsOccupied && s.SelfParked {
		call.ParkedBy, call.ReturnSecs = s.ParkedBy, s.Timeout
	}
	return s, db.Model(&ParkSlot{}).Where("id = ?", s.ID).Updates(call.columns(domain, time.Now())).Error
}

// FreeSlot empties the slot holding call uuid. It returns nil if none does,
// for instance because another call has it now.
func FreeSlot(db *gorm.DB, uuid string) *ParkSlot {
	var s ParkSlot
	if uuid == "" || db.Where("call_uuid = ? AND is_occupied = ?", uuid, true).First(&s).Error != nil {
		return nil
	}
	res := db.Model(&ParkSlot{}).Where("id = ? AND call_uuid = ?", s.ID, uuid).Updates(map[string]interface{}{
		"is_occupied": false, "call_uuid": "", "parked_by": "", "caller_id_name": "", "caller_id_number": "",
		"blf_state": "idle", "return_at": nil, "self_parked": false,
	})
	if res.Error != nil || res.RowsAffected == 0 {
		return nil
	}
	return &s
}

// ValetLot is the switch's name for a tenant's parking lot. Lots are per
// tenant so slot numbers don't collide across tenants.
func ValetLot(domain, lot string) string {
	if lot = parkLotName(lot); lot == "default" {
		return domain
	}
	return domain + "-" + lot
}

// ValetLotTenant is the tenant and lot a ValetLot name is for.
func ValetLotTenant(db *gorm.DB, valetLot string) (*Tenant, string, error) {
	var t Tenant
	err := db.Select("id", "domain").Where("domain = ? OR substr(?, 1, length(domain) + 1) = domain || '-'", valetLot, valetLot).
		Where("domain <> ''").Order("length(domain) DESC").First(&t).Error
	if err != nil {
		return nil, "", err
	}
	return &t, parkLotName(strings.TrimPrefix(strings.TrimPrefix(valetLot, t.Domain), "-")), nil
}

var referredByUser = regexp.MustCompile(`(?i)sips?:([^@;>\s]+)@`)

// Transferrer is the tenant's extension named by a Referred-By header (the
// phone that transferred a call), "" if it names none.
func Transferrer(db *gorm.DB, tenantID uint, referredBy string) string {
	m := referredByUser.FindStringSubmatch(referredBy)
	if m == nil {
		return ""
	}
	return AuthenticatedExtension(db, tenantID, m[1])
}

// ParkSettings are a tenant's effective parking settings.
type ParkSettings struct {
	Slots      int
	ReturnSecs int
}

// ParkSettingsFor resolves them. codeSecs is the park code's own return
// time (0 = it has none), which a locked plan or system value overrides.
func ParkSettingsFor(db *gorm.DB, tenantID uint, codeSecs int) ParkSettings {
	l := tenantLayers(db, tenantID)
	out := ParkSettings{Slots: settingInt(l, SettingsCallHandling, SetCHParkSlots),
		ReturnSecs: settingInt(l, SettingsCallHandling, SetCHParkReturn)}
	d, _ := LookupSetting(SettingsCallHandling, SetCHParkReturn)
	if codeSecs > 0 && l.lockedAbove(d, SettingScopeTenant) == "" {
		out.ReturnSecs = codeSecs
	}
	return out
}

// ReturnedCallName is the caller name a parker sees when a call comes back.
func ReturnedCallName(s *ParkSlot) string {
	who := s.CallerIDName
	if who == "" {
		who = s.CallerIDNumber
	}
	return strings.TrimSpace(fmt.Sprintf("Park %d %s", s.SlotNumber, who))
}
