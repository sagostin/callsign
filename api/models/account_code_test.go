package models

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAccountCodeRules(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "test-key-for-account-codes-only!")
	t.Setenv("ENCRYPTION_SALT", "salt")
	one, four := uint(1), uint(4)
	db, tenant := conditionsDB(t,
		DefaultOutboundRoute{Name: "satellite", DigitPrefix: "+870", DigitMin: 7, DigitMax: 15, NeedsCode: true, Tags: []string{"sat"}},
		DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15},
		DefaultOutboundRoute{Name: "sos", DigitPrefix: "911", DigitMin: 3, DigitMax: 3, TollAllow: TollEmergency, NeedsCode: true},
		DefaultOutboundRoute{Name: "picked", DigitPrefix: "+44", DigitMin: 7, DigitMax: 15, NeedsCode: true, Tags: []string{"sat"}, OnlyPicked: true},
		DefaultOutboundRoute{Name: "clients", TenantID: &one, GatewayID: 2, DigitPrefix: "+1", DigitMin: 11, DigitMax: 11, NeedsCode: true, Tags: []string{"legal"}},
		DefaultOutboundRoute{Name: "france", TenantID: &one, GatewayID: 2, DigitPrefix: "+33", DigitMin: 7, DigitMax: 15, NeedsCode: true},
		DefaultOutboundRoute{Name: "uk", TenantID: &one, Action: RouteToGlobal, GlobalRouteID: &four, DigitPrefix: "+44", DigitMin: 7, DigitMax: 15, NeedsCode: true, Tags: []string{"legal"}})
	if err := db.AutoMigrate(&AccountCode{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&RoutingGrant{TenantID: 1, Kind: GrantRule, TargetID: 4})

	pick := func(number string, code uint, tags ...string) (OutboundPick, error) {
		return PickRoute(db, tenant.ID, RouteCall{Number: number, Tags: tags, Code: code})
	}
	if _, err := pick("+33142685300", 0); !errors.Is(err, ErrNoCodes) || !errors.Is(err, ErrNumberBarred) {
		t.Errorf("without any code, the caller isn't asked: %v", err)
	}
	past := time.Now().Add(-time.Hour)
	ids := map[string]uint{}
	for _, c := range []struct {
		digits string
		code   AccountCode
	}{
		{"1111", AccountCode{Name: "plain", Enabled: true}},
		{"2222", AccountCode{Name: "legal", Tags: []string{"legal"}, Enabled: true, Account: "M-1"}},
		{"3333", AccountCode{Name: "both", Tags: []string{"legal", "sat"}, Enabled: true}},
		{"4444", AccountCode{Name: "off", Tags: []string{"legal", "sat"}}},
		{"5555", AccountCode{Name: "expired", Tags: []string{"legal", "sat"}, Enabled: true, ExpiresAt: &past}},
		{"6666", AccountCode{Name: "another tenant's", Tags: []string{"legal", "sat"}, Enabled: true, TenantID: 2}},
	} {
		if c.code.TenantID == 0 {
			c.code.TenantID = 1
		}
		if err := c.code.SetDigits(db, c.digits); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(c.code.Sealed, c.digits) {
			t.Fatal("stored in the clear")
		}
		db.Create(&c.code)
		ids[c.code.Name] = c.code.ID
	}

	for _, c := range []struct {
		name, number, code string
		tags               []string
		route              string
		err                error
	}{
		{"asked", "+33142685300", "", nil, "france", ErrNeedsCode},
		{"any code", "+33142685300", "plain", nil, "france", nil},
		{"tags don't matter where the rule has none", "+33142685300", "", []string{"legal"}, "france", ErrNeedsCode},
		{"asked, tagged rule", "4155550100", "", nil, "clients", ErrNeedsCode},
		{"the extension has the tag", "4155550100", "", []string{"legal"}, "clients", nil},
		{"a code without the tag", "4155550100", "plain", nil, "clients", ErrNeedsCode},
		{"a code with it", "4155550100", "legal", nil, "clients", nil},
		{"a code that's off", "4155550100", "off", nil, "clients", ErrNeedsCode},
		{"an expired one", "4155550100", "expired", nil, "clients", ErrNeedsCode},
		{"another tenant's", "4155550100", "another tenant's", nil, "clients", ErrNeedsCode},
		{"provider's rule", "+870123456789", "legal", nil, "satellite", ErrNeedsCode},
		{"provider's rule, tagged extension", "+870123456789", "", []string{"sat"}, "satellite", ErrNeedsCode},
		{"provider's rule, right code", "+870123456789", "both", nil, "satellite", nil},
		{"both rules ask", "+442071234567", "legal", nil, "uk", ErrNeedsCode},
		{"both rules ask, right code", "+442071234567", "both", nil, "uk", nil},
		{"only the provider's asks", "+442071234567", "", []string{"legal"}, "uk", ErrNeedsCode},
		{"emergency", "911", "", nil, "sos", nil},
	} {
		p, err := pick(c.number, ids[c.code], c.tags...)
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) || p.Route.Name != c.route {
			t.Errorf("%s: route %q err %v", c.name, p.Route.Name, err)
		}
	}

	need := [][]string{{"legal"}, {"sat"}}
	for digits, want := range map[string]string{"3333": "both", "2222": "", "4444": "", "5555": "", "6666": "", "": "", "9999": ""} {
		c, err := FindAccountCode(db, 1, digits, need)
		if got := ""; err != nil || (c != nil && c.Name != want) || (c == nil && want != got) {
			t.Errorf("%q finds %+v, %v", digits, c, err)
		}
	}
	if c, _ := FindAccountCode(db, 1, "2222", nil); c == nil || c.OnRecord() != "M-1" {
		t.Errorf("account: %+v", c)
	}
	again := AccountCode{TenantID: 1}
	if err := again.SetDigits(db, "1111"); !errors.Is(err, ErrCodeInUse) {
		t.Errorf("the same digits twice: %v", err)
	}
	if again.SetDigits(db, "6666") != nil || again.SetDigits(db, "123") == nil || again.SetDigits(db, "12a4") == nil {
		t.Error("digits: another tenant's are free, short ones and letters aren't")
	}

	r, _ := TryRoute(db, 1, RouteCall{Number: "4155550100"})
	if r.Outcome != TrialCode || r.Rule != "clients" || r.Sent == "" || !strings.Contains(r.Reason, "tagged legal") {
		t.Errorf("try: %+v", r)
	}
}

func TestCodePass(t *testing.T) {
	p := CodePass("call-1", "+14155550100", 7)
	if CodeOfPass(p, "call-1", "+14155550100") != 7 {
		t.Error("its own call")
	}
	for name, got := range map[string]uint{
		"another call":   CodeOfPass(p, "call-2", "+14155550100"),
		"another number": CodeOfPass(p, "call-1", "+14155550101"),
		"another code":   CodeOfPass("8"+p[1:], "call-1", "+14155550100"),
		"made up":        CodeOfPass("7.", "call-1", "+14155550100"),
		"bare":           CodeOfPass("7", "call-1", "+14155550100"),
		"no call":        CodeOfPass(CodePass("", "+14155550100", 7), "", "+14155550100"),
	} {
		if got != 0 {
			t.Errorf("%s: taken", name)
		}
	}
}
