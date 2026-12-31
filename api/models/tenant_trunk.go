package models

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"gorm.io/gorm"
)

// Tenants' own trunks (Gateway.ByTenant). A tenant adds them itself, once
// the provider lets it, so nothing about them is taken on trust: they carry
// only the tenant's calls, both ways, and work only while it's allowed.

// GrantOwnTrunks lets a tenant add trunks of its own; the grant's TargetID
// is how many.
const GrantOwnTrunks = "own_trunks"

// MaxOwnTrunks is the most trunks a tenant can be allowed.
const MaxOwnTrunks = 50

// OwnTrunkLimit is how many trunks a tenant may add, 0 when it may not.
func OwnTrunkLimit(db *gorm.DB, tenantID uint) (int, error) {
	var g RoutingGrant
	err := db.Where("tenant_id = ? AND kind = ?", tenantID, GrantOwnTrunks).Limit(1).Find(&g).Error
	return int(g.TargetID), err
}

// LiveTrunks narrows a query to the trunks that work now, on this server:
// those that are on, and of the ones tenants added, those of its tenants that
// may have them.
func LiveTrunks(db *gorm.DB) *gorm.DB {
	fresh := db.Session(&gorm.Session{NewDB: true})
	if thisServer != "" {
		db = db.Where("(by_tenant = ? AND (register = ? OR server = ?)) OR tenant_id IN (?)", false, false, thisServer,
			fresh.Model(&Tenant{}).Select("id").Where("server = ?", thisServer))
	}
	return db.Where("enabled = ? AND (by_tenant = ? OR (tenant_id IN (?) AND tenant_id IN (?)))", true, false,
		fresh.Model(&RoutingGrant{}).Select("tenant_id").Where("kind = ?", GrantOwnTrunks),
		fresh.Model(&Tenant{}).Select("id").Where("enabled = ?", true))
}

// maxTrunkAddresses is the most addresses a trunk's calls come from.
const maxTrunkAddresses = 20

// ParseTrunkAddresses reads the addresses a tenant's carrier calls from:
// single ones, or ranges no wider than /24 (/64 for IPv6).
func ParseTrunkAddresses(text string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(", ;\r\n\t", r) }) {
		p, err := netip.ParsePrefix(f)
		if err != nil {
			ip, err := netip.ParseAddr(f)
			if err != nil || ip.Zone() != "" {
				return nil, fmt.Errorf("%q isn't an IP address or range", f)
			}
			p = netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen())
		}
		widest := 24
		if p.Addr().Is6() {
			widest = 64
		}
		if p.Bits() < widest || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%s is too wide: use ranges of /%d or smaller", f, widest)
		}
		out = append(out, p.Masked())
	}
	if len(out) > maxTrunkAddresses {
		return nil, errors.New("list at most 20 addresses")
	}
	return out, nil
}
