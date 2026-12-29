package esl

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// transferDest is one token in the tenant's own dialplan.
var transferDest = regexp.MustCompile(`^[0-9A-Za-z*#+_.\-]{1,32}$`)

// ErrBadTransferDest is returned for a destination that isn't one number.
var ErrBadTransferDest = errors.New("invalid destination")

// ErrNoOtherParty is returned when the leg isn't talking to anyone.
var ErrNoOtherParty = errors.New("not connected to anyone")

// apiCaller is the part of Manager TransferOther uses.
type apiCaller interface {
	API(command string) (string, error)
}

// TransferOther sends the person leg is talking to on to dest in the
// tenant's dialplan, and ends leg, as a phone's own transfer key does. The
// person keeps their call. perms are the transferrer's: the call classes it
// may dial, its tags and its location then apply to where the person is sent.
// by is the extension transferring them, who a parked call goes back to.
func TransferOther(m apiCaller, leg, dest, domain string, perms models.EffectivePermissions, by string) error {
	tollAllow, tags := perms.TollAllow, models.JoinTags(perms.Tags)
	if !transferDest.MatchString(dest) || CheckCommand(leg+domain+tollAllow+tags+by) != nil {
		return ErrBadTransferDest
	}
	peer, err := m.API("uuid_getvar " + leg + " bridge_uuid")
	peer = strings.TrimSpace(peer)
	if err != nil {
		return err
	}
	if peer == "" || peer == "_undef_" || strings.HasPrefix(peer, "-ERR") {
		return ErrNoOtherParty
	}
	if tollAllow != "" {
		m.API(fmt.Sprintf("uuid_setvar %s toll_allow %s", peer, tollAllow))
	}
	m.API(strings.TrimSpace(fmt.Sprintf("uuid_setvar %s callsign_tags %s", peer, tags))) // none clears the person's own
	m.API(strings.TrimSpace(fmt.Sprintf("uuid_setvar %s %s %s", peer, models.LocationVar, models.LocationValue(perms.Location))))
	if by != "" {
		// As a phone's REFER does.
		m.API(fmt.Sprintf("uuid_setvar %s sip_h_Referred-By <sip:%s@%s>", peer, by, domain))
	}
	// What a phone's own transfer leaves on its leg, for call.transferred,
	// raised when the leg hangs up (callevents.go).
	m.API(fmt.Sprintf("uuid_setvar %s transfer_destination blind:%s", leg, dest))
	out, err := m.API(fmt.Sprintf("uuid_transfer %s %s XML %s", peer, dest, domain))
	if err == nil && strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		err = errors.New(strings.TrimSpace(out))
	}
	if err != nil {
		m.API(fmt.Sprintf("uuid_setvar %s transfer_destination", leg))
		return err
	}
	if _, err := m.API("uuid_kill " + leg + " NORMAL_CLEARING"); err != nil {
		log.WithError(err).WithField("leg", leg).Warn("Transfer: the transferrer's leg didn't end")
	}
	return nil
}
