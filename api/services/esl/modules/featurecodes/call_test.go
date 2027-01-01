package featurecodes

import (
	"testing"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"
)

// Star codes change only the extension whose phone signed in. The caller's
// number, which a phone can choose, proves nothing.
func TestCodesChangeTheCallersOwnExtension(t *testing.T) {
	db := esltest.DB(t, &models.FeatureCode{}, &models.SpeedDialGroup{}, &models.ExtensionPresence{}, &models.CallHandlingRule{}, &models.CallFlow{})
	tenant := uint(1)
	code := func(c, fn string, p models.FeatureParams) *models.FeatureCode {
		return &models.FeatureCode{TenantID: &tenant, Code: c, Name: c, Function: fn, Params: p, Enabled: true}
	}
	esltest.Create(t, db,
		code("*78", models.FnDNDSet, models.FeatureParams{"mode": "enable"}), code("*79", models.FnDNDSet, models.FeatureParams{"mode": "disable"}),
		code("*72", models.FnCallForwardSet, models.FeatureParams{"mode": "enable", "type": "all", "destination": "ask"}),
		code("*73", models.FnCallForwardSet, models.FeatureParams{"mode": "disable", "type": "all"}),
		code("*21", models.FnFollowMeSet, models.FeatureParams{"mode": "toggle"}))
	svc := New(db)
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	call := func(dial, signedIn string, phone esltest.Phone) []string {
		t.Helper()
		return esltest.Call(t, esltest.Vars{"Caller-Destination-Number": dial, "Caller-Caller-Id-Number": "1002",
			"Variable_sip_auth_username": signedIn, "Variable_sip_auth_realm": "a.test"}, phone, svc.Handle)
	}
	ext := func(number string) (e models.Extension) { db.Where("extension = ?", number).First(&e); return }

	if apps := call("*78", "1001", nil); !esltest.Has(apps, promptDNDOn) || !ext("1001").DoNotDisturb || ext("1002").DoNotDisturb {
		t.Errorf("do not disturb on: %q", apps)
	}
	if apps := call("*79", "1001", nil); !esltest.Has(apps, promptDNDOff) || ext("1001").DoNotDisturb {
		t.Errorf("do not disturb off: %q", apps)
	}
	if apps := call("*78", "", nil); !esltest.Has(apps, promptNotAuthorized) || ext("1002").DoNotDisturb {
		t.Errorf("a call that isn't signed in: %q", apps)
	}

	dialled := func(app, _ string) esltest.Vars {
		if app == "read" {
			return esltest.Vars{"Variable_fc_digits": "1002"}
		}
		return nil
	}
	if apps := call("*72", "1001", dialled); !ext("1001").ForwardAllEnabled || ext("1001").ForwardAllDestination != "1002" {
		t.Errorf("forward on: %q", apps)
	}
	if apps := call("*73", "1001", nil); ext("1001").ForwardAllEnabled || ext("1001").ForwardAllDestination != "1002" {
		t.Errorf("forward off keeps the number: %q", apps)
	}
	if apps := call("*21", "1001", nil); ext("1001").FollowMeEnabled || !esltest.Has(apps, promptCannotComplete) {
		t.Errorf("follow me without numbers: %q", apps)
	}
	if apps := call("*99", "1001", nil); !esltest.Has(apps, promptCannotComplete) || !esltest.Has(apps, "hangup") {
		t.Errorf("no such code: %q", apps)
	}
}
