package trunks

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDirectory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Gateway{}, &models.RoutingGrant{}, &models.ACL{}, &models.ACLNode{}); err != nil {
		t.Fatal(err)
	}
	one, two := uint(1), uint(2)
	db.Create(&models.Tenant{ID: one, Domain: "one.test", Enabled: true})
	db.Create(&models.Tenant{ID: two, Domain: "two.test", Enabled: true})
	allow := func(id uint) {
		db.Create(&models.RoutingGrant{TenantID: id, Kind: models.GrantOwnTrunks, TargetID: 2})
	}
	allow(one)
	allow(two)
	add := func(name, proxy string, tenant *uint, byTenant bool, from string) *models.Gateway {
		g := &models.Gateway{GatewayName: name, Proxy: proxy, TenantID: tenant, ByTenant: byTenant, Enabled: true, InboundFrom: from}
		if err := db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
		return g
	}
	house := add("house", "sip.house.example:5060", nil, false, "198.51.9.0/28")
	db.Model(house).Update("outbound_only", true)
	office := add("office", "sip:127.0.0.1:5070", nil, false, "") // nothing to let in
	mine := add("Mine", "one.example", &one, true, "203.0.113.0/28")
	add("shared-1", "shared.example", &one, true, "")
	add("shared-2", "shared.example", &two, true, "")
	add("same-as-house", "sip.house.example", &two, true, "")
	inside := add("inside", "inside.example", &two, true, "")

	dns := map[string]string{"sip.house.example": "198.51.0.1", "one.example": "8.8.1.1", "shared.example": "8.8.2.2", "inside.example": "10.0.0.5"}
	var cmds []string
	down := false
	d := New(db, func(cmd string) (string, error) {
		if down {
			return "", errors.New("not connected")
		}
		cmds = append(cmds, cmd)
		return "Invalid Gateway!", nil
	}, nil)
	d.hostIPs = func(_ context.Context, h string) ([]netip.Addr, error) {
		if dns[h] == "" {
			return nil, errors.New("not found")
		}
		return []netip.Addr{netip.MustParseAddr(dns[h])}, nil
	}
	ran := func(want ...string) {
		t.Helper()
		cmds = nil
		if err := d.Sync(); err != nil {
			t.Fatal(err)
		}
		slices.Sort(cmds)
		slices.Sort(want)
		cmds = slices.DeleteFunc(cmds, func(c string) bool { return strings.HasPrefix(c, "sofia status") })
		if !slices.Equal(cmds, want) {
			t.Errorf("commands %q, want %q", cmds, want)
		}
	}
	caller := func(ip, gw, want string) {
		t.Helper()
		tenants, limited := d.Caller(ip, gw)
		if got := fmt.Sprint(limited, tenants); got != want {
			t.Errorf("%s by %q: %s, want %s", ip, gw, got, want)
		}
	}
	// A private address isn't loaded, and what the switch had of it goes.
	ran("reloadacl", "sofia profile external rescan", "sofia profile external killgw inside")
	if p, usable := d.Problem(inside.ID); p == "" || usable {
		t.Errorf("private address: %q, usable %v", p, usable)
	}
	ran()

	caller("8.8.1.1", "", "true [1]")
	caller("203.0.113.9", "", "true [1]")
	caller("203.0.113.99", "", "false []")
	caller("8.8.2.2", "", "true [1 2]")
	caller("8.8.2.2", "shared-2", "true [2]")
	caller("8.8.1.1", "house", "true [1]")   // a name opens nothing
	caller("8.8.1.1", "shared-2", "true []") // nor another tenant's
	caller("198.51.0.1", "", "true [2]")     // naming the provider's carrier opens nothing more
	caller("198.51.0.1", "house", "true [2]")
	caller("198.51.0.1", "MINE", "true []")
	caller("192.0.2.1", "", "false []") // up to the access list
	caller("::ffff:8.8.1.1", "", "true [1]")
	if got := fmt.Sprint(d.Allowed()); got != "[8.8.1.1/32 8.8.2.2/32 198.51.0.1/32 203.0.113.0/28]" {
		t.Errorf("let in: %s", got)
	}

	// Calls from the provider's trunk are let in once it takes them, for any
	// number, though a tenant names its address too.
	db.Model(house).Update("outbound_only", false)
	ran("reloadacl")
	caller("198.51.0.1", "", "false []")
	caller("198.51.9.3", "", "false []")
	caller("198.51.0.1", "mine", "true [1]")
	if got := fmt.Sprint(d.Allowed()); got != "[8.8.1.1/32 8.8.2.2/32 198.51.0.1/32 198.51.9.0/28 203.0.113.0/28]" {
		t.Errorf("let in with the provider's: %s", got)
	}
	if got := fmt.Sprint(d.Addresses(house.ID)); got != "[198.51.0.1]" {
		t.Errorf("the provider's trunk is at %s", got)
	}

	if got := d.Addresses(office.ID); len(got) != 0 {
		t.Errorf("the server's own address is let in: %s", got)
	}

	// New settings load it again; a host that can't be found stays put.
	db.Model(mine).Update("username", "acct")
	dns["shared.example"] = ""
	ran("sofia profile external killgw Mine", "sofia profile external rescan")
	caller("8.8.2.2", "", "true [1 2]")

	// The provider's own list wins, either way.
	acl := models.ACL{Name: ProvidersACL, Default: "deny", Enabled: true}
	db.Create(&acl)
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "deny", CIDR: "203.0.113.0/24", Enabled: true})
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "allow", CIDR: "8.8.2.0/24", Enabled: true})
	db.Create(&models.ACLNode{ACLUUID: acl.UUID, Type: "deny", CIDR: "198.51.0.1", Enabled: true})
	ran("reloadacl")
	caller("203.0.113.9", "", "false []")
	caller("8.8.2.2", "", "false []")

	if p, usable := d.Problem(house.ID); !strings.Contains(p, "denied") || !usable || len(d.Addresses(house.ID)) != 0 {
		t.Errorf("a denied trunk: %q, usable %v", p, usable)
	}

	// Not allowed any more, while the switch is away: gone once it's back.
	db.Where("tenant_id = ?", one).Delete(&models.RoutingGrant{})
	down = true
	if d.Sync() == nil {
		t.Error("no error with the switch away")
	}
	down = false
	ran("reloadacl", "sofia profile external killgw Mine", "sofia profile external killgw shared-1")
	caller("8.8.1.1", "", "false []")
	caller("8.8.2.2", "mine", "true [1]") // its name still opens nothing else
	db.Model(&models.Tenant{}).Where("id = ?", two).Update("enabled", false)
	ran("reloadacl", "sofia profile external killgw same-as-house", "sofia profile external killgw shared-2")
	allow(one)
	ran("reloadacl", "sofia profile external rescan")

	// With a list that lets anyone in, naming an address takes nothing from
	// the others who are called from there.
	db.Model(&acl).Update("default", "allow")
	ran()
	caller("8.8.1.1", "", "false []")
}

