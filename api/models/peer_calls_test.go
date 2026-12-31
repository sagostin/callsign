package models

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func peers(t *testing.T, here string, open bool) {
	t.Helper()
	ShareLoad(here)
	t.Cleanup(func() { ShareLoad(""); SetCallPeers(nil) })
	if err := SignCalls("key", "salt"); err != nil {
		t.Fatal(err)
	}
	other := map[string]string{"a": "b", "b": "a"}[here]
	SetCallPeers(map[string]CallPeer{other: {Address: "10.0.0.9:5080", Open: open}})
}

func passOf(t *testing.T, leg string) string {
	t.Helper()
	_, rest, ok := strings.Cut(leg, PassVar+"=")
	if !ok {
		t.Fatalf("no pass in %q", leg)
	}
	pass, _, _ := strings.Cut(rest, "]")
	return pass
}

func TestCallPass(t *testing.T) {
	peers(t, "a", true)
	leg, ok := PassIn("b", "15551234567", "carrier")
	if !ok || !strings.HasSuffix(leg, "]sofia/external/15551234567@10.0.0.9:5080") {
		t.Fatal(leg, ok)
	}
	if _, ok := PassIn("c", "15551234567", ""); ok {
		t.Error("a server that isn't there")
	}
	pass := passOf(t, leg)
	if _, err := ReadPass(pass, "15551234567"); err == nil {
		t.Error("it is for b, not a")
	}
	peers(t, "b", true)
	p, err := ReadPass(pass, "15551234567")
	if err != nil || p.Trunk != "carrier" || p.Out {
		t.Fatal(p, err)
	}
	body, sig, _ := strings.Cut(pass, ".")
	for name, bad := range map[string]string{"empty": "", "no signature": body, "another signature": body + "." + sig[1:] + "A", "another body": "e30." + sig} {
		if _, err := ReadPass(bad, "15551234567"); err == nil {
			t.Errorf("%s: let in", name)
		}
	}
	if _, err := ReadPass(pass, "19005550100"); err == nil {
		t.Error("another number")
	}
	SignCalls("other key", "salt")
	if _, err := ReadPass(pass, "15551234567"); err == nil {
		t.Error("signed with another key")
	}

	// Old ones are no good.
	SignCalls("key", "salt")
	at := time.Now().Add(-passLasts - time.Minute).Unix()
	old := encodePass(peerCalls.key, CallPass{To: "b", Number: "1", At: at})
	if _, err := ReadPass(old, "1"); err == nil {
		t.Error("an old pass")
	}
}

func TestTrunkOnAnotherServer(t *testing.T) {
	db := modulesDB(t, "peer_trunks")
	if err := db.AutoMigrate(&Gateway{}, &Tenant{}, &RoutingGrant{}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []Gateway{
		{GatewayName: "address", Enabled: true},
		{GatewayName: "on-a", Enabled: true, Register: true, Server: "a", CallerIDInFrom: true},
		{GatewayName: "on-b", Enabled: true, Register: true, Server: "b"},
		{GatewayName: "off-a", Register: true, Server: "a"},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
	}
	usable := func() (got []string) {
		if err := UsableTrunks(db).Where("tenant_id IS NULL OR tenant_id = ?", 1).Model(&Gateway{}).Order("gateway_name").Pluck("gateway_name", &got).Error; err != nil {
			t.Fatal(err)
		}
		return got
	}
	peers(t, "b", true)
	if got := usable(); !slices.Equal(got, []string{"address", "on-a", "on-b"}) {
		t.Error(got)
	}
	g := Gateway{GatewayName: "on-a", Register: true, Server: "a", CallerIDInFrom: true}
	leg := g.DialString("15551234567")
	if strings.Contains(leg, "sofia/gateway") || strings.Contains(leg, "sip_invite_from_uri") || !strings.Contains(leg, PassHiddenVar+"=${callsign_cid_hidden}") {
		t.Error(leg)
	}
	ShareLoad("a")
	if p, err := ReadPass(passOf(t, leg), "15551234567"); err != nil || !p.Out || p.Trunk != "on-a" {
		t.Error(p, err)
	}
	if leg := g.Leg("1"); leg != "sofia/gateway/on-a/1" {
		t.Error(leg)
	}

	peers(t, "b", false)
	if got := usable(); !slices.Equal(got, []string{"address", "on-a", "on-b"}) {
		t.Errorf("a can't be reached: %v", got)
	}
	if leg := g.DialString("1"); leg != noWay {
		t.Error(leg)
	}
	ShareLoad("")
	if got := usable(); len(got) != 3 {
		t.Errorf("alone: %v", got)
	}
}
