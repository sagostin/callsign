package fax

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/fax/policy"
)

func varsOf(kv [][2]string) map[string]string {
	m := map[string]string{}
	for _, v := range kv {
		m[v[0]] = v[1]
	}
	return m
}

// The plan follows the policy and the fax machine's adapter: gateway when
// only the carrier has T.38, passthrough when both do, audio when the
// policy turns T.38 off; a rule's variables win on the carrier leg.
func TestPlanBridge(t *testing.T) {
	on := policy.Decision{T38: true, T38Request: true, ECM: true, V17: true}

	p := planBridge(on, false, true, true)
	c, d := varsOf(p.carrier), varsOf(p.device)
	if p.mode != "gateway" || c["sip_execute_on_image"] != "t38_gateway self nocng" || c["execute_on_answer"] != "" ||
		c["fax_enable_t38_request"] != "true" || d["fax_enable_t38"] != "false" || d["absolute_codec_string"] != "PCMU,PCMA" {
		t.Fatalf("gateway asking for T.38: %+v %+v", c, d)
	}
	if c["jitterbuffer_msec"] != "60:120" || d["rtp_jitter_buffer_during_bridge"] != "true" {
		t.Fatalf("media hardening missing: %+v %+v", c, d)
	}

	// A fax line calling out (the carrier is the other leg): audio, with
	// T.38 refused, unless the adapter takes T.38 (passthrough).
	p = planBridge(on, false, true, false)
	c = varsOf(p.carrier)
	if p.mode != "line_audio" || c["fax_enable_t38"] != "false" || c["sip_execute_on_image"] != "" {
		t.Fatalf("fax line out: %+v %+v", p, c)
	}
	if planBridge(on, true, true, false).mode != "passthrough" {
		t.Fatal("fax line out with a T.38 adapter should pass T.38 through")
	}

	// Not allowed to ask (a call from inside): the gateway never asks.
	p = planBridge(on, false, false, true)
	c = varsOf(p.carrier)
	if c["sip_execute_on_image"] != "t38_gateway self nocng" || c["fax_enable_t38_request"] != "false" {
		t.Fatalf("gateway accepting only: %+v", c)
	}

	p = planBridge(on, true, true, true)
	c, d = varsOf(p.carrier), varsOf(p.device)
	if p.mode != "passthrough" || c["t38_passthru"] != "true" || d["t38_passthru"] != "true" || c["execute_on_answer"] != "" {
		t.Fatalf("passthrough: %+v %+v", c, d)
	}

	off := policy.Decision{ECM: true, V17: true, Vars: map[string]string{"jitterbuffer_msec": "80:200"}}
	p = planBridge(off, true, true, true)
	c, d = varsOf(p.carrier), varsOf(p.device)
	if p.mode != "audio" || c["fax_enable_t38"] != "false" || d["fax_enable_t38"] != "false" || c["sip_execute_on_image"] != "" {
		t.Fatalf("audio: %+v %+v", c, d)
	}
	if c["jitterbuffer_msec"] != "80:200" {
		t.Fatalf("rule variable should win: %+v", c)
	}
}

func TestDialVars(t *testing.T) {
	got := dialVars("[", "]", [][2]string{{"a", "1"}, {"execute_on_answer", "t38_gateway self nocng"}, {"c", "x,y"}})
	if got != "[a=1,execute_on_answer='t38_gateway self nocng',c='x,y']" { // quoting only
		t.Fatal(got)
	}
}

func TestBridgeDescribe(t *testing.T) {
	for _, c := range []struct {
		o    bridgeOutcome
		mode string
		want string
	}{
		{bridgeOutcome{carrierT38: true, deviceT38: true}, "passthrough", "T.38 passed through"},
		{bridgeOutcome{carrierT38: true}, "gateway", "T.38 from the carrier, audio to the fax machine"},
		{bridgeOutcome{}, "audio", "Audio end to end (T.38 off by policy)"},
		{bridgeOutcome{}, "gateway", "Audio end to end"},
	} {
		if got := c.o.describe(c.mode); got != c.want {
			t.Errorf("%+v %s: %q", c.o, c.mode, got)
		}
	}
}

// A device line with T.38 on, on the extension, means the adapter takes T.38.
func TestExtensionTakesT38(t *testing.T) {
	db := sendDB(t)
	db.AutoMigrate(&models.Device{}, &models.DeviceLine{})
	ext := uint(7)
	dev := models.Device{TenantID: 1, MAC: "001122334455", T38Enabled: false}
	db.Create(&dev)
	db.Create(&models.DeviceLine{DeviceID: dev.ID, LineNumber: 1, ExtensionID: &ext})
	if extensionTakesT38(db, 1, ext) {
		t.Fatal("T.38 off on the device")
	}
	db.Model(&dev).Update("t38_enabled", true)
	if !extensionTakesT38(db, 1, ext) || extensionTakesT38(db, 2, ext) {
		t.Fatal("T.38 on the device, tenant scoped")
	}
	if !strings.Contains(dialVars("{", "}", [][2]string{{"x", "y"}}), "x=y") {
		t.Fatal("dialVars")
	}
}