// With several servers each brings its own switch up to date with the
// provider's trunks, whichever was asked to change them.
func TestProviderTrunksOfSeveralServers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:several?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.Gateway{}, &models.RoutingGrant{}, &models.ACL{}, &models.ACLNode{}); err != nil {
		t.Fatal(err)
	}
	models.ShareLoad("b")
	t.Cleanup(func() { models.ShareLoad("") })
	add := func(name, profile, server string, register bool) *models.Gateway {
		g := &models.Gateway{GatewayName: name, Proxy: "192.0.2.1", ProfileName: profile, Server: server, Register: register, Enabled: true}
		if err := db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
		return g
	}
	all := add("all", "external", "a", false)
	theirs := add("theirs", "external", "a", true)
	add("ours", "special", "b", true)
	var cmds []string
	d := New(db, func(cmd string) (string, error) {
		if !strings.HasPrefix(cmd, "reloadacl") && !strings.HasPrefix(cmd, "sofia status") {
			cmds = append(cmds, cmd)
		}
		if strings.HasSuffix(cmd, "killgw theirs") { // never loaded here
			return "", errors.New("no such gateway.\n")
		}
		return "Invalid Gateway!", nil
	}, nil)
	step := func(what string, want ...string) {
		t.Helper()
		cmds = nil
		if err := d.Sync(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(cmds, want) {
			t.Errorf("%s: %q, want %q", what, cmds, want)
		}
	}
	step("the start", "sofia profile external rescan", "sofia profile special rescan", "sofia profile external killgw theirs")
	step("nothing new")
	db.Model(all).Update("password", "new")
	step("a new password", "sofia profile external killgw all", "sofia profile external rescan")
	db.Model(theirs).Update("server", "b")
	step("it signs in from here now", "sofia profile external rescan")
	db.Delete(all)
	step("deleted", "sofia profile external killgw all")
}

func TestHost(t *testing.T) {
	for in, want := range map[string]string{"sip.a.example": "sip.a.example", "SIP.a.example:5080": "sip.a.example", "sip:a.example;transport=tcp": "a.example", "[2001:db8::1]:5060": "2001:db8::1", "8.8.8.8:5060": "8.8.8.8", "": ""} {
		if got := Host(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
