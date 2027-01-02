package callcontrol

import (
	"slices"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/esltest"

	"github.com/google/uuid"
)

func TestReturningCallerRingsWhoCalledThem(t *testing.T) {
	db := esltest.DB(t, &models.CallRecord{}, &models.Destination{}, &models.CallRecording{}, &models.TimeCondition{})
	esltest.Create(t, db, &models.CallRecord{UUID: uuid.New(), TenantID: 1, StartTime: time.Now().Add(-2 * time.Hour), Direction: models.CallDirectionOutbound,
		Extension: "1001", DestinationNumber: "+14155550100", GatewayName: "main"})
	number := models.Destination{TenantID: 1, DestinationNumber: "+15125550100", DestinationType: models.DestExtension, DestinationTarget: "1002", Enabled: true,
		ReturningCallers: models.ReturningCallers{ReturnHours: 24, ReturnRingSec: 12}}
	esltest.Create(t, db, &number)
	svc := New()
	if err := svc.Init(esl.NewManager(nil, db)); err != nil {
		t.Fatal(err)
	}
	try := func(result string, info esltest.Vars) []string {
		t.Helper()
		vars := esltest.Vars{"Variable_" + models.ReturningVar: "1", "Variable_call_direction": "inbound"}
		for k, v := range info {
			vars[k] = v
		}
		return esltest.Call(t, vars, func(app, _ string) esltest.Vars {
			if app == "bridge" {
				return esltest.Vars{"variable_originate_disposition": result}
			}
			return nil
		}, svc.Handle)
	}
	rings := func(apps []string) bool { return esltest.Has(apps, "bridge user/1001@a.test") }

	apps := try("NO_ANSWER", nil)
	if !rings(apps) || !esltest.Has(apps, "set call_timeout=12") || esltest.Has(apps, "hangup") && !esltest.Has(apps, "hangup_after_bridge") {
		t.Fatalf("no answer: %q", apps)
	}
	// Whatever comes next starts clean, and isn't sent here again.
	for _, want := range []string{"unset " + models.ReturningVar, "unset hangup_after_bridge", "unset call_timeout", "unset continue_on_fail", "unset sip_h_Diversion"} {
		if !slices.Contains(apps, want) {
			t.Errorf("no answer: no %q in %q", want, apps)
		}
	}
	if steps := strings.Join(esltest.Steps(t, db), "\n"); !strings.Contains(steps, "Returning caller") || !strings.Contains(steps, "called them 2 hours ago") {
		t.Errorf("steps: %s", steps)
	}
	if apps := try("SUCCESS", nil); !rings(apps) || slices.Contains(apps, "unset call_timeout") {
		t.Errorf("answered: %q", apps)
	}

	// Recorded only if 1001 takes it.
	db.Model(&models.Extension{}).Where("extension = '1001'").Update("record_inbound", true)
	var n int64
	apps = try("NO_ANSWER", nil)
	if db.Model(&models.CallRecording{}).Count(&n); n != 0 || esltest.Has(apps, "execute_on_answer=record_session") && !slices.Contains(apps, "unset execute_on_answer") {
		t.Errorf("recording left behind: %d, %q", n, apps)
	}

	for name, info := range map[string]esltest.Vars{
		"hidden":        {"Caller-Privacy-Hide-Number": "true"},
		"stranger":      {"Caller-Caller-Id-Number": "+14155550199"},
		"already tried": {"Variable_" + models.ReturnTriedVar: "1001"},
	} {
		if apps := try("SUCCESS", info); rings(apps) {
			t.Errorf("%s: %q", name, apps)
		}
	}
	for name, set := range map[string]map[string]any{
		"do not disturb":   {"do_not_disturb": true},
		"away":             {"user_status": models.StatusAway},
		"forwards on":      {"forward_all_enabled": true, "forward_all_destination": "1002"},
		"extension is off": {"enabled": false},
	} {
		undo := map[string]any{"do_not_disturb": false, "user_status": "", "forward_all_enabled": false, "enabled": true}
		db.Model(&models.Extension{}).Where("extension = '1001'").Updates(set)
		if apps := try("SUCCESS", nil); rings(apps) {
			t.Errorf("%s: %q", name, apps)
		}
		db.Model(&models.Extension{}).Where("extension = '1001'").Updates(undo)
	}
	for name, set := range map[string]map[string]any{
		"turned off":          {"return_hours": 0},
		"too long ago":        {"return_hours": 1},
		"goes to them anyway": {"destination_target": "1001"},
		"its hours are gone":  {"return_time_condition_id": 99},
	} {
		db.Model(&models.Destination{}).Where("id = ?", number.ID).Updates(set)
		if apps := try("SUCCESS", nil); rings(apps) {
			t.Errorf("%s: %q", name, apps)
		}
		db.Model(&models.Destination{}).Where("id = ?", number.ID).
			Updates(map[string]any{"return_hours": 24, "destination_target": "1002", "return_time_condition_id": nil})
	}
	if !rings(try("SUCCESS", nil)) {
		t.Error("no longer rings")
	}
}
