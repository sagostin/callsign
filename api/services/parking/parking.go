// Package parking keeps the parking slots in step with the switch and
// sends parked calls back to whoever parked them.
package parking

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Subclass is mod_valet_parking's event: Action is hold when a call enters
// a slot, bridge when it's picked up and exit when it leaves.
const Subclass = "valet_parking::info"

// Switch is the part of the ESL manager this needs.
type Switch interface {
	API(command string) (string, error)
	IsConnected() bool
	Lamp(kind, target, domain string, on bool)
}

// Service follows parked calls.
type Service struct {
	db *gorm.DB
	sw Switch
	q  chan func()

	// handOver is how long a slot stays taken after the parker's own leg
	// leaves it: the caller they transferred arrives about a second later.
	handOver time.Duration
	// settle is how old a slot's row must be before a missing call empties it.
	settle time.Duration
}

// New makes a Service; Run starts it.
func New(db *gorm.DB, sw Switch) *Service {
	return &Service{db: db, sw: sw, q: make(chan func(), 256), handOver: 4 * time.Second, settle: 15 * time.Second}
}

// Run handles events in order, and checks every few seconds for calls to
// send back and slots whose call is gone (an API restart misses events).
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-s.q:
			f()
		case <-t.C:
			s.sweep(time.Now())
		}
	}
}

// Event queues one Subclass event. get reads its headers, whose names the
// ESL library re-cases (sip_h_Referred-By becomes sip_h_referred-by).
func (s *Service) Event(get func(string) string) {
	action, lot, slot, uuid := get("Action"), dec(get("Valet-Lot-Name")), get("Valet-Extension"), get("Unique-Id")
	call := models.ParkedCall{UUID: uuid, CallerName: dec(get("Caller-Caller-Id-Name")), CallerNumber: dec(get("Caller-Caller-Id-Number"))}
	referredBy := dec(get("Variable_sip_h_referred-by"))
	var f func()
	switch action {
	case "hold":
		f = func() { s.held(lot, slot, referredBy, call) }
	case "exit":
		f = func() { s.left(uuid) }
	default:
		return
	}
	select {
	case s.q <- f:
	default:
		log.Warn("Parking: too many events, one dropped")
	}
}

func dec(v string) string {
	if u, err := url.PathUnescape(v); err == nil {
		return u
	}
	return v
}

func (s *Service) held(valetLot, slot, referredBy string, call models.ParkedCall) {
	n, err := strconv.Atoi(slot)
	if err != nil || n < 1 || call.UUID == "" {
		return
	}
	t, lot, err := models.ValetLotTenant(s.db, valetLot)
	if err != nil {
		return
	}
	call.ParkedBy = models.Transferrer(s.db, t.ID, referredBy)
	call.ReturnSecs = models.ParkSettingsFor(s.db, t.ID, 0).ReturnSecs
	if _, err := models.TakeOverSlot(s.db, t.ID, t.Domain, lot, n, call); err != nil {
		log.WithError(err).WithField("slot", n).Warn("Parking: slot not recorded")
		return
	}
	s.sw.Lamp(models.LampPark, models.ParkLampTarget(n), t.Domain, true)
}

func (s *Service) left(uuid string) {
	var row models.ParkSlot
	if s.db.Where("call_uuid = ? AND is_occupied = ?", uuid, true).First(&row).Error != nil {
		return
	}
	if row.SelfParked && s.handOver > 0 {
		time.AfterFunc(s.handOver, func() { s.free(uuid) })
		return
	}
	s.free(uuid)
}

// free empties the slot uuid is in, if it still is.
func (s *Service) free(uuid string) bool {
	row := models.FreeSlot(s.db, uuid)
	if row == nil {
		return false
	}
	s.sw.Lamp(models.LampPark, models.ParkLampTarget(row.SlotNumber), row.Domain, false)
	log.WithFields(log.Fields{"slot": row.SlotNumber, "domain": row.Domain}).Info("Park ended")
	return true
}

func (s *Service) sweep(now time.Time) {
	if !s.sw.IsConnected() {
		return
	}
	var rows []models.ParkSlot
	if err := models.Here(s.db, "tenant_id").Where("is_occupied = ?", true).Find(&rows).Error; err != nil {
		log.WithError(err).Warn("Parking: slots not read")
		return
	}
	for i := range rows {
		r := &rows[i]
		due := r.ReturnAt != nil && !r.ReturnAt.After(now)
		if !due && now.Sub(r.UpdatedAt) < s.settle {
			continue
		}
		out, err := s.sw.API("uuid_exists " + r.CallUUID)
		if err != nil {
			return // the switch didn't answer: nothing is known
		}
		if out = strings.TrimSpace(out); out == "false" {
			s.free(r.CallUUID)
		} else if due && out == "true" {
			s.sendBack(r)
		}
	}
}

// sendBack rings the extension that parked the call.
func (s *Service) sendBack(r *models.ParkSlot) {
	if !s.free(r.CallUUID) {
		return // picked up just now
	}
	l := log.WithFields(log.Fields{"slot": r.SlotNumber, "to": r.ParkedBy, "domain": r.Domain})
	name := strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`$'"\{}`, c) {
			return -1
		}
		return c
	}, models.ReturnedCallName(r))
	s.sw.API(fmt.Sprintf("uuid_setvar %s effective_caller_id_name %s", r.CallUUID, name))
	models.LogCallStep(s.db, r.TenantID, r.CallUUID, models.StepParkReturned, "Sent back from parking", fmt.Sprintf("slot %d, to %s", r.SlotNumber, r.ParkedBy))
	out, err := s.sw.API(fmt.Sprintf("uuid_transfer %s %s XML %s", r.CallUUID, r.ParkedBy, r.Domain))
	if err != nil || strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		l.WithError(err).Warnf("Parking: call not sent back: %s", strings.TrimSpace(out))
		return
	}
	l.Info("Parked call sent back")
}
