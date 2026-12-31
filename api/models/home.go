package models

import (
	"gorm.io/gorm"
)

// Several servers can share the load, each with its own tenants (Tenant.Server):
// a tenant's phones, calls and files are all on its server. See
// docs/MULTI_SERVER_DESIGN.md.

// thisServer is this server's name while several share the load. Empty, it
// works alone and every tenant is its own. Set once, before any work starts.
var thisServer string

// ShareLoad makes this server work only on tenants whose home is name.
func ShareLoad(name string) { thisServer = name }

// ThisServer is the name set by ShareLoad.
func ThisServer() string { return thisServer }

// Here narrows a query to rows of the tenants this server is home to. column
// holds the tenant's id.
func Here(db *gorm.DB, column string) *gorm.DB {
	if thisServer == "" {
		return db
	}
	return db.Where(column+" IN (?)", db.Session(&gorm.Session{NewDB: true}).Model(&Tenant{}).Select("id").Where("server = ?", thisServer))
}

// OnThisServer narrows a query to rows whose file is on this server.
func OnThisServer(db *gorm.DB) *gorm.DB {
	if thisServer == "" {
		return db
	}
	return db.Where("server = ?", thisServer)
}

// Elsewhere is the server a tenant lives on, "" when it's this one.
func Elsewhere(db *gorm.DB, tenantID uint) string {
	if thisServer == "" || tenantID == 0 {
		return ""
	}
	var home []string
	db.Session(&gorm.Session{NewDB: true}).Model(&Tenant{}).Where("id = ?", tenantID).Pluck("server", &home)
	if len(home) == 0 || home[0] == thisServer {
		return ""
	}
	if home[0] == "" {
		return "no server"
	}
	return home[0]
}

// DomainElsewhere is whether a domain is that of a tenant on another server.
func DomainElsewhere(db *gorm.DB, domain string) bool {
	if thisServer == "" {
		return false
	}
	var n int64
	db.Model(&Tenant{}).Where("domain = ? AND server <> ?", domain, thisServer).Count(&n)
	return n > 0
}
