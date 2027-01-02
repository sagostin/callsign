package models

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// Why an outside number can't be routed.
var (
	ErrNumberBarred = errors.New("not allowed to call this number")
	// ErrNumberBlocked is an ErrNumberBarred: a call block rule stops it.
	ErrNumberBlocked = fmt.Errorf("the number is blocked: %w", ErrNumberBarred)
	// ErrRuleRefuses is an ErrNumberBarred: one of the tenant's own routing
	// rules stops it.
	ErrRuleRefuses = fmt.Errorf("a routing rule refuses it: %w", ErrNumberBarred)
	// ErrRuleTags is an ErrNumberBarred: the rule that takes the number is
	// only for extensions with certain tags.
	ErrRuleTags = fmt.Errorf("a routing rule is for other extensions: %w", ErrNumberBarred)
	// ErrTenantOff is an ErrNumberBarred: the tenant is turned off, and only
	// its emergency calls go out.
	ErrTenantOff = fmt.Errorf("the tenant is turned off: %w", ErrNumberBarred)
	ErrNoRoute   = errors.New("no outbound route matches this number")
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
	// Inside is where in the tenant the rule sends the call, instead of out
	// (only for a RouteCall that may be sent inside).
	Inside *DestinationAction
	// CallerID is what the rule wants shown, empty for the caller's usual.
	CallerID CallerID
	// CodeTags is set when the rule needs a code: what the code has to
	// open (AccountCode.Opens).
	CodeTags [][]string
	// AnyCode is set instead when whatever the caller enters will do.
	AnyCode *AnyCode
	// Called is who is really called when the rule matched what was
	// dialled and took a prefix off (9 011 44…), in E.164.
	Called string
	// SkippedRoutes is the route that matched, when the call classes refused it.
	SkippedRoutes []DefaultOutboundRoute
	Block         *CallBlock // the rule behind ErrNumberBlocked
	Limit         *LimitRule // the limit behind ErrCallLimit
}

// TenantOff reports whether a system admin turned the tenant off. Calls go
// on when the database can't say.
func TenantOff(db *gorm.DB, tenantID uint) bool {
	var n int64
	return db.Model(&Tenant{}).Where("id = ? AND enabled = ?", tenantID, false).Count(&n).Error == nil && n > 0
}

// PickOutboundRoute finds how a number leaves (PickRoute), for calls where
// number is exactly what was asked for. It returns ErrNumberBarred
// (ErrNumberBlocked for a call block) or ErrNoRoute when it can't.
func PickOutboundRoute(db *gorm.DB, tenantID uint, number, tollAllow string) (OutboundPick, error) {
	return PickRoute(db, tenantID, RouteCall{Number: number, TollAllow: tollAllow})
}
