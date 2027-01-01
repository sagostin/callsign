package accountcode

import (
	"strings"
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"
	"callsign/services/esl/route"
)

func TestAskForACode(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "test-key-for-account-codes-only!")
	t.Setenv("ENCRYPTION_SALT", "salt")
	db := esltest.DB(t, &models.AccountCode{}, &models.AccountCodeCheck{}, &models.Connector{})
	save := func(name, digits string, tags ...string) *models.AccountCode {
		t.Helper()
		c := &models.AccountCode{TenantID: 1, Name: name, Sealed: models.SealSecret(digits), Tags: tags, Enabled: true}
		esltest.Create(t, db, c)
		return c
	}
	sales := save("Sales", "4321", "abroad")
	save("Lobby", "1111")
	svc := New()
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	const number = "011442079460101"
	call := func(vars esltest.Vars, keys ...string) []string {
		t.Helper()
		info := esltest.Vars{"Caller-Destination-Number": number, "Caller-Context": "a.test", "Variable_" + route.CodeTagsVar: "abroad"}
		for k, v := range vars {
			info[k] = v
		}
		return esltest.Call(t, info, esltest.Keys(entryVar, keys...), svc.Handle)
	}
	out := func(apps []string) bool { return esltest.Has(apps, "transfer "+number+" XML a.test") }

	apps := call(nil, "9999", "4321")
	if !out(apps) || !esltest.Has(apps, "set accountcode=Sales") {
		t.Fatalf("the right code: %q", apps)
	}
	for _, a := range apps {
		if pass, ok := strings.CutPrefix(a, "set "+models.CodePassVar+"="); ok {
			if c := models.CodeOfPass(pass, "call-1", number); c == nil || c.ID != sales.ID {
				t.Error("the pass isn't for this code")
			}
			if models.CodeOfPass(pass, "call-1", "0119005550100") != nil {
				t.Error("the pass works for another number")
			}
		}
	}
	for name, keys := range map[string][]string{"wrong codes": {"1", "2", "3"}, "a code without the tag": {"1111", "1111", "1111"}, "nothing": {"", "", ""}} {
		if apps := call(nil, keys...); out(apps) || !esltest.Has(apps, "hangup OUTGOING_CALL_BARRED") {
			t.Errorf("%s: %q", name, apps)
		}
	}
	// Any number will do, only for the record; but not a listed code's digits.
	anyCode := esltest.Vars{"Variable_" + route.CodeAnyVar: "3-8"}
	if apps := call(anyCode, "12", "55012"); !out(apps) || !esltest.Has(apps, "set accountcode=55012") {
		t.Errorf("a file number: %q", apps)
	}
	if apps := call(anyCode, "4321"); !out(apps) || esltest.Has(apps, "4321") {
		t.Errorf("a listed code as a file number: %q", apps)
	}
	if apps := call(esltest.Vars{"Variable_tenant_id": ""}, "4321"); out(apps) {
		t.Errorf("no tenant: %q", apps)
	}
}
