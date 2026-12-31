package models

import (
	"slices"
	"testing"
)

func TestHomeServer(t *testing.T) {
	db := modulesDB(t, "home")
	if err := db.AutoMigrate(&Tenant{}, &Gateway{}, &RoutingGrant{}, &Backup{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ShareLoad("") })
	db.Exec("DELETE FROM tenants")
	ids := func(server string) []uint {
		t.Helper()
		ShareLoad(server)
		var out []uint
		if err := Here(db, "id").Model(&Tenant{}).Order("id").Pluck("id", &out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	for id, server := range map[uint]string{1: "a", 2: "b", 3: "b"} {
		ShareLoad(server)
		if err := db.Create(&Tenant{ID: id, Domain: string(rune('a'+id)) + ".test", Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(""); len(got) != 3 {
		t.Errorf("alone, all are here: %v", got)
	}
	if DomainElsewhere(db, "c.test") || Elsewhere(db, 2) != "" {
		t.Error("alone, none is elsewhere")
	}
	if got := ids("b"); !slices.Equal(got, []uint{2, 3}) {
		t.Errorf("%v", got)
	}
	if Elsewhere(db, 1) != "a" || Elsewhere(db, 2) != "" || Elsewhere(db, 0) != "" || Elsewhere(db, 99) != "" {
		t.Error("tenant 1 is on a, the others aren't elsewhere")
	}
	if !DomainElsewhere(db, "b.test") || DomainElsewhere(db, "c.test") || DomainElsewhere(db, "nobody.test") {
		t.Error("b.test is on a")
	}

	// Provider trunks: by address on every server, signed in on one.
	one, two := uint(1), uint(2)
	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantOwnTrunks, TargetID: 2})
	db.Create(&RoutingGrant{TenantID: 2, Kind: GrantOwnTrunks, TargetID: 2})
	for _, g := range []Gateway{
		{GatewayName: "address", Enabled: true},
		{GatewayName: "on-a", Enabled: true, Register: true, Server: "a"},
		{GatewayName: "on-b", Enabled: true, Register: true, Server: "b"},
		{GatewayName: "of-1", Enabled: true, ByTenant: true, TenantID: &one, Register: true},
		{GatewayName: "of-2", Enabled: true, ByTenant: true, TenantID: &two},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
	}
	for server, want := range map[string][]string{
		"": {"address", "of-1", "of-2", "on-a", "on-b"}, "a": {"address", "of-1", "on-a"}, "b": {"address", "of-2", "on-b"},
	} {
		ShareLoad(server)
		var got []string
		if err := LiveTrunks(db).Model(&Gateway{}).Order("gateway_name").Pluck("gateway_name", &got).Error; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q has trunks %v, want %v", server, got, want)
		}
	}

	ShareLoad("a")
	db.Create(&Backup{Status: BackupDone})
	ShareLoad("b")
	var n int64
	if OnThisServer(db).Model(&Backup{}).Count(&n); n != 0 {
		t.Error("a's backup isn't b's")
	}
}
