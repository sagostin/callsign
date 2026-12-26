package models

import (
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"
)

// Why an outside number can't be routed.
var (
	ErrNumberBarred = errors.New("not allowed to call this number")
	// ErrNumberBlocked is an ErrNumberBarred: a call block rule stops it.
	ErrNumberBlocked = fmt.Errorf("the number is blocked: %w", ErrNumberBarred)
	ErrNoRoute       = errors.New("no outbound route matches this number")
)

// OutboundPick is the route chosen for an outside number: the gateways to
// try in order (the route's gateway, then its failover) and the number as
// the route sends it.
type OutboundPick struct {
	Number     string // the number in E.164, after translation
	Translated bool   // Number differs from what was dialled
	Country    Country
	Sent       string // the number as the route sends it
	Route      DefaultOutboundRoute
	Gateways   []Gateway
	Emergency  bool
	// SkippedRoutes are routes that matched but the call classes refused.
	SkippedRoutes []DefaultOutboundRoute
	Block         *CallBlock // the rule behind ErrNumberBlocked
}

// PickOutboundRoute translates number to E.164 (the tenant's national
// format becomes international, as the dialplan does), checks it against
// tollAllow (the call classes of whoever is responsible for the call) and
// finds the first enabled route allowed to carry it with an enabled
// gateway. It returns ErrNumberBarred (ErrNumberBlocked for a call block)
// or ErrNoRoute when there is none.
func PickOutboundRoute(db *gorm.DB, tenantID uint, number, tollAllow string) (OutboundPick, error) {
	pick := OutboundPick{Emergency: slices.Contains(EmergencyNumbers, number)}
	pick.Country = TenantCountry(db, tenantID)
	pick.Number = pick.Country.ToE164(number)
	pick.Translated = pick.Number != number
	if NumberBarred(tollAllow, pick.Number, pick.Country) {
		return pick, ErrNumberBarred
	}
	if pick.Block = CallBlockedTo(db, tenantID, pick.Number); pick.Block != nil {
		return pick, ErrNumberBlocked
	}

	var routes []DefaultOutboundRoute
	db.Where("enabled = ?", true).Order("\"order\" ASC").Find(&routes)
	for _, route := range routes {
		sent, ok := route.Send(pick.Number)
		if !ok {
			continue
		}
		if !TollAllowed(tollAllow, route.TollAllow, pick.Emergency) {
			pick.SkippedRoutes = append(pick.SkippedRoutes, route)
			continue
		}
		var gw Gateway
		if err := db.Where("id = ? AND enabled = ?", route.GatewayID, true).First(&gw).Error; err != nil {
			continue
		}
		pick.Route, pick.Sent, pick.Gateways = route, sent, []Gateway{gw}
		if route.Gateway2ID != nil {
			var gw2 Gateway
			if err := db.Where("id = ? AND enabled = ?", *route.Gateway2ID, true).First(&gw2).Error; err == nil {
				pick.Gateways = append(pick.Gateways, gw2)
			}
		}
		return pick, nil
	}
	if len(pick.SkippedRoutes) > 0 {
		return pick, ErrNumberBarred
	}
	return pick, ErrNoRoute
}
